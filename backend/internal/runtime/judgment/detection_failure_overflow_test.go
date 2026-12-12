package judgment

import (
	"errors"
	"fmt"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func TestSyncSemanticFailureContextOverflow(t *testing.T) {
	runner := Runner{Config: Config{SyncEnabled: true}}
	alert := runtime.Alert{OrganizationID: "org-1", ControlPoint: "pre_tool_use"}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"sentinel", modelprovider.ErrContextOverflow, "context_overflow"},
		{"wrapped", fmt.Errorf("generate: %w", modelprovider.ErrContextOverflow), "context_overflow"},
		{"generic", errors.New("upstream failure"), "sync_semantic_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			judgment := runner.syncSemanticFailure(alert, "evt-1", "pv-1", false, detection.RolloutDecision{}, tc.err)
			if judgment.ErrorCode != tc.want {
				t.Fatalf("error code=%q, want %q", judgment.ErrorCode, tc.want)
			}
			if judgment.Status != StatusFailed {
				t.Fatalf("status=%q, want failed", judgment.Status)
			}
		})
	}
}
