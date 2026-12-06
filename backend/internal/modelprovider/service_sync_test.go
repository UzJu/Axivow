package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

// blockingBody keeps the response body pending until the request context ends,
// reproducing a provider that sent headers before finishing generation.
type blockingBody struct {
	done <-chan struct{}
}

func (b blockingBody) Read([]byte) (int, error) {
	<-b.done
	return 0, context.Canceled
}

func (b blockingBody) Close() error { return nil }

func TestBodyReadCancellationIsNotInvalidOutput(t *testing.T) {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	p.provider.BaseURL = "https://example.com"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: blockingBody{done: r.Context().Done()}}, nil
	})}
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := s.Generate(ctx, "review", "sys", "input")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("body read cancellation must surface as ctx error, got %v", err)
	}
	if errors.Is(err, ErrInvalidOutput) {
		t.Fatal("cancellation must not be reported as invalid model output")
	}
}

func TestGenerateLimitedCapsMaxTokens(t *testing.T) {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	p.provider.BaseURL = "https://example.com"
	var got int
	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = body.MaxTokens
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"AXIVOW_OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`))
	}))
	if _, err := s.GenerateLimited(context.Background(), "review", "sys", "input", 32); err != nil {
		t.Fatal(err)
	}
	if got != 32 {
		t.Fatalf("per-call cap ignored: max_tokens=%d", got)
	}
	if _, err := s.GenerateLimited(context.Background(), "review", "sys", "input", 4096); err != nil {
		t.Fatal(err)
	}
	if got != 64 {
		t.Fatalf("per-call cap must not exceed the profile limit: max_tokens=%d", got)
	}
}
