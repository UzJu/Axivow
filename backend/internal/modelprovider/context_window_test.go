package modelprovider

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEffectiveContextWindowUsesExplicitValueOnly(t *testing.T) {
	if got := EffectiveContextWindow(Profile{ContextWindow: 32000, Model: "anything"}); got != 32000 {
		t.Fatalf("explicit context window=%d, want 32000", got)
	}
	if got := EffectiveContextWindow(Profile{Model: "deepseek-v4.1-flash"}); got != 0 {
		t.Fatalf("model names must not be hardcoded, got %d", got)
	}
}

func TestContextWindowFromEntry(t *testing.T) {
	cases := []struct {
		name  string
		entry map[string]any
		want  int
	}{
		{"deepseek context_window", map[string]any{"context_window": float64(1048576)}, 1048576},
		{"vllm max_model_len", map[string]any{"max_model_len": float64(32768)}, 32768},
		{"openrouter context_length", map[string]any{"context_length": float64(200000)}, 200000},
		{"groq top_provider", map[string]any{"top_provider": map[string]any{"context_length": float64(131072)}}, 131072},
		{"nested meta", map[string]any{"meta": map[string]any{"context_window": float64(65536)}}, 65536},
		{"invalid too small", map[string]any{"context_window": float64(12)}, 0},
		{"invalid type", map[string]any{"context_window": "1048576"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contextWindowFromEntry(tc.entry); got != tc.want {
				t.Fatalf("contextWindowFromEntry=%d, want %d", got, tc.want)
			}
		})
	}
}

func TestModelInputByteLimit(t *testing.T) {
	unknown := modelInputByteLimit(Profile{Model: "unknown-model"}, 1024)
	if unknown != 128<<10 {
		t.Fatalf("unknown model limit=%d, want legacy 128KiB", unknown)
	}
	large := modelInputByteLimit(Profile{ContextWindow: 1048576, MaxOutputTokens: 16384}, 16384)
	if large < 1<<20 {
		t.Fatalf("1M-context model limit=%d, want at least 1MiB", large)
	}
}

func TestFetchContextWindowFromCatalog(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-flash","context_window":1048576}]}`))
	}))
	defer server.Close()
	pc := &profileClient{
		profile:  Profile{Model: "deepseek-flash"},
		provider: Provider{Protocol: "openai_compatible", BaseURL: server.URL, Secret: "test-secret"},
		client:   server.Client(),
	}
	if got := fetchMetaForTest(pc); got != 1048576 {
		t.Fatalf("discovered context window=%d, want 1048576", got)
	}
}

func fetchMetaForTest(pc *profileClient) int {
	window, _ := fetchModelMeta(pc, pc.client)
	return window
}

func TestInputLimitParsedSeparatelyFromWindow(t *testing.T) {
	entry := map[string]any{"context_window": float64(1048576), "max_input_tokens": float64(8192)}
	if got := contextWindowFromEntry(entry); got != 1048576 {
		t.Fatalf("window=%d, want 1048576", got)
	}
	if got := inputLimitFromEntry(entry); got != 8192 {
		t.Fatalf("input limit=%d, want 8192", got)
	}
	onlyInput := map[string]any{"max_input_tokens": float64(4096)}
	if got := contextWindowFromEntry(onlyInput); got != 0 {
		t.Fatalf("max_input_tokens must not be treated as the total window, got %d", got)
	}
	if got := inputLimitFromEntry(onlyInput); got != 4096 {
		t.Fatalf("input limit=%d, want 4096", got)
	}
}
