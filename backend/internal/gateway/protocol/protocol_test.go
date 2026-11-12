package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpenAIExtractChat(t *testing.T) {
	body := []byte(`{"model":"gpt-4o","messages":[
      {"role":"system","content":"be nice"},
      {"role":"user","content":[{"type":"text","text":"my phone is 13800138000"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAA"}}]},
      {"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"x\":1}"}}]},
      {"role":"tool","tool_call_id":"c1","content":"result"}
    ]}`)
	fields, err := OpenAI{}.ExtractRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"$.messages[0].content":                          "be nice",
		"$.messages[1].content[0].text":                  "my phone is 13800138000",
		"$.messages[2].tool_calls[0].function.arguments": `{"x":1}`,
		"$.messages[3].content":                          "result",
	}
	for path, val := range want {
		got, ok := lookupField(fields, path)
		if !ok || got != val {
			t.Errorf("%s: got %q ok=%v, want %q", path, got, ok, val)
		}
	}
	if len(fields) != len(want) {
		t.Errorf("unexpected fields: %+v", fields)
	}
}

func TestOpenAIExtractCompletionsPrompt(t *testing.T) {
	t.Run("string prompt", func(t *testing.T) {
		body := []byte(`{"model":"gpt-3.5-turbo-instruct","prompt":"call 13800138000","max_tokens":16}`)
		fields, err := OpenAI{}.ExtractRequest(body)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := lookupField(fields, "$.prompt"); !ok || got != "call 13800138000" {
			t.Fatalf("$.prompt = %q ok=%v, fields=%+v", got, ok, fields)
		}
	})
	t.Run("array prompt and messages both extracted", func(t *testing.T) {
		body := []byte(`{"prompt":["first 13800138000","second"],"messages":[{"role":"user","content":"chat"}]}`)
		fields, err := OpenAI{}.ExtractRequest(body)
		if err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]string{
			"$.prompt[0]":           "first 13800138000",
			"$.prompt[1]":           "second",
			"$.messages[0].content": "chat",
		} {
			if got, ok := lookupField(fields, path); !ok || got != want {
				t.Errorf("%s = %q ok=%v, want %q", path, got, ok, want)
			}
		}
		if len(fields) != 3 {
			t.Fatalf("fields = %+v", fields)
		}
	})
	t.Run("token array prompt is ignored", func(t *testing.T) {
		fields, err := OpenAI{}.ExtractRequest([]byte(`{"prompt":[1,2,3]}`))
		if err != nil {
			t.Fatal(err)
		}
		if len(fields) != 0 {
			t.Fatalf("token arrays carry no text: %+v", fields)
		}
	})
}

// TestOpenAICompletionsPromptPathIsRewritable proves the extracted path matches
// the JSON walker used for request redaction.
func TestOpenAICompletionsPromptPathIsRewritable(t *testing.T) {
	body := []byte(`{"prompt":["call 13800138000"]}`)
	fields, err := OpenAI{}.ExtractRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupField(fields, "$.prompt[0]"); !ok {
		t.Fatalf("prompt path missing: %+v", fields)
	}
	out, err := ApplyFieldReplacements(body, map[string]string{"$.prompt[0]": "[[PII_PHONE_CN]]"})
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Prompt []string `json:"prompt"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("invalid json after replacement: %s", out)
	}
	if len(v.Prompt) != 1 || v.Prompt[0] != "[[PII_PHONE_CN]]" {
		t.Fatalf("prompt not replaced: %s", out)
	}
}

func TestAnthropicExtract(t *testing.T) {
	body := []byte(`{
      "model":"claude-sonnet-4-5",
      "system":[{"type":"text","text":"sys"},{"type":"text","text":"sys2","cache_control":{"type":"ephemeral"}}],
      "messages":[
        {"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAA"}}]},
        {"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{"city":"SF","note":"call 13800138000"}}]},
        {"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok"}]}]}
      ]}`)
	fields, err := Anthropic{}.ExtractRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"$.system[0].text":                         "sys",
		"$.system[1].text":                         "sys2",
		"$.messages[0].content[0].text":            "hi",
		"$.messages[1].content[0].input.note":      "call 13800138000",
		"$.messages[2].content[0].content[0].text": "ok",
	} {
		if got, ok := lookupField(fields, path); !ok || got != want {
			t.Errorf("%s: got %q ok=%v want %q", path, got, ok, want)
		}
	}
	for _, path := range []string{"$.messages[1].content[0].input.id", "$.messages[1].content[0].input.name"} {
		if _, ok := lookupField(fields, path); ok {
			t.Errorf("structural field must not be extracted: %s", path)
		}
	}
}

func TestAnthropicSkipsThinking(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"secret","signature":"sig"}]}]}`)
	fields, _ := (Anthropic{}).ExtractRequest(body)
	if len(fields) != 0 {
		t.Fatalf("thinking must not be extracted: %+v", fields)
	}
}

func TestResponsesExtract(t *testing.T) {
	body := []byte(`{"model":"gpt-5","instructions":"sys","input":[
      {"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]},
      {"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:..."}]}
    ]}`)
	fields, err := (Responses{}).ExtractRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := lookupField(fields, "$.instructions"); got != "sys" {
		t.Fatalf("instructions = %q", got)
	}
	if got, _ := lookupField(fields, "$.input[0].content[0].text"); got != "hello" {
		t.Fatalf("text = %q", got)
	}
	if len(fields) != 2 {
		t.Fatalf("unexpected fields: %+v", fields)
	}
}

func TestWalkStringsOffsets(t *testing.T) {
	body := []byte(`{"a":"x","b":["y"]}`)
	var got []string
	err := WalkStrings(body, func(path string, start, end int, v string) error {
		if string(body[start:end]) != `"`+v+`"` {
			t.Errorf("%s offset mismatch", path)
		}
		got = append(got, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "$.a,$.b[0]" {
		t.Fatalf("paths=%v", got)
	}
}

func TestWalkStringsNestedAndEscaped(t *testing.T) {
	body := []byte("{\n  \"a\": { \"b\": [\"x\\u003c\", \"y\"] }\n}")
	var got []string
	if err := WalkStrings(body, func(path string, start, end int, v string) error {
		var decoded string
		if err := json.Unmarshal(body[start:end], &decoded); err != nil {
			return err
		}
		if decoded != v {
			t.Errorf("%s span mismatch: %q vs %q", path, decoded, v)
		}
		got = append(got, path)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "$.a.b[0],$.a.b[1]" {
		t.Fatalf("paths=%v", got)
	}
}

func spanOf(t *testing.T, body []byte, wantPath string) (int, int) {
	t.Helper()
	var start, end int
	err := WalkStrings(body, func(path string, s, e int, _ string) error {
		if path == wantPath {
			start, end = s, e
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if end == 0 {
		t.Fatalf("path not found: %s", wantPath)
	}
	return start, end
}

func TestApplyEditsKeepsValidJSON(t *testing.T) {
	body := []byte(`{"a":"call 13800138000","b":2}`)
	start, end := spanOf(t, body, "$.a")
	out, err := ApplyEdits(body, []Edit{{FieldPath: "$.a", Start: start, End: end, Replacement: "[[PHONE_1]]"}})
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("invalid json: %s", out)
	}
}

func TestApplyEditsDoesNotHTMLEscape(t *testing.T) {
	body := []byte(`{"a":"x"}`)
	start, end := spanOf(t, body, "$.a")
	out, err := ApplyEdits(body, []Edit{{FieldPath: "$.a", Start: start, End: end, Replacement: "a<b&c"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `\u003c`) || strings.Contains(string(out), `\u0026`) {
		t.Fatalf("html escaped: %s", out)
	}
	var v map[string]string
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("invalid json: %s", out)
	}
	if v["a"] != "a<b&c" {
		t.Fatalf("value = %q", v["a"])
	}
}
