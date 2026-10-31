package agentgrpc

import (
	"strings"
	"testing"
)

func TestSanitizeValueReplacesNUL(t *testing.T) {
	input := map[string]any{
		"stdout": "line1\x00line2",
		"nested": map[string]any{"text": "a\x00b"},
		"list":   []any{"x\x00y", 3},
	}
	out := sanitizeValue(input).(map[string]any)
	if strings.ContainsRune(out["stdout"].(string), '\x00') {
		t.Fatal("stdout 仍含 NUL")
	}
	if out["stdout"] != "line1�line2" {
		t.Fatalf("stdout = %q", out["stdout"])
	}
	nested := out["nested"].(map[string]any)
	if nested["text"] != "a�b" {
		t.Fatalf("nested = %q", nested["text"])
	}
	list := out["list"].([]any)
	if list[0] != "x�y" || list[1] != 3 {
		t.Fatalf("list = %#v", list)
	}
}

func TestSanitizeJSONBytes(t *testing.T) {
	raw := []byte(`{"a":"x\u0000y","b":"keep\\u0000literal"}`)
	out := sanitizeJSONBytes(raw)
	if strings.Contains(string(out), `\u0000y`) {
		t.Fatalf("NUL escape 未清理: %s", out)
	}
	if !strings.Contains(string(out), `\\u0000literal`) {
		t.Fatalf("字面量转义不应被改写: %s", out)
	}
	plain := []byte(`{"a":"ok"}`)
	if string(sanitizeJSONBytes(plain)) != string(plain) {
		t.Fatal("不含 NUL 的 JSON 不应被重新编码")
	}
}
