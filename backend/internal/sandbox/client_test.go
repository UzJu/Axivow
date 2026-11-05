package sandbox

import (
	"errors"
	"net/http"
	"testing"
)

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
