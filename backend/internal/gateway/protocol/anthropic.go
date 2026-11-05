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
	if len(req.System) > 0 {
		out = append(out, extractAnthropicContent("$.system", req.System)...)
	}
	for i, m := range req.Messages {
		prefix := fmt.Sprintf("$.messages[%d].content", i)
		var s string
		if json.Unmarshal(m.Content, &s) == nil && s != "" {
			out = append(out, TextField{Path: prefix, Value: s})
			continue
		}
		var blocks []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Content json.RawMessage `json:"content"`
			Input   json.RawMessage `json:"input"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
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
				out = append(out, extractJSONStrings(base+".input", b.Input, 0)...)
			case "tool_result":
				out = append(out, extractAnthropicContent(base+".content", b.Content)...)
			case "thinking", "redacted_thinking", "image", "document":
				// never inspect or rewrite signatures/images
			}
		}
	}
	return out, nil
}

func extractAnthropicContent(path string, raw json.RawMessage) []TextField {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []TextField{{Path: path, Value: s}}
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []TextField
	for i, p := range parts {
		if p.Type == "text" && p.Text != "" {
			out = append(out, TextField{Path: fmt.Sprintf("%s[%d].text", path, i), Value: p.Text})
		}
	}
	return out
}

func extractJSONStrings(path string, raw json.RawMessage, depth int) []TextField {
	if len(raw) == 0 || depth > 8 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []TextField
	var walk func(p string, val any, d int)
	walk = func(p string, val any, d int) {
		if d > 8 {
			return
		}
		switch x := val.(type) {
		case string:
			if x != "" {
				out = append(out, TextField{Path: p, Value: x})
			}
		case map[string]any:
			for k, child := range x {
				if k == "id" || k == "name" || k == "type" {
					continue
				}
				walk(p+"."+k, child, d+1)
			}
		case []any:
			for i, child := range x {
				walk(fmt.Sprintf("%s[%d]", p, i), child, d+1)
			}
		}
	}
	walk(path, v, depth)
	return out
}
