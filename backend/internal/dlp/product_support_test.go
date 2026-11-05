package dlp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// productSupportIndex 把一条规则的 product_support 按产品索引。
func productSupportIndex(t *testing.T, rule BuiltinRule) map[string]ProductSupport {
	t.Helper()
	support := builtinRuleProductSupport(rule)
	index := make(map[string]ProductSupport, len(support))
	for _, item := range support {
		if _, exists := index[item.Product]; exists {
			t.Fatalf("规则 %s 的 product_support 重复产品 %s", rule.ID, item.Product)
		}
		index[item.Product] = item
	}
	return index
}

func assertProductStatuses(t *testing.T, ruleID string, want map[string]string) {
	t.Helper()
	rule, ok := BuiltinRuleByID(ruleID)
	if !ok {
		t.Fatalf("未知规则 %s", ruleID)
	}
	index := productSupportIndex(t, rule)
	if len(index) != len(productSupportProducts) {
		t.Fatalf("规则 %s 的 product_support 产品数 = %d，期望 %d", ruleID, len(index), len(productSupportProducts))
	}
	for product, wantStatus := range want {
		entry, ok := index[product]
		if !ok {
			t.Fatalf("规则 %s 缺少产品 %s", ruleID, product)
		}
		if entry.Status != wantStatus {
			t.Fatalf("规则 %s 产品 %s 状态 = %q，期望 %q（reason=%q）", ruleID, product, entry.Status, wantStatus, entry.Reason)
		}
	}
}

// TestBuiltinRuleProductSupportMatrixShape 验证 20 条规则 × 11 个产品的完整矩阵：
// 产品顺序固定、状态合法、control_points 始终是数组、非 block 状态必须给出原因。
func TestBuiltinRuleProductSupportMatrixShape(t *testing.T) {
	rules := BuiltinRules()
	if len(rules) != 20 {
		t.Fatalf("规则数量 = %d，期望 20", len(rules))
	}
	validStatuses := []string{ProductSupportBlock, ProductSupportObserve, ProductSupportUnsupported, ProductSupportUnknown}
	total := 0
	for _, rule := range rules {
		for _, point := range rule.ControlPoints {
			if _, ok := ruleControlPointCanonical[point]; !ok {
				t.Fatalf("规则 %s 的控制点 %q 没有 canonical 映射", rule.ID, point)
			}
		}
		support := builtinRuleProductSupport(rule)
		if len(support) != len(productSupportProducts) {
			t.Fatalf("规则 %s 的 product_support 数量 = %d，期望 %d", rule.ID, len(support), len(productSupportProducts))
		}
		for i, entry := range support {
			total++
			if entry.Product != productSupportProducts[i] {
				t.Fatalf("规则 %s 第 %d 个产品 = %q，期望 %q", rule.ID, i, entry.Product, productSupportProducts[i])
			}
			if !slices.Contains(validStatuses, entry.Status) {
				t.Fatalf("规则 %s 产品 %s 状态 %q 无效", rule.ID, entry.Product, entry.Status)
			}
			if entry.ControlPoints == nil {
				t.Fatalf("规则 %s 产品 %s 的 control_points 必须是数组，不能为 null", rule.ID, entry.Product)
			}
			if entry.Status != ProductSupportBlock && entry.Reason == "" {
				t.Fatalf("规则 %s 产品 %s 状态 %q 必须给出原因", rule.ID, entry.Product, entry.Status)
			}
			if entry.Status == ProductSupportUnsupported && len(entry.ControlPoints) != 0 {
				t.Fatalf("规则 %s 产品 %s 为 unsupported 时 control_points 应为空: %v", rule.ID, entry.Product, entry.ControlPoints)
			}
		}
	}
	if total != 20*len(productSupportProducts) {
		t.Fatalf("矩阵条目 = %d，期望 %d", total, 20*len(productSupportProducts))
	}
}

// TestBuiltinRuleProductSupportDoesNotOverstate 验证 block 只在产品存在已验证
// 同步点且规则事实可见时出现；observe/unknown 不得携带 block 声称。
func TestBuiltinRuleProductSupportDoesNotOverstate(t *testing.T) {
	for _, rule := range BuiltinRules() {
		requirement := ruleProductFactRequirements[rule.ID]
		for _, entry := range builtinRuleProductSupport(rule) {
			capabilities := productCanonicalCapabilities[entry.Product]
			switch entry.Status {
			case ProductSupportBlock:
				if !productBlockEligible(entry.Product, rule.ID) {
					t.Fatalf("规则 %s 产品 %s 未通过阻断验证或不在规则 block 范围，却标为 block", rule.ID, entry.Product)
				}
				blockCapable := false
				for _, point := range rule.ControlPoints {
					canonical, ok := ruleControlPointCanonical[point]
					if !ok {
						continue
					}
					capability, ok := capabilities[canonical]
					if ok && capability.Verified && capability.Synchronous && capability.FactsVisible {
						blockCapable = true
					}
				}
				if !blockCapable {
					t.Fatalf("规则 %s 产品 %s 标为 block，但该产品没有已验证同步点", rule.ID, entry.Product)
				}
				for _, fact := range requirement.required {
					if _, ok := capabilities[fact]; !ok {
						t.Fatalf("规则 %s 产品 %s 标为 block，但缺少事实来源 %s", rule.ID, entry.Product, fact)
					}
				}
				switch productBlockVerificationLevels[entry.Product] {
				case blockVerificationVerified:
					if entry.Reason != "" {
						t.Fatalf("规则 %s 产品 %s 为实机验证 block 时 reason 应为空，实际 %q", rule.ID, entry.Product, entry.Reason)
					}
				case blockVerificationHookProcess:
					if entry.Reason != "仅 hook 进程级验证，真实 codex exec 未完成" {
						t.Fatalf("规则 %s 产品 %s 为 hook 级 block 时必须注明限制，实际 %q", rule.ID, entry.Product, entry.Reason)
					}
				default:
					t.Fatalf("规则 %s 产品 %s 未完成阻断验证却标为 block", rule.ID, entry.Product)
				}
			case ProductSupportObserve:
				if len(entry.ControlPoints) == 0 {
					t.Fatalf("规则 %s 产品 %s 标为 observe，但没有可见控制点", rule.ID, entry.Product)
				}
			case ProductSupportUnknown:
				if entry.Reason == "" {
					t.Fatalf("规则 %s 产品 %s 标为 unknown 时必须说明原因", rule.ID, entry.Product)
				}
			case ProductSupportUnsupported:
			}
		}
	}
}

func productStatusMap(defaultStatus string, overrides map[string]string) map[string]string {
	out := make(map[string]string, len(productSupportProducts))
	for _, product := range productSupportProducts {
		out[product] = defaultStatus
	}
	for product, status := range overrides {
		out[product] = status
	}
	return out
}

// TestBuiltinRuleProductSupportExpectedStatuses 锁定收紧后的结论：只有
// claude-code 端到端验证可 block；codex 仅 hook 级验证可 block 并注明限制；
// Cursor/Kilo/Cline/Hermes/OpenClaw/Qoder/Qoder-CN/WorkBuddy 一律不得 block。
func TestBuiltinRuleProductSupportExpectedStatuses(t *testing.T) {
	claudeAndCodexBlock := productStatusMap(ProductSupportUnknown, map[string]string{
		"claude-code": ProductSupportBlock,
		"codex":       ProductSupportBlock,
	})
	for _, ruleID := range []string{
		"rt.command.download_exec",
		"rt.command.recursive_delete",
		"rt.command.privilege",
		"rt.command.obfuscated_exec",
		"rt.command.reverse_shell",
		"rt.path.sensitive_read",
		"rt.path.outside_workspace_write",
		"rt.egress.ip_literal",
		"rt.egress.private_network",
		"rt.egress.userinfo",
		RuleMCPToolPolicy,
		RuleSessionTaint,
		RuleResourceAbuse,
	} {
		assertProductStatuses(t, ruleID, claudeAndCodexBlock)
	}
	for _, ruleID := range []string{"rt.injection.hidden_unicode", "rt.injection.role_marker", RuleInjectionClassifier} {
		assertProductStatuses(t, ruleID, claudeAndCodexBlock)
	}

	// goal_drift 依赖意图事实：Claude Code 端到端验证，Codex 仅 Hook 进程级验证；
	// 其他产品不得 block。
	assertProductStatuses(t, RuleSessionGoalDrift, productStatusMap(ProductSupportUnknown, map[string]string{
		"claude-code": ProductSupportBlock,
		"codex":       ProductSupportBlock,
	}))

	// PreModelSwitch 只有 Claude 可见且不是已验证同步点。
	assertProductStatuses(t, RuleModelSwitchAllowlist, productStatusMap(ProductSupportUnsupported, map[string]string{
		"claude-code": ProductSupportObserve,
	}))

	// ModsAgentSpawn 只有 Claude 可观察。
	assertProductStatuses(t, RuleSessionDelegation, productStatusMap(ProductSupportUnsupported, map[string]string{
		"claude-code": ProductSupportObserve,
		// DSH 的委派事实来自 session/created，尚未完成实机验证。
		"deepseek-harness": ProductSupportUnknown,
	}))

	// usage 事件未实机验证：任何产品都不得 block（含 Claude）。
	assertProductStatuses(t, RuleModelUsageBudget, productStatusMap(ProductSupportUnknown, nil))

	// Codex 的 block 必须注明只有 hook 进程级验证。
	downloadRule, _ := BuiltinRuleByID("rt.command.download_exec")
	download := productSupportIndex(t, downloadRule)
	if got := download["claude-code"].Reason; got != "" {
		t.Fatalf("command 规则 Claude block reason = %q，期望空", got)
	}
	if got := download["codex"].Reason; got != "仅 hook 进程级验证，真实 codex exec 未完成" {
		t.Fatalf("command 规则 Codex block reason = %q", got)
	}
	for _, product := range []string{"cursor", "kilocode", "cline", "hermes", "openclaw", "qoder", "qoder-cn", "workbuddy", "deepseek-harness"} {
		entry := download[product]
		if entry.Status != ProductSupportUnknown {
			t.Fatalf("command 规则产品 %s 状态 = %q，期望 unknown（未实机验证）", product, entry.Status)
		}
		if !strings.Contains(entry.Reason, "未完成实机验证") || !strings.Contains(entry.Reason, "不得标记为 block") {
			t.Fatalf("command 规则产品 %s reason 未注明未验证: %q", product, entry.Reason)
		}
	}

	goalRule, _ := BuiltinRuleByID(RuleSessionGoalDrift)
	goal := productSupportIndex(t, goalRule)
	if got := goal["claude-code"].Status; got != ProductSupportBlock {
		t.Fatalf("goal_drift Claude Code 状态 = %q，期望 block", got)
	}
	if got := goal["claude-code"].Reason; got != "" {
		t.Fatalf("goal_drift Claude Code block reason = %q，期望空（端到端已验证）", got)
	}
	if got := goal["codex"].Status; got != ProductSupportBlock {
		t.Fatalf("goal_drift Codex 状态 = %q，期望 block（hook 路径实际可 deny）", got)
	}
	if got := goal["codex"].Reason; got != "仅 hook 进程级验证，真实 codex exec 未完成" {
		t.Fatalf("goal_drift Codex block reason = %q，期望注明 hook 级限制", got)
	}
	for _, product := range []string{"cursor", "kilocode", "cline", "hermes", "openclaw", "qoder", "qoder-cn", "workbuddy"} {
		if got := goal[product].Status; got != ProductSupportUnknown {
			t.Fatalf("goal_drift 产品 %s 状态 = %q，期望 unknown（不得因 Codex 修正而误标 block）", product, got)
		}
	}

	usageRule, _ := BuiltinRuleByID(RuleModelUsageBudget)
	usage := productSupportIndex(t, usageRule)
	if got := usage["claude-code"].Reason; !strings.Contains(got, "usage 事件未验证") {
		t.Fatalf("usage_budget Claude reason = %q", got)
	}
	if got := usage["codex"].Reason; !strings.Contains(got, "缺少 turn.usage 事件") {
		t.Fatalf("usage_budget Codex reason = %q", got)
	}

	// 关键控制点输出：产品原生事件名，Claude 的 usage 同时列出两个 Mods 事件。
	wantUsagePoints := []string{"PreToolUse", "ModsTurnComplete", "ModsSessionUsage"}
	if got := usage["claude-code"].ControlPoints; !slices.Equal(got, wantUsagePoints) {
		t.Fatalf("usage_budget Claude control_points = %v，期望 %v", got, wantUsagePoints)
	}
	if got := usage["codex"].ControlPoints; !slices.Equal(got, []string{"PreToolUse"}) {
		t.Fatalf("usage_budget Codex control_points = %v，期望 [PreToolUse]", got)
	}
	if got := goal["kilocode"].ControlPoints; !slices.Equal(got, []string{"tool.execute.before", "chat.message"}) {
		t.Fatalf("goal_drift Kilo control_points = %v，期望 [tool.execute.before chat.message]", got)
	}
	if got := goal["claude-code"].ControlPoints; !slices.Equal(got, []string{"PreToolUse", "UserPromptSubmit"}) {
		t.Fatalf("goal_drift Claude control_points = %v，期望 [PreToolUse UserPromptSubmit]", got)
	}
}

// TestBlockValidationMatchesProductSupport 验证 block 配置校验与能力矩阵一致：
// 只有至少一个产品达到 block 的规则才能配置 block。usage_budget 的矩阵全为
// unknown，Backend 必须拒绝其 block，避免用户配置一个展示为不可用的阻断模式。
func TestBlockValidationMatchesProductSupport(t *testing.T) {
	usage, ok := BuiltinRuleByID(RuleModelUsageBudget)
	if !ok {
		t.Fatal("缺少 usage_budget 规则")
	}
	if ruleHasBlockVerifiedProduct(usage) {
		t.Fatal("usage_budget 的矩阵中不应存在 block 产品")
	}
	if err := validateBuiltinRuleBlock(usage, nil); err == nil {
		t.Fatal("usage_budget 的 block 应被拒绝")
	}

	goal, ok := BuiltinRuleByID(RuleSessionGoalDrift)
	if !ok {
		t.Fatal("缺少 goal_drift 规则")
	}
	if !ruleHasBlockVerifiedProduct(goal) {
		t.Fatal("goal_drift 至少应在 Claude Code/Codex 上可 block")
	}
	if err := validateBuiltinRuleBlock(goal, nil); err != nil {
		t.Fatalf("goal_drift 的 block 应被接受: %v", err)
	}

	delegation, ok := BuiltinRuleByID(RuleSessionDelegation)
	if !ok {
		t.Fatal("缺少 delegation 规则")
	}
	if ruleHasBlockVerifiedProduct(delegation) {
		t.Fatal("delegation 的矩阵中不应存在 block 产品")
	}
}

func TestBuiltinRuleStatesCarryProductSupport(t *testing.T) {
	states, err := BuiltinRuleStates([]BuiltinRuleOverride{{ID: "rt.command.privilege", Enabled: boolPtr(false)}})
	if err != nil {
		t.Fatalf("BuiltinRuleStates: %v", err)
	}
	for _, state := range states {
		if len(state.ProductSupport) != len(productSupportProducts) {
			t.Fatalf("规则 %s 状态缺少 product_support", state.ID)
		}
	}
	byID := make(map[string]BuiltinRuleState, len(states))
	for _, state := range states {
		byID[state.ID] = state
	}
	privilege := byID["rt.command.privilege"]
	if privilege.Mode != ModeObserve || privilege.Enabled {
		t.Fatalf("覆盖语义被 product_support 改变: %+v", privilege)
	}
	if privilege.ProductSupport[0].Status != ProductSupportBlock {
		t.Fatalf("command 规则在 claude-code 应为 block: %+v", privilege.ProductSupport[0])
	}
}

// TestOpenAPIProductSupportContract 解析 api/openapi/axivow.yaml，确保契约包含
// product_support 及 GET/PUT 响应形状，避免实现与 OpenAPI 漂移。
func TestOpenAPIProductSupportContract(t *testing.T) {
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

	productSupport := openAPIMap(t, schemas["ProductSupport"])
	if got := productSupport["type"]; got != "object" {
		t.Fatalf("ProductSupport type = %v，期望 object", got)
	}
	required := openAPIStrings(t, productSupport["required"])
	for _, field := range []string{"product", "status", "control_points", "reason"} {
		if !slices.Contains(required, field) {
			t.Fatalf("ProductSupport required 缺少 %s: %v", field, required)
		}
	}
	properties := openAPIMap(t, productSupport["properties"])
	if got := openAPIStrings(t, openAPIMap(t, properties["status"])["enum"]); !slices.Equal(got, []string{"block", "observe", "unsupported", "unknown"}) {
		t.Fatalf("ProductSupport.status enum = %v", got)
	}
	if got := openAPIStrings(t, openAPIMap(t, properties["product"])["enum"]); !slices.Equal(got, productSupportProducts) {
		t.Fatalf("ProductSupport.product enum = %v，期望 %v", got, productSupportProducts)
	}
	if got := openAPIMap(t, properties["control_points"])["type"]; got != "array" {
		t.Fatalf("ProductSupport.control_points type = %v，期望 array", got)
	}

	state := openAPIMap(t, schemas["BuiltinRuleState"])
	if !slices.Contains(openAPIStrings(t, state["required"]), "product_support") {
		t.Fatal("BuiltinRuleState required 缺少 product_support")
	}
	productSupportProperty := openAPIMap(t, openAPIMap(t, state["properties"])["product_support"])
	if got := openAPIMap(t, productSupportProperty["items"])["$ref"]; got != "#/components/schemas/ProductSupport" {
		t.Fatalf("BuiltinRuleState.product_support items = %v", got)
	}

	config := openAPIMap(t, schemas["RuntimeProtectionConfig"])
	if got := openAPIMap(t, openAPIMap(t, openAPIMap(t, config["properties"])["builtin_rules"])["items"])["$ref"]; got != "#/components/schemas/BuiltinRuleState" {
		t.Fatalf("RuntimeProtectionConfig.builtin_rules items = %v", got)
	}

	save := openAPIMap(t, schemas["RuntimeProtectionSaveResponse"])
	if !slices.Contains(openAPIStrings(t, save["required"]), "builtin_rules") {
		t.Fatal("RuntimeProtectionSaveResponse required 缺少 builtin_rules")
	}
	if got := openAPIMap(t, openAPIMap(t, openAPIMap(t, save["properties"])["builtin_rules"])["items"])["$ref"]; got != "#/components/schemas/BuiltinRuleState" {
		t.Fatalf("RuntimeProtectionSaveResponse.builtin_rules items = %v", got)
	}

	// 敏感信息防护不再拥有内置运行时规则；契约必须显式排除。
	sensitiveConfig := openAPIMap(t, schemas["SensitiveProtectionConfig"])
	if _, exists := openAPIMap(t, sensitiveConfig["properties"])["builtin_rules"]; exists {
		t.Fatal("SensitiveProtectionConfig 不应再包含 builtin_rules")
	}
	sensitiveSave := openAPIMap(t, schemas["SensitiveProtectionSaveResponse"])
	if _, exists := openAPIMap(t, sensitiveSave["properties"])["builtin_rules"]; exists {
		t.Fatal("SensitiveProtectionSaveResponse 不应再包含 builtin_rules")
	}
}

func openAPIChild(t *testing.T, node any, keys ...string) any {
	t.Helper()
	current := node
	for _, key := range keys {
		current = openAPIMap(t, current)[key]
	}
	return current
}

func openAPIMap(t *testing.T, value any) map[string]any {
	t.Helper()
	node, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("OpenAPI 节点类型 = %T，期望映射", value)
	}
	return node
}

func openAPIStrings(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("OpenAPI 节点类型 = %T，期望数组", value)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("OpenAPI 数组元素类型 = %T，期望字符串", item)
		}
		out = append(out, text)
	}
	return out
}
