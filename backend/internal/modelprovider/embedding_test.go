package modelprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbedOpenAICompatibleProfile(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" || r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "embed-small" || len(body.Input) != 2 {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "embed-small",
			"data": []map[string]any{
				{"index": 0, "embedding": []float64{1, 0, 0}},
				{"index": 1, "embedding": []float64{0, 1, 0}},
			},
			"usage": map[string]int{"prompt_tokens": 4},
		})
	}))
	defer server.Close()
	service := &Service{
		config: Config{},
		profiles: map[string]*profileClient{
			"embed": {
				profile:  Profile{ID: "embed", Kind: "embedding", Model: "embed-small", TimeoutSeconds: 10, MaxConcurrency: 1},
				provider: Provider{ID: "p", Protocol: "openai_compatible", BaseURL: server.URL, Secret: "secret"},
				client:   server.Client(),
				slots:    make(chan struct{}, 1),
			},
		},
	}
	result, err := service.Embed(context.Background(), "embed", []string{"alpha", "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Vectors) != 2 || len(result.Vectors[0]) != 3 || result.Vectors[0][0] != 1 || result.Vectors[1][1] != 1 {
		t.Fatalf("unexpected vectors: %+v", result.Vectors)
	}
	if result.InputTokens != 4 {
		t.Fatalf("input tokens = %d", result.InputTokens)
	}
	if _, err := service.Generate(context.Background(), "embed", "sys", "user"); err == nil {
		t.Fatal("embedding profile must not be used for text generation")
	}
}
