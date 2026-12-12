package modelprovider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// overflowService builds a service whose single upstream always answers with
// the given status and body, so classification tests never touch the network.
func overflowService(status int, body string) *Service {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	p.provider.BaseURL = "https://example.com"
	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	return s
}

func TestUpstreamContextOverflowClassification(t *testing.T) {
	body := `{"error":{"message":"This model's maximum context length is 8192 tokens","code":"context_length_exceeded"}}`
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s := overflowService(status, body)
			_, err := s.Generate(context.Background(), "review", "system", "input")
			if !errors.Is(err, ErrContextOverflow) {
				t.Fatalf("status %d not classified as context overflow: %v", status, err)
			}
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("status %d lost ErrUnavailable: %v", status, err)
			}
			if got := UpstreamHTTPStatus(err); got != status {
				t.Fatalf("HTTP status=%d, want %d", got, status)
			}
			if strings.Contains(err.Error(), "maximum context") {
				t.Fatalf("error leaked response body: %q", err.Error())
			}
		})
	}
}

func TestGenericBadRequestIsNotContextOverflow(t *testing.T) {
	s := overflowService(http.StatusBadRequest, `{"error":{"message":"invalid request: temperature out of range"}}`)
	_, err := s.Generate(context.Background(), "review", "system", "input")
	if errors.Is(err, ErrContextOverflow) {
		t.Fatalf("generic 400 misclassified as context overflow: %v", err)
	}
	if !errors.Is(err, ErrUnavailable) || UpstreamHTTPStatus(err) != http.StatusBadRequest {
		t.Fatalf("generic 400 lost upstream status semantics: %v", err)
	}
}

func TestNonRequestStatusWithMarkerIsNotContextOverflow(t *testing.T) {
	s := overflowService(http.StatusInternalServerError, `{"error":{"message":"context length exceeded"}}`)
	_, err := s.Generate(context.Background(), "review", "system", "input")
	if errors.Is(err, ErrContextOverflow) {
		t.Fatalf("500 misclassified as context overflow: %v", err)
	}
	if UpstreamHTTPStatus(err) != http.StatusInternalServerError {
		t.Fatalf("500 lost upstream status: %v", err)
	}
}

func TestLocalInputPrecheckIsContextOverflow(t *testing.T) {
	s, _ := New(testConfig())
	// A 1k-token profile input cap yields a 4 KiB transport bound, so a 5 KB
	// prompt trips the local precheck without any upstream call.
	s.profiles["review"].profile.MaxInputTokens = 1024
	_, err := s.Generate(context.Background(), "review", "", strings.Repeat("a", 5000))
	if !errors.Is(err, ErrContextOverflow) {
		t.Fatalf("local precheck not classified as context overflow: %v", err)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatalf("local precheck must not look like an unavailable upstream: %v", err)
	}
	if !strings.Contains(err.Error(), "model_input_too_large") {
		t.Fatalf("local precheck lost its historical error code: %q", err.Error())
	}
}
