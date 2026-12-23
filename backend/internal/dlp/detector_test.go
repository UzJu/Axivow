package dlp

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuiltinDetectors(t *testing.T) {
	detectors := BuiltinDetectors()
	if len(detectors) < 30 {
		t.Fatalf("内置检测器数量不足 = %d", len(detectors))
	}
	want := map[string]string{
		"secret.api_key":      `(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})`,
		"secret.private_key":  `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`,
		"credential.password": `(?i)(password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|client[_-]?secret|auth[_-]?token)\s*[:=]\s*["']?[^\s"']{8,}["']?`,
		"pii.phone":           `\+\d{8,15}|\+\d{1,3}[ -]\d{7,12}|\(\d{2,4}\)[ -]?\d{3}[ -]\d{4}|\d{2,4}[ -]\d{3,4}[ -]\d{4}|\d{3,4}[ -]\d{7,8}|\b1[3-9]\d{9}\b`,
		"pii.credit_card":     `(?:\d[ -]?){12,18}\d`,
	}
	present := map[string]bool{}
	for _, d := range detectors {
		present[d.Category] = true
		if expect, ok := want[d.Category]; ok && expect != d.Pattern {
			t.Errorf("分类 %s 的正则 = %q，期望 %q", d.Category, d.Pattern, expect)
		}
		if !d.Enabled || !d.Builtin {
			t.Errorf("分类 %s 必须是 Enabled/Builtin", d.Category)
		}
	}
	for _, category := range []string{
		"cloud.aws_access_key",
		"cloud.aliyun_access_key",
		"cloud.tencent_secret_id",
		"finance.iban",
		"finance.crypto_wallet",
		"pii.cn_id",
		"pii.us_ssn",
		"pii.passport",
		"secret.jwt",
		"secret.connection_string",
	} {
		if !present[category] {
			t.Errorf("内置检测器缺少分类 %s", category)
		}
	}
	if err := ValidateDetectors(detectors); err != nil {
		t.Fatalf("内置检测器应通过校验: %v", err)
	}
	// 返回值是副本，修改不影响包内状态。
	detectors[0].Pattern = "x"
	if BuiltinDetectors()[0].Pattern == "x" {
		t.Fatal("BuiltinDetectors 应返回副本")
	}
}

func TestCryptoWalletDetectorMatchesNanoAddresses(t *testing.T) {
	wallet := ""
	for _, detector := range BuiltinDetectors() {
		if detector.Category == "finance.crypto_wallet" {
			wallet = detector.Pattern
		}
	}
	if wallet == "" {
		t.Fatal("缺少 finance.crypto_wallet 内置规则")
	}
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"pay to nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3", true},
		{"xrb_1111111111111111111111111111111111111111111111111111hifc8npp", true},
		// Nano 地址字母表不含 0/2/l/v，长度固定为 60 位。
		{"nano_0t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3", false},
		{"nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr", false},
	} {
		got, _, err := TestPattern(wallet, tc.value, "")
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("finance.crypto_wallet 匹配 %q = %v，期望 %v", tc.value, got, tc.want)
		}
	}
}

func TestPhoneDetectorRejectsIDsAndDates(t *testing.T) {
	phone := ""
	for _, detector := range BuiltinDetectors() {
		if detector.Category == "pii.phone" {
			phone = detector.Pattern
		}
	}
	if phone == "" {
		t.Fatal("缺少 pii.phone 内置规则")
	}
	for _, value := range []string{
		"2026-10-31",
		"2026-10-31T14:07:22.571Z",
		"910c2ddc-4806-4f0e-97e2-868917d25806",
		"516f87be-b28b-462c-99f0-12345678fe5",
		"collapsed-26cd14b3-83eb-4d59-a2ae-d1234567890",
	} {
		sampleMatches, _, err := TestPattern(phone, value, "")
		if err != nil {
			t.Fatal(err)
		}
		if sampleMatches {
			t.Fatalf("电话号码规则不应匹配 %q", value)
		}
	}
	for _, value := range []string{
		"+86 138 0013 8000",
		"+8613800138000",
		"13800138000",
		"010-12345678",
		"(555) 123-4567",
	} {
		sampleMatches, _, err := TestPattern(phone, value, "")
		if err != nil {
			t.Fatal(err)
		}
		if !sampleMatches {
			t.Fatalf("电话号码规则应匹配 %q", value)
		}
	}
}

func TestMergeBuiltins(t *testing.T) {
	base := len(BuiltinDetectors())
	merged, err := MergeBuiltins([]Detector{
		{Category: "pii.phone", Name: "自定义电话", Pattern: `\b\d{11}\b`, Validator: "none", Enabled: false},
		{Category: "pii.ipv4", Name: "IPv4 地址", Description: "检测 IPv4", Pattern: `\b\d{1,3}(\.\d{1,3}){3}\b`, Validator: "none", Enabled: true},
	})
	if err != nil {
		t.Fatalf("MergeBuiltins: %v", err)
	}
	if len(merged) != base+1 {
		t.Fatalf("合并后数量 = %d，期望 %d", len(merged), base+1)
	}
	for i := 1; i < len(merged); i++ {
		if merged[i-1].Category >= merged[i].Category {
			t.Fatalf("结果未按 category 排序: %q >= %q", merged[i-1].Category, merged[i].Category)
		}
	}
	byCategory := map[string]Detector{}
	for _, d := range merged {
		byCategory[d.Category] = d
	}
	phone := byCategory["pii.phone"]
	if phone.Pattern != `\b\d{11}\b` || phone.Name != "自定义电话" || phone.Enabled || !phone.Builtin {
		t.Fatalf("内置分类覆盖结果不符合预期: %+v", phone)
	}
	ipv4 := byCategory["pii.ipv4"]
	if ipv4.Builtin || !ipv4.Enabled {
		t.Fatalf("新增分类 Builtin 必须为 false: %+v", ipv4)
	}
}

func TestMergeBuiltinsRejectsInvalid(t *testing.T) {
	cases := []struct {
		name   string
		custom []Detector
	}{
		{"非法正则", []Detector{{Category: "pii.email", Pattern: `(unclosed`, Validator: "none", Enabled: true}}},
		{"非法分类", []Detector{{Category: "PII.Email", Pattern: `x`, Validator: "none", Enabled: true}}},
		{"非法 validator", []Detector{{Category: "pii.email", Pattern: `x`, Validator: "iban", Enabled: true}}},
		{"重复分类", []Detector{
			{Category: "pii.ipv4", Pattern: `x`, Validator: "none", Enabled: true},
			{Category: "pii.ipv4", Pattern: `y`, Validator: "none", Enabled: true},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := MergeBuiltins(tc.custom); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

func TestValidateDetectorLimits(t *testing.T) {
	tooMany := make([]Detector, 101)
	for i := range tooMany {
		tooMany[i] = Detector{Category: "x.y", Pattern: "a", Validator: "none"}
	}
	if err := ValidateDetectors(tooMany); err == nil {
		t.Fatal("超过 100 个检测器应被拒绝")
	}
	longPattern := strings.Repeat("a", 513)
	if err := ValidateDetectors([]Detector{{Category: "x.y", Pattern: longPattern}}); err == nil {
		t.Fatal("超长正则应被拒绝")
	}
}

func TestTestPattern(t *testing.T) {
	sample, counter, err := TestPattern(`\b\d{3}-\d{4}\b`, "电话 555-1234", "没有号码")
	if err != nil {
		t.Fatalf("TestPattern: %v", err)
	}
	if !sample || counter {
		t.Fatalf("sampleMatches=%v counterMatches=%v，期望 true/false", sample, counter)
	}
	if _, _, err := TestPattern(`(unclosed`, "", ""); err == nil {
		t.Fatal("非法正则应返回错误")
	}
}

func validDetectors() []Detector {
	return BuiltinDetectors()
}

func TestValidateConfig(t *testing.T) {
	detectors := validDetectors()
	valid := []Rule{{ID: "mask-phones", Priority: 100, Event: "UserPromptSubmit", Field: "prompt", Detector: "pii.phone", Action: "deny"}}
	if err := ValidateConfig(ModeObserve, nil, detectors, valid); err != nil {
		t.Fatalf("合法规则被拒绝: %v", err)
	}
	if err := ValidateConfig(ModeBlock, nil, detectors, valid); err != nil {
		t.Fatalf("合法 Block 规则被拒绝: %v", err)
	}
	blockRedact := Rule{ID: "redact-tool", Priority: 10, Event: "PreToolUse", Field: "tool_input", Detector: "secret.api_key", Action: "redact"}
	if err := ValidateConfig(ModeBlock, nil, detectors, []Rule{blockRedact}); err != nil {
		t.Fatalf("合法改写规则被拒绝: %v", err)
	}

	disabled := validDetectors()
	for i := range disabled {
		if disabled[i].Category == "pii.phone" {
			disabled[i].Enabled = false
		}
	}

	cases := []struct {
		name      string
		mode      string
		detectors []Detector
		rules     []Rule
	}{
		{"非法 mode", "audit", detectors, nil},
		{"空规则 id", ModeObserve, detectors, []Rule{{ID: "", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "deny"}}},
		{"重复规则 id", ModeObserve, detectors, []Rule{
			{ID: "a", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "deny"},
			{ID: "a", Event: "PreToolUse", Detector: "pii.phone", Action: "deny"},
		}},
		{"未知事件", ModeObserve, detectors, []Rule{{ID: "a", Event: "NotAnEvent", Detector: "pii.phone", Action: "deny"}}},
		{"未知检测器", ModeObserve, detectors, []Rule{{ID: "a", Event: "UserPromptSubmit", Detector: "pii.iban", Action: "deny"}}},
		{"禁用检测器", ModeObserve, disabled, []Rule{{ID: "a", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "deny"}}},
		{"非法 action", ModeObserve, detectors, []Rule{{ID: "a", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "allow"}}},
		{"负 priority", ModeObserve, detectors, []Rule{{ID: "a", Priority: -1, Event: "UserPromptSubmit", Detector: "pii.phone", Action: "deny"}}},
		{"Block 非同步事件 deny", ModeBlock, detectors, []Rule{{ID: "a", Event: "PostToolUse", Detector: "pii.phone", Action: "deny"}}},
		{"Block 改写非 PreToolUse", ModeBlock, detectors, []Rule{{ID: "a", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "redact"}}},
		{"Block 改写非 tool_input", ModeBlock, detectors, []Rule{{ID: "a", Event: "PreToolUse", Field: "cwd", Detector: "pii.phone", Action: "redact"}}},
		{"非法规则 mode", ModeObserve, detectors, []Rule{{ID: "a", Event: "UserPromptSubmit", Detector: "pii.phone", Action: "deny", Mode: "audit"}}},
		{"规则 block 非同步 deny", ModeObserve, detectors, []Rule{{ID: "a", Event: "PostToolUse", Detector: "pii.phone", Action: "deny", Mode: ModeBlock}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateConfig(tc.mode, nil, tc.detectors, tc.rules); err == nil {
				t.Fatal("应被拒绝")
			}
		})
	}
}

func TestRenderParseRoundTrip(t *testing.T) {
	merged, err := MergeBuiltins(nil)
	if err != nil {
		t.Fatalf("MergeBuiltins: %v", err)
	}
	rules := []Rule{
		{ID: "deny-api-keys", Priority: 200, Event: "PreToolUse", Field: "tool_input", Detector: "secret.api_key", Action: "deny", Mode: ModeBlock},
		{ID: "mask-phones", Priority: 100, Event: "UserPromptSubmit", Field: "prompt", Detector: "pii.phone", Action: "deny", Mode: ModeObserve},
	}
	text, err := RenderPolicyYAML("sensitive-protection", ModeObserve, nil, merged, rules)
	if err != nil {
		t.Fatalf("RenderPolicyYAML: %v", err)
	}
	for _, want := range []string{
		"apiVersion: axivow/v1",
		"kind: RuntimePolicy",
		"name: sensitive-protection",
		"failureMode: open",
		"detectors:",
		"category: pii.phone",
		"mode: block",
		"mode: observe",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("渲染 YAML 缺少 %q:\n%s", want, text)
		}
	}
	// spec.mode 加上两条规则的 mode；规则级 mode 会逐条写入 then。
	if got := strings.Count(text, "mode:"); got != 3 {
		t.Fatalf("渲染 YAML 中 mode 条目 = %d，期望 3:\n%s", got, text)
	}
	// 规则保持输入顺序，检测器按分类排序。
	if strings.Index(text, "id: deny-api-keys") > strings.Index(text, "id: mask-phones") {
		t.Fatalf("规则顺序被改变:\n%s", text)
	}
	if strings.Index(text, "category: pii.credit_card") > strings.Index(text, "category: pii.phone") {
		t.Fatalf("检测器未按分类排序:\n%s", text)
	}

	mode, products, detectors, parsedRules, err := ParsePolicyConfig(text)
	if err != nil {
		t.Fatalf("ParsePolicyConfig: %v", err)
	}
	if mode != ModeObserve {
		t.Fatalf("mode = %q，期望 observe", mode)
	}
	if products != nil {
		t.Fatalf("未声明 scope 时 products = %v，期望 nil", products)
	}
	if !reflect.DeepEqual(detectors, merged) {
		t.Fatalf("检测器往返不一致:\n got %+v\nwant %+v", detectors, merged)
	}
	if !reflect.DeepEqual(parsedRules, rules) {
		t.Fatalf("规则往返不一致:\n got %+v\nwant %+v", parsedRules, rules)
	}
}

// TestRenderScopedRedactRoundTrip：产品专有的可改写控制点只有在
// spec.scope.products 显式声明时才能渲染为 redact，且 scope 能读回。
func TestRenderScopedRedactRoundTrip(t *testing.T) {
	merged, err := MergeBuiltins(nil)
	if err != nil {
		t.Fatalf("MergeBuiltins: %v", err)
	}
	rules := []Rule{{
		ID: "cursor-redact", Priority: 100, Event: "preToolUse",
		Field: "tool_input.command", Detector: "secret.api_key",
		Action: ActionRedact, Replacement: "[redacted]",
	}}
	text, err := RenderPolicyYAML("cursor-protection", ModeBlock, []string{"cursor"}, merged, rules)
	if err != nil {
		t.Fatalf("RenderPolicyYAML(cursor redact): %v", err)
	}
	for _, want := range []string{"scope:", "products:", "- cursor", "action: redact"} {
		if !strings.Contains(text, want) {
			t.Fatalf("渲染 YAML 缺少 %q:\n%s", want, text)
		}
	}
	if _, err := RenderPolicyYAML("cursor-protection", ModeBlock, nil, merged, rules); err == nil {
		t.Fatal("未声明 scope.products 的 cursor redact 必须被拒绝")
	}
	mode, products, _, parsedRules, err := ParsePolicyConfig(text)
	if err != nil {
		t.Fatalf("ParsePolicyConfig: %v", err)
	}
	if mode != ModeBlock || !reflect.DeepEqual(products, []string{"cursor"}) {
		t.Fatalf("读回 mode/products = (%q, %v)，期望 (block, [cursor])", mode, products)
	}
	if !reflect.DeepEqual(parsedRules, rules) {
		t.Fatalf("规则往返不一致:\n got %+v\nwant %+v", parsedRules, rules)
	}
}

func TestRenderRequiresValidConfig(t *testing.T) {
	merged, err := MergeBuiltins(nil)
	if err != nil {
		t.Fatalf("MergeBuiltins: %v", err)
	}
	badRules := []Rule{{ID: "a", Event: "NotAnEvent", Detector: "pii.email", Action: "deny"}}
	if _, err := RenderPolicyYAML("x", ModeObserve, nil, merged, badRules); err == nil {
		t.Fatal("渲染非法规则应失败")
	}
	if _, err := RenderPolicyYAML("x", "audit", nil, merged, nil); err == nil {
		t.Fatal("渲染非法 mode 应失败")
	}
}

func TestParsePolicyConfigRejectsWrongDocument(t *testing.T) {
	for _, text := range []string{
		"apiVersion: other/v1\nkind: RuntimePolicy\nspec:\n  mode: observe\n",
		"apiVersion: axivow/v1\nkind: Other\nspec:\n  mode: observe\n",
	} {
		if _, _, _, _, err := ParsePolicyConfig(text); err == nil {
			t.Fatalf("应拒绝文档: %s", text)
		}
	}
}

func TestKnownEvents(t *testing.T) {
	if got := len(KnownEvents()); got != 33 {
		t.Fatalf("事件数量 = %d，期望 33", got)
	}
	if got := len(SynchronousEvents()); got != 5 {
		t.Fatalf("同步事件数量 = %d，期望 5（UserPromptSubmit/PreToolUse/PermissionRequest/ConfigChange/PostToolBatch）", got)
	}
	events := KnownEvents()
	events[0] = "mutated"
	if KnownEvents()[0] == "mutated" {
		t.Fatal("KnownEvents 应返回副本")
	}
}
