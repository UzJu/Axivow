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
