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
		// Prompt is the legacy /v1/completions input: a string or an array of
		// strings. Chat requests leave it empty, so both shapes may coexist.
		Prompt   json.RawMessage `json:"prompt"`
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
	out = append(out, extractOpenAIPrompt("$.prompt", req.Prompt)...)
	return out, nil
}

// extractOpenAIPrompt extracts the legacy completions prompt, which the API
// accepts either as a single string or as an array of strings. Token arrays are
// numeric and carry no text, so they are skipped rather than reinterpreted.
func extractOpenAIPrompt(path string, raw json.RawMessage) []TextField {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []TextField{{Path: path, Value: s}}
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []TextField
	for i, p := range parts {
		var v string
		if json.Unmarshal(p, &v) == nil && v != "" {
			out = append(out, TextField{Path: fmt.Sprintf("%s[%d]", path, i), Value: v})
		}
	}
	return out
}
