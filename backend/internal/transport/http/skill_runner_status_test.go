package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestSandboxWorkersListsStandaloneSkillRunner(t *testing.T) {
	s := server{skillRunnerStatus: func() protocol.WorkerStatus {
		return protocol.WorkerStatus{ID: "skill-runner", Kind: "skill_runner", State: "ready", MaxSandboxes: 2}
	}}
	res := httptest.NewRecorder()
	s.handleSandboxWorkers(res, httptest.NewRequest(http.MethodGet, "/api/v1/sandbox-workers", nil))
	var items []protocol.WorkerStatus
	if err := json.Unmarshal(res.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusOK || len(items) != 1 || items[0].ID != "skill-runner" || items[0].State != "ready" {
		t.Fatalf("standalone worker response = %d %+v", res.Code, items)
	}
}
