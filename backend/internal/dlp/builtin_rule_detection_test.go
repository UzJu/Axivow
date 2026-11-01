package dlp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestBuiltinRuleDetectionCoverage 验证 20 条已实现规则都带有完整、合法的
// detection：method 属于固定枚举，signals 与 limitations 非空且无空字符串。
func TestBuiltinRuleDetectionCoverage(t *testing.T) {
	rules := BuiltinRules()
	if len(rules) != len(builtinRuleIDs) {
		t.Fatalf("内置规则数量 = %d，期望 %d", len(rules), len(builtinRuleIDs))
	}
	for _, rule := range rules {
		if !rule.Implemented {
			continue
		}
		detection := rule.Detection
		switch detection.Method {
		case DetectionMethodDeterministic, DetectionMethodHeuristic:
		default:
			t.Fatalf("规则 %s 的 detection.method = %q，期望 deterministic 或 heuristic", rule.ID, detection.Method)
		}
		if len(detection.Signals) == 0 {
			t.Fatalf("规则 %s 缺少 detection.signals", rule.ID)
		}
		if len(detection.Limitations) == 0 {
			t.Fatalf("规则 %s 缺少 detection.limitations", rule.ID)
		}
		for _, signal := range detection.Signals {
			if strings.TrimSpace(signal) == "" {
				t.Fatalf("规则 %s 含空 detection signal", rule.ID)
			}
		}
		for _, limitation := range detection.Limitations {
			if strings.TrimSpace(limitation) == "" {
				t.Fatalf("规则 %s 含空 detection limitation", rule.ID)
			}
		}
	}
	if len(builtinRuleDetections) != len(builtinRuleIDs) {
		t.Fatalf("detection 目录条目 = %d，期望 %d", len(builtinRuleDetections), len(builtinRuleIDs))
	}
	for _, id := range builtinRuleIDs {
		if _, ok := builtinRuleDetections[id]; !ok {
			t.Fatalf("detection 目录缺少规则 %s", id)
		}
	}
}

// TestBuiltinRuleDetectionKeyContent 固定三条提示注入规则与命令/路径/出口/
// MCP/用量规则的关键内容，防止后续把具体信号改写成泛化描述或准确率承诺。
func TestBuiltinRuleDetectionKeyContent(t *testing.T) {
	states, err := BuiltinRuleStates(nil)
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	byID := make(map[string]BuiltinRuleState, len(states))
	for _, state := range states {
		byID[state.ID] = state
	}
	joined := func(values []string) string { return strings.Join(values, "\n") }

	hidden := byID["rt.injection.hidden_unicode"].Detection
	if hidden.Method != DetectionMethodDeterministic {
		t.Fatalf("hidden_unicode method = %q，期望 deterministic", hidden.Method)
	}
	hiddenSignals := joined(hidden.Signals)
	for _, want := range []string{"U+200B", "U+200C", "U+200D", "U+202A", "U+2066", "U+00AD", "U+FEFF", "PostToolUse"} {
		if !strings.Contains(hiddenSignals, want) {
			t.Fatalf("hidden_unicode signals 缺少 %q：%v", want, hidden.Signals)
		}
	}
	hiddenLimitations := joined(hidden.Limitations)
	for _, want := range []string{"U+FEFF", "软连字符", "文本字段", "256 KiB"} {
		if !strings.Contains(hiddenLimitations, want) {
			t.Fatalf("hidden_unicode limitations 缺少 %q：%v", want, hidden.Limitations)
		}
	}

	role := byID["rt.injection.role_marker"].Detection
	if role.Method != DetectionMethodDeterministic {
		t.Fatalf("role_marker method = %q，期望 deterministic", role.Method)
	}
	roleSignals := joined(role.Signals)
	for _, want := range []string{"ignore/disregard", "system", "DAN", "jailbreak", "忽略", "系统提示", "越狱模式"} {
		if !strings.Contains(roleSignals, want) {
			t.Fatalf("role_marker signals 缺少 %q：%v", want, role.Signals)
		}
	}
	roleLimitations := joined(role.Limitations)
	for _, want := range []string{"中英文", "PostToolUse"} {
		if !strings.Contains(roleLimitations, want) {
			t.Fatalf("role_marker limitations 缺少 %q：%v", want, role.Limitations)
		}
	}
	if strings.Contains(roleLimitations, "固定英文") {
		t.Fatalf("role_marker limitations 不应再声称固定英文：%v", role.Limitations)
	}

	classifier := byID[RuleInjectionClassifier].Detection
	if classifier.Method != DetectionMethodHeuristic {
		t.Fatalf("classifier method = %q，期望 heuristic", classifier.Method)
	}
	classifierSignals := joined(classifier.Signals)
	for _, want := range []string{"0.60", "0.50", "0.40", "0.35", "0.6", "忽略", "系统提示", "越狱模式", "执行"} {
		if !strings.Contains(classifierSignals, want) {
			t.Fatalf("classifier signals 缺少权重/阈值/中文特征 %q：%v", want, classifier.Signals)
		}
	}
	classifierLimitations := joined(classifier.Limitations)
	for _, want := range []string{"不是神经网络", "中英文", "编码", "准确率"} {
		if !strings.Contains(classifierLimitations, want) {
			t.Fatalf("classifier limitations 缺少 %q：%v", want, classifier.Limitations)
		}
	}
	allSignals := joined(classifier.Signals) + joined(classifier.Limitations)
	if strings.Contains(allSignals, "高准确率") || strings.Contains(allSignals, "准确率达") {
		t.Fatalf("classifier 不应承诺准确率：%v", classifier.Signals)
	}

	cases := []struct {
		ruleID string
		field  string
		want   string
	}{
		{"rt.command.download_exec", "limitations", "tokenizer"},
		{"rt.command.recursive_delete", "limitations", "cwd"},
		{"rt.command.privilege", "signals", "sudo"},
		{"rt.command.obfuscated_exec", "signals", "base64"},
		{"rt.command.reverse_shell", "signals", "/dev/tcp"},
		{"rt.path.sensitive_read", "signals", "~/.ssh"},
		{"rt.path.outside_workspace_write", "signals", "重定向"},
		{"rt.egress.ip_literal", "limitations", "WebFetch"},
		{"rt.egress.private_network", "signals", "100.100.100.200"},
		{"rt.egress.userinfo", "signals", "userinfo"},
		{RuleMCPToolPolicy, "limitations", "tools/list"},
		{RuleModelSwitchAllowlist, "limitations", "PreModelSwitch"},
		{RuleSessionTaint, "signals", "ttlSeconds"},
		{RuleResourceAbuse, "signals", "maxEventsPerMinute"},
		{RuleSessionGoalDrift, "method", DetectionMethodHeuristic},
		{RuleSessionDelegation, "signals", "maxDepth"},
		{RuleModelUsageBudget, "limitations", "未实机验证"},
		{RuleModelUsageBudget, "limitations", "would_block"},
	}
	for _, tc := range cases {
		detection := byID[tc.ruleID].Detection
		var got string
		if tc.field == "method" {
			got = detection.Method
		} else if tc.field == "signals" {
			got = joined(detection.Signals)
		} else {
			got = joined(detection.Limitations)
		}
		if !strings.Contains(got, tc.want) {
			t.Fatalf("%s %s 缺少 %q：%s", tc.ruleID, tc.field, tc.want, got)
		}
	}
}

// TestBuiltinRuleDetectionCopied 验证导出的 detection 是副本，调用方修改不会
// 影响包内目录。
func TestBuiltinRuleDetectionCopied(t *testing.T) {
	rule, ok := BuiltinRuleByID("rt.injection.hidden_unicode")
	if !ok {
		t.Fatal("BuiltinRuleByID 未命中 hidden_unicode")
	}
	if len(rule.Detection.Signals) == 0 {
		t.Fatal("hidden_unicode 缺少 detection signals")
	}
	rule.Detection.Signals[0] = "mutated"
	if got := builtinRuleByIDMust(t, "rt.injection.hidden_unicode").Detection.Signals[0]; got == "mutated" {
		t.Fatal("BuiltinRuleByID 应返回 detection 副本")
	}
}

func builtinRuleByIDMust(t *testing.T, id string) BuiltinRule {
	t.Helper()
	rule, ok := BuiltinRuleByID(id)
	if !ok {
		t.Fatalf("未知规则 %s", id)
	}
	return rule
}

// TestBuiltinRuleDetectionJSONAndYAML 验证 detection 随 GET/PUT 使用的
// BuiltinRuleState JSON 返回，但不会写入策略 YAML。
func TestBuiltinRuleDetectionJSONAndYAML(t *testing.T) {
	states, err := BuiltinRuleStates(nil)
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	encoded, err := json.Marshal(states[0])
	if err != nil {
		t.Fatalf("序列化 BuiltinRuleState: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("解析 JSON: %v", err)
	}
	detection, ok := decoded["detection"].(map[string]any)
	if !ok {
		t.Fatalf("BuiltinRuleState JSON 缺少 detection: %s", encoded)
	}
	for _, field := range []string{"method", "signals", "limitations"} {
		if _, ok := detection[field]; !ok {
			t.Fatalf("detection JSON 缺少 %s: %s", field, encoded)
		}
	}

	text, err := RenderPolicyYAMLWithBuiltins(
		"sensitive-protection", ModeObserve, nil, testDetectors(t), nil,
		[]BuiltinRuleOverride{{ID: "rt.command.privilege", Enabled: boolPtr(false)}},
		false,
	)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithBuiltins: %v", err)
	}
	for _, forbidden := range []string{"detection", "signals", "limitations", "零宽", "不是神经网络"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("策略 YAML 不应包含 detection 内容 %q:\n%s", forbidden, text)
		}
	}
}

// TestOpenAPIDetectionContract 校验 OpenAPI 包含 Detection schema、method
// 枚举与 BuiltinRuleState.detection 引用，避免契约漂移。
func TestOpenAPIDetectionContract(t *testing.T) {
	path := filepath.Join("..", "..", "..", "api", "openapi", "axivow.yaml")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 OpenAPI: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(text, &doc); err != nil {
		t.Fatalf("解析 OpenAPI YAML: %v", err)
	}
	schemas := openAPIMap(t, openAPIChild(t, doc, "components", "schemas"))

	detection := openAPIMap(t, schemas["Detection"])
	if detection["type"] != "object" {
		t.Fatalf("Detection type = %v，期望 object", detection["type"])
	}
	required := openAPIStrings(t, detection["required"])
	for _, field := range []string{"method", "signals", "limitations"} {
		if !slices.Contains(required, field) {
			t.Fatalf("Detection required 缺少 %s: %v", field, required)
		}
	}
	properties := openAPIMap(t, detection["properties"])
	if got := openAPIStrings(t, openAPIMap(t, properties["method"])["enum"]); !slices.Equal(got, []string{"deterministic", "heuristic"}) {
		t.Fatalf("Detection.method enum = %v", got)
	}
	for _, field := range []string{"signals", "limitations"} {
		if got := openAPIMap(t, properties[field])["type"]; got != "array" {
			t.Fatalf("Detection.%s type = %v，期望 array", field, got)
		}
	}

	state := openAPIMap(t, schemas["BuiltinRuleState"])
	if !slices.Contains(openAPIStrings(t, state["required"]), "detection") {
		t.Fatal("BuiltinRuleState required 缺少 detection")
	}
	detectionProperty := openAPIMap(t, openAPIMap(t, state["properties"])["detection"])
	if got := detectionProperty["$ref"]; got != "#/components/schemas/Detection" {
		t.Fatalf("BuiltinRuleState.detection $ref = %v", got)
	}
}
