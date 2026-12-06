package modelprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
)

// EmbeddingResult is a bounded batch embedding response.
type EmbeddingResult struct {
	Vectors     [][]float32
	InputTokens int
	Model       string
}

// Embed calls an OpenAI-compatible /embeddings profile. Anthropic profiles and
// text profiles are rejected; callers must explicitly configure an embedding
// profile (kind: embedding) in models.yaml.
func (s *Service) Embed(ctx context.Context, profileID string, inputs []string) (EmbeddingResult, error) {
	if s == nil {
		return EmbeddingResult{}, ErrNotConfigured
	}
	if profileID == "" {
		profileID = s.config.DefaultProfile
	}
	p := s.profiles[profileID]
	if p == nil || p.profile.Kind != "embedding" {
		return EmbeddingResult{}, ErrNotConfigured
	}
	if p.provider.Protocol != "openai_compatible" {
		return EmbeddingResult{}, errors.New("embedding profile 只支持 openai_compatible")
	}
	if len(inputs) == 0 || len(inputs) > 64 {
		return EmbeddingResult{}, errors.New("embedding 批量大小必须在 1..64")
	}
	total := 0
	for _, input := range inputs {
		if strings.TrimSpace(input) == "" {
			return EmbeddingResult{}, errors.New("embedding 输入不能为空")
		}
		total += len(input)
	}
	if total > 256<<10 {
		return EmbeddingResult{}, errors.New("embedding 输入过大")
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		return EmbeddingResult{}, ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, p.profile.Timeout())
	defer cancel()
	settle, err := s.reserve(ctx, p, total, p.profile.MaxOutputTokens)
	if err != nil {
		return EmbeddingResult{}, err
	}
	body := map[string]any{"model": p.profile.Model, "input": inputs, "encoding_format": "float"}
	encoded, err := json.Marshal(body)
	if err != nil {
		return EmbeddingResult{}, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.provider.BaseURL, "/")+"/embeddings", bytes.NewReader(encoded))
	if err != nil {
		return EmbeddingResult{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.provider.Secret)
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return EmbeddingResult{}, ctx.Err()
		}
		return EmbeddingResult{}, ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return EmbeddingResult{}, newUpstreamStatusError(resp.StatusCode, resp.Body, resp.Header.Get("Content-Type"))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return EmbeddingResult{}, ErrInvalidOutput
	}
	var wire struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
		Model string `json:"model"`
		Usage struct {
			Prompt int `json:"prompt_tokens"`
			Total  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &wire) != nil || len(wire.Data) != len(inputs) {
		return EmbeddingResult{}, ErrInvalidOutput
	}
	vectors := make([][]float32, len(wire.Data))
	for i, item := range wire.Data {
		if len(item.Embedding) == 0 || len(item.Embedding) > 8192 {
			return EmbeddingResult{}, ErrInvalidOutput
		}
		if vectors[i] == nil {
			vectors[i] = make([]float32, len(item.Embedding))
		}
		for j, value := range item.Embedding {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return EmbeddingResult{}, ErrInvalidOutput
			}
			vectors[i][j] = float32(value)
		}
	}
	for i := 1; i < len(vectors); i++ {
		if len(vectors[i]) != len(vectors[0]) {
			return EmbeddingResult{}, fmt.Errorf("embedding 维度不一致")
		}
	}
	inputTokens := wire.Usage.Prompt
	if inputTokens <= 0 {
		inputTokens = wire.Usage.Total
	}
	if inputTokens <= 0 {
		inputTokens = total / 4
	}
	settle(inputTokens, 0)
	return EmbeddingResult{Vectors: vectors, InputTokens: inputTokens, Model: wire.Model}, nil
}
