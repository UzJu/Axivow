package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
)

func TestHeartbeatEndpoint(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	traces := persist.NewTraces(pool)
	traces.SetOrganizationID(testOrgA)
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(traces)
	h := s.Handler(nil)

	started := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	body := `{"instance_id":"gw-1","version":"1.2.0","started_at":"` + started.Format(time.RFC3339) + `"}`

	unauthorized := httptest.NewRequest(http.MethodPost, "/api/v1/gateway/heartbeat", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, unauthorized)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未携带令牌状态 = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gateway/heartbeat", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ctl")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("心跳状态 = %d, body=%s", rec.Code, rec.Body.String())
	}

	summary, err := traces.HeartbeatSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Instances != 1 || summary.LastReportedAt == nil {
		t.Fatalf("心跳汇总 = %+v", summary)
	}

	// An empty instance id is rejected rather than stored as an anonymous row.
	bad := httptest.NewRequest(http.MethodPost, "/api/v1/gateway/heartbeat", strings.NewReader(`{"instance_id":""}`))
	bad.Header.Set("Authorization", "Bearer ctl")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空实例状态 = %d, want 400", rec.Code)
	}
}
