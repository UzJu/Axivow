package sandbox

import (
	"errors"
	"net/http"
	"testing"
)

func TestEvalRevisionDefaults(t *testing.T) {
	if got := (ClientConfig{}).EffectiveEvalRevision(); got != "1" {
		t.Fatalf("empty eval revision = %q, want 1", got)
	}
	if got := (ClientConfig{EvalRevision: "7"}).EffectiveEvalRevision(); got != "7" {
		t.Fatalf("configured eval revision = %q, want 7", got)
	}
}

func TestRunnerEndpointNormalizesEvaluatePath(t *testing.T) {
	cases := map[string]string{
		"https://runner:9443":                "https://runner:9443/evaluate",
		"https://runner:9443/":               "https://runner:9443/evaluate",
		"https://runner:9443/evaluate":       "https://runner:9443/evaluate",
		"https://runner:9443/proxy/evaluate": "https://runner:9443/proxy/evaluate",
	}
	for raw, want := range cases {
		got, err := runnerEndpoint(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s: got %s, want %s", raw, got, want)
		}
	}
	if _, err := runnerEndpoint("http://runner:9443"); err == nil {
		t.Fatal("insecure scheme accepted")
	}
	if _, err := runnerEndpoint("https://runner:9443?x=1"); err == nil {
		t.Fatal("query accepted")
	}
}

func TestResultStatusErrorMapsRunnerResponses(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusOK, nil},
		{http.StatusTooManyRequests, ErrBusy},
		{http.StatusServiceUnavailable, ErrUnavailable},
		{http.StatusBadRequest, ErrInvalidResult},
		{http.StatusInternalServerError, ErrInvalidResult},
	}
	for _, tc := range cases {
		got := resultStatusError(tc.status)
		if tc.want == nil {
			if got != nil {
				t.Fatalf("status %d mapped to %v, want nil", tc.status, got)
			}
			continue
		}
		if !errors.Is(got, tc.want) {
			t.Fatalf("status %d mapped to %v, want %v", tc.status, got, tc.want)
		}
	}
}
