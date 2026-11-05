package protocol

import (
	"encoding/json"
	"fmt"
)

type Responses struct{}

func (Responses) Name() string { return "openai-responses" }

func (Responses) Match(host, path string) bool { return hasPath(path, "/v1/responses") }

func (Responses) ExtractRequest(body []byte) ([]TextField, error) {
	var req struct {
		Instructions string          `json:"instructions"`
		Input        json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("解析 Responses 请求: %w", err)
	}
	var out []TextField
	if req.Instructions != "" {
		out = append(out, TextField{Path: "$.instructions", Value: req.Instructions})
	}
	var s string
	if json.Unmarshal(req.Input, &s) == nil {
		if s != "" {
			out = append(out, TextField{Path: "$.input", Value: s})
		}
		return out, nil
	}
	var items []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(req.Input, &items) != nil {
		return out, nil
	}
	for i, item := range items {
		if item.Type != "message" {
			continue
		}
		for j, c := range item.Content {
			if (c.Type == "input_text" || c.Type == "output_text") && c.Text != "" {
				out = append(out, TextField{Path: fmt.Sprintf("$.input[%d].content[%d].text", i, j), Value: c.Text})
			}
		}
	}
	return out, nil
}
