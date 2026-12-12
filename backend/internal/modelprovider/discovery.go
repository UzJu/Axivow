package modelprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// Provider model catalogs are optional and vendor-specific: OpenAI defines no
// context-window field, while DeepSeek, vLLM, OpenRouter and Groq expose
// different keys. Discovery is best-effort; an explicit Profile value always
// remains authoritative and unknown providers keep the conservative legacy
// input bound.
//
// A catalog can declare a total context window and a separate per-request
// input cap. They are parsed and stored independently: max_input_tokens is
// never treated as the total window.
const (
	discoveryTimeout  = 5 * time.Second
	discoveryTTL      = 10 * time.Minute
	discoveryBodySize = 4 << 20
	minContextWindow  = 1024
	maxContextWindow  = 8_388_608
)

type modelMeta struct {
	window     int
	inputLimit int
	fetched    time.Time
	inFlight   bool
}

func (s *Service) cachedModelMeta(profileID string) modelMeta {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	meta := s.metaCache[profileID]
	if time.Since(meta.fetched) > discoveryTTL {
		return modelMeta{}
	}
	return meta
}

func (s *Service) cachedContextWindow(profileID string) int {
	return s.cachedModelMeta(profileID).window
}

func (s *Service) cachedInputLimit(profileID string) int {
	return s.cachedModelMeta(profileID).inputLimit
}

// startContextDiscovery refreshes one profile's catalog entry without blocking
// judgment. Failures are cached for the same TTL to avoid a request storm.
func (s *Service) startContextDiscovery(profileID string, pc *profileClient) {
	if pc == nil || (pc.profile.ContextWindow > 0 && pc.profile.MaxInputTokens > 0) {
		return
	}
	s.metaMu.Lock()
	meta := s.metaCache[profileID]
	if meta.inFlight || (meta.fetched.After(time.Time{}) && time.Since(meta.fetched) < discoveryTTL) {
		s.metaMu.Unlock()
		return
	}
	meta.inFlight = true
	s.metaCache[profileID] = meta
	client := pc.client
	s.metaMu.Unlock()

	go func() {
		window, inputLimit := fetchModelMeta(pc, client)
		s.metaMu.Lock()
		s.metaCache[profileID] = modelMeta{window: window, inputLimit: inputLimit, fetched: time.Now()}
		s.metaMu.Unlock()
	}()
}

func fetchModelMeta(pc *profileClient, client *http.Client) (int, int) {
	ctx, cancel := context.WithTimeout(context.Background(), discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(pc.provider.BaseURL, "/")+"/models", nil)
	if err != nil {
		return 0, 0
	}
	if pc.provider.Protocol == "anthropic" {
		req.Header.Set("x-api-key", pc.provider.Secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+pc.provider.Secret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, 0
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, discoveryBodySize))
	if err != nil {
		return 0, 0
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, 0
	}
	for _, entry := range payload.Data {
		id, _ := entry["id"].(string)
		if id != pc.profile.Model {
			continue
		}
		return contextWindowFromEntry(entry), inputLimitFromEntry(entry)
	}
	return 0, 0
}

// contextWindowFromEntry reads only the vendor keys that describe the total
// input+output capacity.
func contextWindowFromEntry(entry map[string]any) int {
	candidates := []any{
		entry["context_window"],
		entry["context_length"],
		entry["max_model_len"],
		entry["max_context_length"],
	}
	if top, ok := entry["top_provider"].(map[string]any); ok {
		candidates = append(candidates, top["context_length"], top["context_window"])
	}
	if meta, ok := entry["meta"].(map[string]any); ok {
		candidates = append(candidates, meta["context_window"], meta["context_length"])
	}
	return firstTokenCount(candidates)
}

// inputLimitFromEntry reads per-request input caps separately. A catalog that
// only publishes max_input_tokens gives a usable input limit even when the
// total window stays unknown.
func inputLimitFromEntry(entry map[string]any) int {
	candidates := []any{entry["max_input_tokens"]}
	if top, ok := entry["top_provider"].(map[string]any); ok {
		candidates = append(candidates, top["max_input_tokens"])
	}
	if meta, ok := entry["meta"].(map[string]any); ok {
		candidates = append(candidates, meta["max_input_tokens"])
	}
	return firstTokenCount(candidates)
}

func firstTokenCount(candidates []any) int {
	for _, candidate := range candidates {
		value, ok := candidate.(float64)
		if !ok {
			continue
		}
		tokens := int(value)
		if tokens >= minContextWindow && tokens <= maxContextWindow {
			return tokens
		}
	}
	return 0
}
