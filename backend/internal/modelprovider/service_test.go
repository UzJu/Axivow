package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{Revision: "r1", Providers: []Provider{{ID: "test", Protocol: "openai_compatible", BaseURL: "https://example.com/v1", SecretFile: "secret", Secret: "secret-value"}}, Profiles: []Profile{{ID: "review", Provider: "test", Model: "test-model", TimeoutSeconds: 2, MaxOutputTokens: 64, MaxConcurrency: 1}}}
}
func TestConfigurationRejectsInvalidReferencesAndEndpoints(t *testing.T) {
	for _, url := range []string{"http://example.com/v1", "https://user:password@example.com", "https://example.com/?key=secret"} {
		c := testConfig()
		c.Providers[0].BaseURL = url
		if c.Validate() == nil {
			t.Fatalf("accepted %s", url)
		}
	}
	c := testConfig()
	c.DefaultProfile = "missing"
	if c.Validate() == nil {
		t.Fatal("accepted missing profile")
	}
	c = testConfig()
	c.Providers[0].AllowedPrivateCIDRs = []string{"0.0.0.0/0"}
	if c.Validate() == nil {
		t.Fatal("accepted unrestricted private network")
	}
}
func TestPrivateAddressPolicy(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "fe80::1", "0.0.0.0"} {
		if allowedIP(net.ParseIP(ip), nil) {
			t.Fatalf("allowed %s", ip)
		}
	}
	if !allowedIP(net.ParseIP("10.0.0.1"), []string{"10.0.0.1/32"}) {
		t.Fatal("explicit model exception ignored")
	}
}
func TestProviderProtocolAndSanitization(t *testing.T) {
	for _, protocol := range []string{"openai_compatible", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			c := testConfig()
			c.Providers[0].Protocol = protocol
			s, err := New(c)
			if err != nil {
				t.Fatal(err)
			}
			upstream := mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if protocol == "anthropic" {
					if r.URL.Path != "/messages" || r.Header.Get("x-api-key") != "secret-value" {
						t.Error("invalid anthropic request")
					}
					w.Write([]byte(`{"content":[{"type":"text","text":"AXIVOW_OK"}],"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":2}}`))
				} else {
					if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer secret-value" {
						t.Error("invalid compatible request")
					}
					w.Write([]byte(`{"choices":[{"message":{"content":"AXIVOW_OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`))
				}
			}))

			// Replace only transport in this protocol test. Address policy is tested separately.
			p := s.profiles["review"]
			p.provider.BaseURL = "https://example.com"
			p.client = upstream
			result, err := s.Test(context.Background(), "review")
			if err != nil || result.InputTokens != 4 {
				t.Fatalf("test failed: %+v %v", result, err)
			}
			raw, _ := json.Marshal(s.View())
			if strings.Contains(string(raw), "secret-value") {
				t.Fatal("configuration leaked secret")
			}
			raw, _ = json.Marshal(result)
			if strings.Contains(string(raw), "AXIVOW_OK") {
				t.Fatal("result leaked model text")
			}
		})
	}
}
func TestProviderInvalidOutputBusyAndCancellation(t *testing.T) {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	upstream := mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"AXIVOW_OK"},"finish_reason":"length"}]}`))
	}))

	p.provider.BaseURL = "https://example.com"
	p.client = upstream
	if _, err := s.Test(context.Background(), "review"); err != ErrOutputTruncated {
		t.Fatalf("accepted truncation: %v", err)
	}
	p.slots <- struct{}{}
	if _, err := s.Test(context.Background(), "review"); err != ErrBusy {
		t.Fatal("missing concurrency bound")
	}
	<-p.slots
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := s.Test(ctx, "review"); err == nil {
		t.Fatal("ignored cancellation")
	}
}
func TestProductionTransportRejectsPrivateAndRedirect(t *testing.T) {
	c := testConfig()
	c.Providers[0].BaseURL = "https://127.0.0.1/v1"
	s, _ := New(c)
	if _, err := s.Test(context.Background(), "review"); err != ErrUnavailable {
		t.Fatalf("private target should fail: %v", err)
	}
	client := safeClient(c.Providers[0])
	if client.CheckRedirect(&http.Request{}, nil) == nil {
		t.Fatal("redirect accepted")
	}
}

func TestProviderUpstreamStatusPreserved(t *testing.T) {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	_, err := s.Test(context.Background(), "review")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("status error should wrap ErrUnavailable: %v", err)
	}
	var statusErr interface{ HTTPStatus() int }
	if !errors.As(err, &statusErr) || statusErr.HTTPStatus() != http.StatusTooManyRequests {
		t.Fatalf("upstream status lost: %v", err)
	}
	if strings.Contains(err.Error(), "body") {
		t.Fatalf("error leaked response body: %q", err.Error())
	}
}

func TestProviderAccessRestrictionDetected(t *testing.T) {
	s, _ := New(testConfig())
	p := s.profiles["review"]
	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"AccessDenied","message":"IP access denied by API-Key restriction."}}`))
	}))
	_, err := s.Test(context.Background(), "review")
	if UpstreamHTTPStatus(err) != http.StatusForbidden || !UpstreamRestriction(err) {
		t.Fatalf("access restriction not detected: %v", err)
	}
	if strings.Contains(err.Error(), "AccessDenied") {
		t.Fatal("error text leaked upstream body")
	}

	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"model not found"}}`))
	}))
	_, err = s.Generate(context.Background(), "review", "system", "input")
	if UpstreamHTTPStatus(err) != http.StatusForbidden || UpstreamRestriction(err) {
		t.Fatalf("generic 403 must not look like a restriction: %v", err)
	}
	if UpstreamRestriction(ErrUnavailable) {
		t.Fatal("plain unavailable is not a restriction")
	}
}

func TestUpstreamNonAPIResponseDetected(t *testing.T) {
	html := newUpstreamStatusError(http.StatusTooManyRequests,
		strings.NewReader("<!DOCTYPE html><html><title>Error - Request Blocked</title></html>"),
		"text/html; charset=utf-8")
	if !UpstreamNonAPIResponse(html) {
		t.Fatal("HTML upstream response must be reported as non-API")
	}
	json := newUpstreamStatusError(http.StatusTooManyRequests,
		strings.NewReader(`{"error":{"message":"rate limit exceeded"}}`),
		"application/json")
	if UpstreamNonAPIResponse(json) {
		t.Fatal("JSON rate-limit response must not be reported as non-API")
	}
	if UpstreamNonAPIResponse(ErrUnavailable) {
		t.Fatal("plain unavailable is not a non-API response")
	}
}

// In-memory upstream keeps protocol tests independent of socket permissions.
func mockClient(handler http.Handler) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return &http.Response{StatusCode: w.Code, Header: w.Header(), Body: io.NopCloser(strings.NewReader(w.Body.String()))}, nil
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderUsesConfiguredMaxTokensField(t *testing.T) {
	var got map[string]any
	c := testConfig()
	s, _ := New(c)
	p := s.profiles["review"]
	p.provider.BaseURL = "https://example.com"
	p.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"choices":[{"message":{"content":"AXIVOW_OK"},"finish_reason":"stop"}]}`))
	}))
	if _, err := s.Test(context.Background(), "review"); err != nil {
		t.Fatal(err)
	}
	if got["max_tokens"] != float64(64) {
		t.Fatalf("max_tokens = %v", got["max_tokens"])
	}
	if _, ok := got["max_completion_tokens"]; ok {
		t.Fatal("unexpected max_completion_tokens")
	}

	var configured map[string]any
	c2 := testConfig()
	c2.Providers[0].MaxTokensField = "max_completion_tokens"
	s2, _ := New(c2)
	p2 := s2.profiles["review"]
	p2.provider.BaseURL = "https://example.com"
	p2.client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&configured)
		w.Write([]byte(`{"choices":[{"message":{"content":"AXIVOW_OK"},"finish_reason":"stop"}]}`))
	}))
	if _, err := s2.Test(context.Background(), "review"); err != nil {
		t.Fatal(err)
	}
	if configured["max_completion_tokens"] != float64(64) {
		t.Fatalf("max_completion_tokens = %v", configured["max_completion_tokens"])
	}
}
