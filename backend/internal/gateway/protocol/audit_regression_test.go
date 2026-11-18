package protocol

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// 审计反例回归：A01 Responses 输入联合类型、A02 Anthropic 工具业务字段。
// 这些用例在修复前会以“解析成功但没有文本”静默通过。

func TestResponsesExtractsEverySupportedInputShape(t *testing.T) {
	cases := []struct {
		name string
		body string
		want map[string]string
	}{
		{
			name: "省略 message.type",
			body: `{"model":"test","input":[{"role":"user","content":[{"type":"input_text","text":"13800138000"}]}]}`,
			want: map[string]string{"$.input[0].content[0].text": "13800138000"},
		},
		{
			name: "content 为字符串",
			body: `{"model":"test","input":[{"type":"message","role":"user","content":"13800138000"}]}`,
			want: map[string]string{"$.input[0].content": "13800138000"},
		},
		{
			name: "function_call_output",
			body: `{"model":"test","input":[{"type":"function_call_output","call_id":"c1","output":"13800138000"}]}`,
			want: map[string]string{"$.input[0].output": "13800138000"},
		},
		{
			name: "function_call arguments",
			body: `{"model":"test","input":[{"type":"function_call","call_id":"c1","name":"f","arguments":"{\"phone\":\"13800138000\"}"}]}`,
			want: map[string]string{"$.input[0].arguments": `{"phone":"13800138000"}`},
		},
		{
			name: "顶层字符串 input",
			body: `{"model":"test","input":"13800138000"}`,
			want: map[string]string{"$.input": "13800138000"},
		},
		{
			name: "reasoning summary",
			body: `{"model":"test","input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"13800138000"}]}]}`,
			want: map[string]string{"$.input[0].summary[0].text": "13800138000"},
		},
		{
			name: "图片 part 不含文本但不算不完整",
			body: `{"model":"test","input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:x"},{"type":"input_text","text":"hi"}]}]}`,
			want: map[string]string{"$.input[0].content[1].text": "hi"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields, err := (Responses{}).ExtractRequest([]byte(tc.body))
			if err != nil {
				t.Fatalf("ExtractRequest: %v", err)
			}
			for path, want := range tc.want {
				if got, ok := lookupField(fields, path); !ok || got != want {
					t.Fatalf("%s = %q ok=%v，期望 %q", path, got, ok, want)
				}
			}
		})
	}
}

func TestResponsesReportsIncompleteForUnreadableShape(t *testing.T) {
	cases := map[string]string{
		"未知 item 类型":      `{"input":[{"type":"brand_new_item","payload":{"text":"x"}}]}`,
		"未知 content part": `{"input":[{"role":"user","content":[{"type":"brand_new_part","payload":"x"}]}]}`,
		"content 为对象":     `{"input":[{"role":"user","content":{"text":"x"}}]}`,
		"output 非字符串":     `{"input":[{"type":"function_call_output","output":{"text":"x"}}]}`,
		"input 为数字":       `{"input":42}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := (Responses{}).ExtractRequest([]byte(body)); !errors.Is(err, ErrIncompleteInspection) {
				t.Fatalf("err = %v，期望 ErrIncompleteInspection", err)
			}
		})
	}
}

func TestAnthropicScansAllToolInputBusinessValues(t *testing.T) {
	body := []byte(`{"messages":[
      {"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"lookup","input":{
        "id":"13800138000","name":"13800138000","type":"13800138000",
        "nested":{"id":"13800138000"}
      }}]}]}`)
	fields, err := (Anthropic{}).ExtractRequest(body)
	if err != nil {
		t.Fatalf("ExtractRequest: %v", err)
	}
	base := "$.messages[0].content[0].input"
	for _, path := range []string{
		base + ".id", base + ".name", base + ".type", base + ".nested.id",
	} {
		if got, ok := lookupField(fields, path); !ok || got != "13800138000" {
			t.Fatalf("%s = %q ok=%v，期望 13800138000", path, got, ok)
		}
	}
}

func TestAnthropicReportsIncompleteOnBudgetAndUnknownBlocks(t *testing.T) {
	// 嵌套深度不再是限制：合法业务对象可以任意深。字段数超预算才是不完整。
	deep := `{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":` +
		strings.Repeat(`{"child":`, 12) + `"13800138000"` + strings.Repeat(`}`, 12) + `}]}]}`
	fields, err := (Anthropic{}).ExtractRequest([]byte(deep))
	if err != nil {
		t.Fatalf("深层业务对象应可检查: %v", err)
	}
	found := false
	for _, f := range fields {
		if f.Value == "13800138000" {
			found = true
		}
	}
	if !found {
		t.Fatal("深层值未被提取")
	}

	// 字段数超过 maxJSONFields：报告不完整，不能静默截断。
	items := make([]string, maxJSONFields+2)
	for i := range items {
		items[i] = `"k` + strconv.Itoa(i) + `":"v"`
	}
	tooMany := `{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{` +
		strings.Join(items, ",") + `}}]}]}`
	if _, err := (Anthropic{}).ExtractRequest([]byte(tooMany)); !errors.Is(err, ErrIncompleteInspection) {
		t.Fatalf("字段超预算 err = %v，期望 ErrIncompleteInspection", err)
	}
	unknown := `{"messages":[{"role":"user","content":[{"type":"brand_new_block","payload":"x"}]}]}`
	if _, err := (Anthropic{}).ExtractRequest([]byte(unknown)); !errors.Is(err, ErrIncompleteInspection) {
		t.Fatalf("未知 block err = %v，期望 ErrIncompleteInspection", err)
	}
	badContent := `{"messages":[{"role":"user","content":{"text":"x"}}]}`
	if _, err := (Anthropic{}).ExtractRequest([]byte(badContent)); !errors.Is(err, ErrIncompleteInspection) {
		t.Fatalf("content 为对象 err = %v，期望 ErrIncompleteInspection", err)
	}
}

// thinking 与图片仍然严格跳过，且不算不完整。
func TestAnthropicSkipsNonTextBlocksWithoutIncomplete(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","content":[
      {"type":"thinking","thinking":"secret","signature":"sig"},
      {"type":"image","source":{"type":"base64","data":"AAA"}},
      {"type":"text","text":"ok"}]}]}`)
	fields, err := (Anthropic{}).ExtractRequest(body)
	if err != nil {
		t.Fatalf("ExtractRequest: %v", err)
	}
	if len(fields) != 1 || fields[0].Value != "ok" {
		t.Fatalf("fields = %+v", fields)
	}
}
