package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

type fakeBehaviorBaselineStore struct {
	runtime.Store
	filter behavior.Filter
	items  []behavior.Baseline
}

func (f *fakeBehaviorBaselineStore) ListBehaviorBaselines(_ context.Context, _ string, filter behavior.Filter) ([]behavior.Baseline, error) {
	f.filter = filter
	return f.items, nil
}

func behaviorBaselineRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "u1", OrganizationID: "org-1", Role: identity.RoleViewer,
	}}))
}

func TestListBehaviorBaselinesReturnsSignalView(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	store := &fakeBehaviorBaselineStore{items: []behavior.Baseline{{
		EndpointID:   "11111111-1111-4111-8111-111111111111",
		AgentProduct: "claude-code",
		Role:         "",
		Fast: behavior.Window{
			Start: now.Add(-time.Hour), End: now, SampleSessions: behavior.FastMinSessions,
			Tools: map[string]int{"Bash": 1}, Hosts: map[string]int{"api.example": 1},
			PathCategories: map[string]int{"ssh": 1},
			Stats:          map[string]behavior.Stat{behavior.FeatureEventCount: {Count: 10, Median: 5}},
		},
		Slow: behavior.Window{
			Start: now.Add(-time.Hour), End: now, SampleSessions: behavior.SlowMinSessions,
			Tools: map[string]int{"Bash": 1}, Hosts: map[string]int{"api.example": 1},
			PathCategories: map[string]int{"ssh": 1},
			Stats:          map[string]behavior.Stat{behavior.FeatureEventCount: {Count: 20, Median: 5}},
		},
		Latest: &behavior.Features{
			Hosts:          []string{"evil.example"},
			ToolCounts:     map[string]int{"Bash": 1},
			SensitiveReads: 1,
			Egress:         1,
			PathCategories: map[string]int{"ssh": 1},
		},
		SampleSessions: behavior.SlowMinSessions,
		WindowStart:    now.Add(-time.Hour),
		WindowEnd:      now,
		UpdatedAt:      now,
	}}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleListBehaviorBaselines(rec, behaviorBaselineRequest(t,
		"/api/v1/runtime/behavior-baselines?endpoint_id=11111111-1111-4111-8111-111111111111&agent_product=claude-code&limit=20"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.filter.EndpointID != "11111111-1111-4111-8111-111111111111" ||
		store.filter.AgentProduct != "claude-code" || store.filter.Limit != 20 {
		t.Fatalf("过滤条件未传递: %+v", store.filter)
	}
	body := rec.Body.String()
	if strings.Contains(body, "\"samples\"") {
		t.Fatalf("响应不应返回样本明细: %s", body)
	}
	var response struct {
		Items []struct {
			Trained bool `json:"trained"`
			Signal  struct {
				Level string `json:"level"`
			} `json:"signal"`
			Fast behavior.WindowView `json:"fast"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(response.Items) != 1 || !response.Items[0].Trained {
		t.Fatalf("基线视图错误: %+v", response.Items)
	}
	if response.Items[0].Signal.Level != behavior.LevelElevated {
		t.Fatalf("signal=%s want elevated", response.Items[0].Signal.Level)
	}
	if response.Items[0].Fast.SampleSessions != behavior.FastMinSessions {
		t.Fatalf("fast 视图样本数错误: %+v", response.Items[0].Fast)
	}
}

func TestListBehaviorBaselinesRejectsInvalidParams(t *testing.T) {
	srv := &server{runtime: &fakeBehaviorBaselineStore{}}
	cases := []string{
		"/api/v1/runtime/behavior-baselines?endpoint_id=not-a-uuid",
		"/api/v1/runtime/behavior-baselines?limit=0",
		"/api/v1/runtime/behavior-baselines?limit=201",
		"/api/v1/runtime/behavior-baselines?limit=abc",
	}
	for _, target := range cases {
		rec := httptest.NewRecorder()
		srv.handleListBehaviorBaselines(rec, behaviorBaselineRequest(t, target))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d want 400: %s", target, rec.Code, rec.Body.String())
		}
	}
}

func TestListBehaviorBaselinesUnavailableWithoutRuntimeStore(t *testing.T) {
	srv := &server{}
	rec := httptest.NewRecorder()
	srv.handleListBehaviorBaselines(rec, behaviorBaselineRequest(t, "/api/v1/runtime/behavior-baselines"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d want 503", rec.Code)
	}
}
