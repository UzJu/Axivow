package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// agentTokenStore overrides only the token lookup; the embedded nil interface
// is never called by these tests.
type agentTokenStore struct {
	inventory.Store
	inst inventory.AgentInstallation
	err  error
}

func (s *agentTokenStore) GetAgentInstallationByToken(_ context.Context, _ string) (inventory.AgentInstallation, error) {
	if s.err != nil {
		return inventory.AgentInstallation{}, s.err
	}
	return s.inst, nil
}

// Neither a forged proxy header nor a missing/invalid Bearer token can supply
// the device identity. These checks deliberately run without any database.
func TestSkillUploadRequiresBearerToken(t *testing.T) {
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
			req := httptest.NewRequest(http.MethodPut, "/api/v1/agent/skill-contents/"+strings.Repeat("a", 64), strings.NewReader("untrusted"))
			req.Header.Set("Idempotency-Key", "test")
			req.Header.Set("X-Forwarded-Client-Cert", "forged")
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			store := &agentTokenStore{err: inventory.ErrNotFound}
			rec := httptest.NewRecorder()
			NewRouter(Options{Inventory: store}).ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("无效 Agent 令牌应返回 401，实际为 %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
