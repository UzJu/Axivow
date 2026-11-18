package protocol

import (
	"encoding/json"
	"fmt"
)

type Anthropic struct{}

func (Anthropic) Name() string { return "anthropic" }

func (Anthropic) Match(host, path string) bool {
	return hasPath(path, "/v1/messages") || hasPath(path, "/messages")
}

func (Anthropic) ExtractRequest(body []byte) ([]TextField, error) {
	var req struct {
		System   json.RawMessage `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("解析 Anthropic 请求: %w", err)
	}
	var out []TextField
	incomplete := false
	if len(req.System) > 0 {
		fields, ok := extractAnthropicContent("$.system", req.System)
		if !ok {
			incomplete = true
		}
		out = append(out, fields...)
	}
	for i, m := range req.Messages {
		prefix := fmt.Sprintf("$.messages[%d].content", i)
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			if s != "" {
				out = append(out, TextField{Path: prefix, Value: s})
			}
			continue
		}
		var blocks []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Content json.RawMessage `json:"content"`
			Input   json.RawMessage `json:"input"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			// content 既不是字符串也不是 block 数组：无法检查。
			incomplete = true
			continue
		}
		for j, b := range blocks {
			base := fmt.Sprintf("%s[%d]", prefix, j)
			switch b.Type {
			case "text":
				if b.Text != "" {
					out = append(out, TextField{Path: base + ".text", Value: b.Text})
				}
			case "tool_use":
				fields, ok := extractJSONStrings(base+".input", b.Input)
				if !ok {
					incomplete = true
				}
				out = append(out, fields...)
			case "tool_result":
				fields, ok := extractAnthropicContent(base+".content", b.Content)
				if !ok {
					incomplete = true
				}
				out = append(out, fields...)
			case "thinking", "redacted_thinking", "image", "document":
				// never inspect or rewrite signatures/images
			default:
				// 未知 block 类型可能携带正文。
				incomplete = true
			}
		}
	}
	if incomplete {
		return out, ErrIncompleteInspection
	}
	return out, nil
}

func extractAnthropicContent(path string, raw json.RawMessage) ([]TextField, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil, true
		}
		return []TextField{{Path: path, Value: s}}, true
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil, false
	}
	var out []TextField
	complete := true
	for i, p := range parts {
		switch p.Type {
		case "text":
			if p.Text != "" {
				out = append(out, TextField{Path: fmt.Sprintf("%s[%d].text", path, i), Value: p.Text})
			}
		case "image", "document", "thinking", "redacted_thinking":
			// 图片、文档与推理密文不含可读正文。
		default:
			// 未知 part 类型可能携带正文。
			complete = false
		}
	}
	return out, complete
}

// maxJSONFields 是工具业务对象的检查预算。超过上限视为“无法完成检查”，
// 由调用方按不完整处理，不能静默截断。遍历使用显式栈，不设深度上限：
// 合法业务对象可以任意嵌套，真正的资源边界是字段数。
const maxJSONFields = 4096

// extractJSONStrings 提取 JSON 对象内的全部字符串。tool_use.input 是调用方
// 自定义 schema 的业务对象：进入 input 后不跳过任何键（id/name/type 在其
// 中也是业务值）。第二个返回值表示是否完整检查。
func extractJSONStrings(path string, raw json.RawMessage) ([]TextField, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return nil, false
	}
	type entry struct {
		path  string
		value any
	}
	stack := []entry{{path: path, value: root}}
	var out []TextField
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v := current.value.(type) {
		case string:
			if v != "" {
				out = append(out, TextField{Path: current.path, Value: v})
			}
		case map[string]any:
			for k, child := range v {
				stack = append(stack, entry{path: current.path + "." + k, value: child})
			}
		case []any:
			for i, child := range v {
				stack = append(stack, entry{path: fmt.Sprintf("%s[%d]", current.path, i), value: child})
			}
		}
		if len(out) >= maxJSONFields {
			return out, false
		}
	}
	return out, true
}
