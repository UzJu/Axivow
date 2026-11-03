package protocol

import (
	"encoding/json"
	"fmt"
)

type OpenAI struct{}

func (OpenAI) Name() string { return "openai" }

func (OpenAI) Match(host, path string) bool {
	return hasPath(path, "/chat/completions", "/completions")
}

func (OpenAI) ExtractRequest(body []byte) ([]TextField, error) {
	var req struct {
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Function struct {
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("解析 OpenAI 请求: %w", err)
	}
	var out []TextField
	for i, m := range req.Messages {
		prefix := fmt.Sprintf("$.messages[%d]", i)
		var s string
		if json.Unmarshal(m.Content, &s) == nil && s != "" {
			out = append(out, TextField{Path: prefix + ".content", Value: s})
		} else {
			var parts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(m.Content, &parts) == nil {
				for j, p := range parts {
					if p.Type == "text" && p.Text != "" {
						out = append(out, TextField{Path: fmt.Sprintf("%s.content[%d].text", prefix, j), Value: p.Text})
					}
				}
			}
		}
		for k, tc := range m.ToolCalls {
			if tc.Function.Arguments != "" {
				out = append(out, TextField{
					Path:  fmt.Sprintf("%s.tool_calls[%d].function.arguments", prefix, k),
					Value: tc.Function.Arguments,
				})
			}
		}
	}
	return out, nil
}
