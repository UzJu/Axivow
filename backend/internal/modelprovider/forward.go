package modelprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// ForwardAnthropic is a task-scoped non-streaming model channel used by the
// isolated Runner relay. The upstream/model/credentials are never caller chosen.
func (s *Service) ForwardAnthropic(ctx context.Context, profileID string, raw []byte) ([]byte, error) {
	if s == nil {
		return nil, ErrNotConfigured
	}
	p := s.profiles[profileID]
	if p == nil || p.provider.Protocol != "anthropic" {
		return nil, ErrNotConfigured
	}
	if len(raw) > 256<<10 {
		return nil, ErrInvalidOutput
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return nil, ErrInvalidOutput
	}
	// Explicit allowlist prevents overriding transport/endpoint or extra API features.
	for key := range body {
		switch key {
		case "model", "messages", "system", "max_tokens", "stream", "tools", "tool_choice", "temperature", "top_p", "top_k", "stop_sequences", "thinking", "metadata":
		default:
			delete(body, key)
		}
	}
	body["model"], _ = json.Marshal(p.profile.Model)
	body["stream"] = json.RawMessage("false")
	var requested int
	_ = json.Unmarshal(body["max_tokens"], &requested)
	if requested < 1 || requested > p.profile.MaxOutputTokens {
		requested = p.profile.MaxOutputTokens
	}
	body["max_tokens"], _ = json.Marshal(requested)
	if len(body["messages"]) == 0 {
		return nil, ErrInvalidOutput
	}
	settle, err := s.reserve(ctx, p, len(raw), requested)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, ErrInvalidOutput
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		return nil, ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, p.profile.Timeout())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(p.provider.BaseURL, "/")+"/messages", bytes.NewReader(encoded))
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.provider.Secret)
	req.Header.Set("anthropic-version", "2023-06-01")
	response, err := p.client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 || !json.Valid(data) {
		return nil, ErrInvalidOutput
	}
	var usage struct {
		Usage struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &usage) == nil {
		settle(usage.Usage.Input, usage.Usage.Output)
	}
	return data, nil
}
