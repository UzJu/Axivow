package quota

import (
	"encoding/json"
	"strings"
)

// Usage is the token accounting for one model response.
type Usage struct {
	Input  int
	Output int
	Total  int
	// Source is "actual" when the provider reported usage, "estimated" when it
	// had to be derived from text length.
	Source string
}

// ExtractUsage reads token usage from one SSE payload. protocol is "openai"
// (chat completions final chunk with stream_options.include_usage) or
// "anthropic" (message_start / message_delta events).
func ExtractUsage(protocol string, data []byte) (Usage, bool) {
	switch strings.ToLower(protocol) {
	case "anthropic", "messages":
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Usage struct {
					InputTokens int `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(data, &ev) != nil {
			return Usage{}, false
		}
		switch ev.Type {
		case "message_start":
			if ev.Message.Usage.InputTokens > 0 {
				return Usage{Input: ev.Message.Usage.InputTokens, Total: ev.Message.Usage.InputTokens, Source: "actual"}, true
			}
		case "message_delta":
			if ev.Usage.OutputTokens > 0 {
				return Usage{Output: ev.Usage.OutputTokens, Total: ev.Usage.OutputTokens, Source: "actual"}, true
			}
		}
		return Usage{}, false
	default:
		var ev struct {
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(data, &ev) != nil || ev.Usage == nil {
			return Usage{}, false
		}
		if ev.Usage.PromptTokens == 0 && ev.Usage.CompletionTokens == 0 {
			return Usage{}, false
		}
		total := ev.Usage.TotalTokens
		if total == 0 {
			total = ev.Usage.PromptTokens + ev.Usage.CompletionTokens
		}
		return Usage{Input: ev.Usage.PromptTokens, Output: ev.Usage.CompletionTokens, Total: total, Source: "actual"}, true
	}
}

// EstimateTokens approximates a request's token cost from its byte length
// (~4 ASCII characters per token). Marked "estimated" until actual usage is
// reported.
func EstimateTokens(bodyBytes int64) int {
	if bodyBytes <= 0 {
		return 1
	}
	n := int(bodyBytes / 4)
	if n < 1 {
		n = 1
	}
	return n
}
