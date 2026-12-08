package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Manager 未配置时接口必须明确返回 503，而不是 404 或空响应。
func TestSandboxEndpointsReturn503WithoutManager(t *testing.T) {
	s := &server{}
	cases := map[string]http.HandlerFunc{
		"sandboxes":       s.handleListSandboxes,
		"workers":         s.handleSandboxWorkers,
		"egress-policies": s.handleListSandboxEgressPolicies,
	}
	for name, handler := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
		handler(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: 期望 503，实际 %d", name, rec.Code)
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: 响应不是 JSON: %v", name, err)
		}
		if body.Code != "sandbox_manager_unavailable" {
			t.Fatalf("%s: 期望 sandbox_manager_unavailable，实际 %q", name, body.Code)
		}
	}
}
