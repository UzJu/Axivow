package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScrubDetectsSecretInNestedToolInput(t *testing.T) {
	fields := map[string]any{
		"tool_name": "Bash",
		"tool_input": map[string]any{
			"command": "export TOKEN=sk-ant-0123456789abcdef && run",
			"args":    []any{"--key", "ghp_abcdefghijklmnopqrstuvwxyz012345"},
		},
	}
	result := ScrubFields(fields)

	rendered := mustJSONString(t, result.Fields)
	if strings.Contains(rendered, "sk-ant-0123456789abcdef") || strings.Contains(rendered, "ghp_abcdefghijklmnopqrstuvwxyz012345") {
		t.Fatalf("脱敏后仍含密钥: %s", rendered)
	}
	if !strings.Contains(rendered, "[已脱敏:secret.api_key]") {
		t.Fatalf("缺少脱敏占位符: %s", rendered)
	}
	if !result.Matches["secret.api_key"] {
		t.Fatal("应记录分类匹配")
	}
	found := false
	for _, d := range result.Detections {
		if d.Category == "secret.api_key" && strings.HasPrefix(d.Field, "tool_input") {
			found = true
		}
	}
	if !found {
		t.Fatalf("检测应定位到 tool_input 下的字段: %+v", result.Detections)
	}
	// 输入不被原地修改。
	if !strings.Contains(fields["tool_input"].(map[string]any)["command"].(string), "sk-ant-") {
		t.Fatal("ScrubFields 不应修改输入 map")
	}
}

func TestScrubCreditCardUsesLuhn(t *testing.T) {
	valid := "4111 1111 1111 1111" // Luhn 有效
	invalid := "4111 1111 1111 1112"
	result := ScrubFields(map[string]any{"prompt": "card " + valid + " other " + invalid})
	text := result.Fields["prompt"].(string)
	if strings.Contains(text, "4111 1111 1111 1111") {
		t.Fatal("Luhn 有效卡号未被脱敏")
	}
	if !strings.Contains(text, invalid) {
		t.Fatal("Luhn 无效数字不应被误判为卡号")
	}
	if !result.Matches["pii.credit_card"] {
		t.Fatal("应记录 pii.credit_card 匹配")
	}
}

func TestScrubJSONPreservesStructureAndScrubs(t *testing.T) {
	raw := []byte(`{"hook_event_name":"PreToolUse","unknown_future_field":{"nested":1},"prompt":"key sk-ant-0123456789abcdef"}`)
	out, detections, ok := ScrubJSON(raw)
	if !ok {
		t.Fatal("有效 JSON 应解析成功")
	}
	if strings.Contains(string(out), "sk-ant-0123456789abcdef") {
		t.Fatalf("原始载荷未脱敏: %s", out)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsed["unknown_future_field"]; !ok {
		t.Fatal("未知字段应保留")
	}
	foundCategory := false
	for key, d := range detections {
		if d.Category == "secret.api_key" && strings.HasPrefix(key, "native_payload") {
			foundCategory = true
		}
	}
	if !foundCategory {
		t.Fatalf("应记录原始载荷中的分类: %+v", detections)
	}
}

func TestScrubJSONDropsUnparseable(t *testing.T) {
	out, _, ok := ScrubJSON([]byte("not-json sk-ant-0123456789abcdef"))
	if ok || out != nil {
		t.Fatal("无法解析的载荷必须丢弃，避免凭证泄漏")
	}
}

func TestCoverageMarksAbsentFieldsNotObserved(t *testing.T) {
	result := ScrubFields(map[string]any{"prompt": "hi"})
	states := map[string]CoverageState{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
	}
	if states["prompt"] != CoverageObserved {
		t.Fatal("prompt 应为 observed")
	}
	if states["tool_input"] != CoverageNotObserved {
		t.Fatal("缺失的 tool_input 必须显式 not_observed，不能视为已检查")
	}
	// permission 不是 normalize 会产生的字段，不应进入覆盖清单，避免永远 not_observed。
	if _, ok := states["permission"]; ok {
		t.Fatal("permission 不应出现在已知字段/覆盖清单中")
	}
}

func TestKnownDetectorCategories(t *testing.T) {
	cats := KnownDetectorCategories()
	want := map[string]bool{
		"secret.api_key": true, "secret.private_key": true,
		"credential.password": true, "pii.email": true,
		"pii.phone": true, "pii.credit_card": true,
	}
	if len(cats) != len(want) {
		t.Fatalf("分类数量不符: %v", cats)
	}
	for i, c := range cats {
		if !want[c] {
			t.Fatalf("出现未预期分类: %q", c)
		}
		if i > 0 && cats[i-1] > c {
			t.Fatalf("分类清单应按字典序排序: %v", cats)
		}
	}
	// 返回副本：修改结果不应影响后续调用。
	cats[0] = "tampered"
	if KnownDetectorCategories()[0] == "tampered" {
		t.Fatal("KnownDetectorCategories 应返回副本")
	}
}

func mustJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
