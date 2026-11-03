package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

// Compile-time check that the concrete store satisfies the optional port and
// that both sides agree on the shared row shape.
var _ agentSessionRiskStore = (*postgres.Store)(nil)

// fakeSessionRiskRuntime embeds the runtime.Store port so it can be assigned to
// Options.Runtime while only implementing the session risk read path.
type fakeSessionRiskRuntime struct {
	runtime.Store
	rows       []agentSessionRiskRow
	err        error
	orgID      string
	endpointID string
	since      time.Time
	limit      int
}

func (f *fakeSessionRiskRuntime) ListEndpointSessionRisks(_ context.Context, orgID, endpointID string, since time.Time, limit int) ([]agentSessionRiskRow, error) {
	f.orgID, f.endpointID, f.since, f.limit = orgID, endpointID, since, limit
	return f.rows, f.err
}

func newAgentSessionRiskRouter(t *testing.T, tokenErr error, inst inventory.AgentInstallation, rt runtime.Store) http.Handler {
	t.Helper()
	return NewRouter(Options{
		Inventory: &agentTokenStore{inst: inst, err: tokenErr},
		Runtime:   rt,
	})
}

func TestAgentSessionRisksRequiresToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header string
	}{
		{name: "missing authorization header"},
		{name: "wrong scheme", header: "Basic abc"},
		{name: "empty bearer", header: "Bearer   "},
		{name: "invalid token", header: "Bearer not-a-real-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/session-risks", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			router := newAgentSessionRiskRouter(t, inventory.ErrNotFound, inventory.AgentInstallation{}, &fakeSessionRiskRuntime{})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("无效 Agent 令牌应返回 401，实际为 %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAgentSessionRisksReturnsEndpointSessions(t *testing.T) {
	inst := inventory.AgentInstallation{
		InstallationID: "inst-1",
		OrganizationID: "00000000-0000-4000-8000-000000000001",
		EndpointID:     "00000000-0000-4000-8000-00000000000a",
	}
	updated := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	fake := &fakeSessionRiskRuntime{rows: []agentSessionRiskRow{
		{NativeSessionID: "native-a", RiskScore: 82, Verdict: "malicious",
			ControlPoint: "pre_tool_call", RuleID: "rt-exfil", UpdatedAt: updated},
		{NativeSessionID: "native-b", RiskScore: 45, Verdict: "suspicious",
			ControlPoint: "user_prompt_submit", RuleID: "rt-prompt", UpdatedAt: updated.Add(-time.Hour)},
	}}
	router := newAgentSessionRiskRouter(t, nil, inst, fake)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/session-risks", nil)
	req.Header.Set("Authorization", "Bearer agent-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Sessions []struct {
			NativeSessionID string    `json:"native_session_id"`
			RiskScore       int       `json:"risk_score"`
			Verdict         string    `json:"verdict"`
			ControlPoint    string    `json:"control_point"`
			RuleID          string    `json:"rule_id"`
			UpdatedAt       time.Time `json:"updated_at"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Sessions) != 2 {
		t.Fatalf("sessions = %d，期望 2: %s", len(body.Sessions), rec.Body.String())
	}
	first := body.Sessions[0]
	if first.NativeSessionID != "native-a" || first.RiskScore != 82 || first.Verdict != "malicious" ||
		first.ControlPoint != "pre_tool_call" || first.RuleID != "rt-exfil" || !first.UpdatedAt.Equal(updated) {
		t.Fatalf("首个会话 = %+v", first)
	}

	// The scope comes only from the authenticated installation.
	if fake.orgID != inst.OrganizationID || fake.endpointID != inst.EndpointID {
		t.Fatalf("查询作用域 = org %q endpoint %q，期望来自 installation", fake.orgID, fake.endpointID)
	}
	if fake.limit != agentSessionRiskLimit {
		t.Fatalf("limit = %d，期望 %d", fake.limit, agentSessionRiskLimit)
	}
	if want := time.Now().UTC().Add(-agentSessionRiskWindow); fake.since.Sub(want).Abs() > time.Minute {
		t.Fatalf("since = %v，期望约 %v", fake.since, want)
	}
}

func TestAgentSessionRisksEmptyIsArray(t *testing.T) {
	inst := inventory.AgentInstallation{
		OrganizationID: "00000000-0000-4000-8000-000000000001",
		EndpointID:     "00000000-0000-4000-8000-00000000000a",
	}
	router := newAgentSessionRiskRouter(t, nil, inst, &fakeSessionRiskRuntime{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/session-risks", nil)
	req.Header.Set("Authorization", "Bearer agent-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"sessions":[]`) {
		t.Fatalf("空结果必须编码为 []，实际 %s", rec.Body.String())
	}
}

func TestAgentSessionRisksStoreError(t *testing.T) {
	inst := inventory.AgentInstallation{
		OrganizationID: "00000000-0000-4000-8000-000000000001",
		EndpointID:     "00000000-0000-4000-8000-00000000000a",
	}
	router := newAgentSessionRiskRouter(t, nil, inst, &fakeSessionRiskRuntime{err: errors.New("boom")})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/session-risks", nil)
	req.Header.Set("Authorization", "Bearer agent-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("存储错误应返回 500，实际 %d", rec.Code)
	}
}
