package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

func TestDispositionRequiresValidStateAndReason(t *testing.T) {
	s := &server{}
	for _, body := range []string{`{"state":"unknown"}`, `{"state":"false_positive"}`, `{"state":"accepted_risk","comment":"  "}`, `{"state":"remediation_requested","comment":"please repair"}`} {
		w := httptest.NewRecorder()
		s.handleTriageFinding(w, httptest.NewRequest("PATCH", "/api/v1/findings/example", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid disposition reached storage: %d", w.Code)
		}
	}
}

// recordingTaskFilterStore records the filters that reach the task store.
type recordingTaskFilterStore struct {
	assessment.Store
	filters []assessment.TaskFilter
}

func (r *recordingTaskFilterStore) ListSkillTasks(_ context.Context, _ string, filter assessment.TaskFilter) (assessment.TaskPage, error) {
	r.filters = append(r.filters, filter)
	return assessment.TaskPage{Items: []assessment.Task{}}, nil
}

func (r *recordingTaskFilterStore) GetSkillTask(_ context.Context, _, _ string) (assessment.Task, error) {
	return assessment.Task{}, assessment.ErrNotFound
}

func (r *recordingTaskFilterStore) ListTaskDispositions(_ context.Context, _, _ string, _, _ int) (assessment.DispositionPage, error) {
	return assessment.DispositionPage{}, assessment.ErrNotFound
}

func TestSkillTasksStateFilterIncludesSandboxPending(t *testing.T) {
	store := &recordingTaskFilterStore{}
	s := &server{assessments: store}
	for _, state := range []string{"sandbox_pending", "running"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessments?state="+state, nil)
		req = req.WithContext(withPrincipal(req.Context(), principal{
			User: identity.User{ID: "u1", OrganizationID: "org-1"},
		}))
		rec := httptest.NewRecorder()
		s.handleSkillTasks(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("state=%s status=%d body=%s", state, rec.Code, rec.Body.String())
		}
	}
	if len(store.filters) != 2 {
		t.Fatalf("任务存储收到 %d 个筛选条件，期望 2", len(store.filters))
	}
	if store.filters[0].State != "sandbox_pending" || store.filters[1].State != "running" {
		t.Fatalf("筛选状态透传错误：%+v", store.filters)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessments?state=sandbox_unknown", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleSkillTasks(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法状态应 400，实际 %d", rec.Code)
	}
	if len(store.filters) != 2 {
		t.Fatalf("非法状态不应到达存储：%+v", store.filters)
	}
}

func TestSkillTasksRiskFilter(t *testing.T) {
	store := &recordingTaskFilterStore{}
	s := &server{assessments: store}
	for _, risk := range []string{"has_risk", "critical", "high", "medium", "low"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessments?risk="+risk, nil)
		req = req.WithContext(withPrincipal(req.Context(), principal{
			User: identity.User{ID: "u1", OrganizationID: "org-1"},
		}))
		rec := httptest.NewRecorder()
		s.handleSkillTasks(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("risk=%s status=%d body=%s", risk, rec.Code, rec.Body.String())
		}
	}
	if len(store.filters) != 5 {
		t.Fatalf("任务存储收到 %d 个筛选条件，期望 5", len(store.filters))
	}
	for i, risk := range []string{"has_risk", "critical", "high", "medium", "low"} {
		if store.filters[i].Risk != risk {
			t.Fatalf("筛选风险透传错误：%+v", store.filters)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessments?risk=severe", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleSkillTasks(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法风险筛选应 400，实际 %d", rec.Code)
	}
	if len(store.filters) != 5 {
		t.Fatalf("非法风险筛选不应到达存储：%+v", store.filters)
	}
}
