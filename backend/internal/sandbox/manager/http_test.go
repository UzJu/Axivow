package manager

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type stubAPI struct {
	API
	created bool
}

func (s *stubAPI) Create(context.Context, protocol.CreateSandboxRequest, string) (protocol.Sandbox, error) {
	s.created = true
	return protocol.Sandbox{ID: "sb-1", State: protocol.StateRequested}, nil
}

func (s *stubAPI) Assessment(context.Context, protocol.AssessmentTask) (sandbox.Observation, error) {
	return sandbox.Observation{}, ErrAssessmentConflict
}

func TestHandlerCreateRejectsUnknownFields(t *testing.T) {
	api := &stubAPI{}
	srv := httptest.NewServer(NewHandler(api, nil))
	defer srv.Close()
	body := `{"organization_id":"00000000-0000-4000-8000-000000000001","type":"task","image_ref":"registry.example/runner","image_digest":"sha256:` + strings.Repeat("a", 64) + `","resources":{"profile":"small","cpu_milli":1000,"memory_mb":512,"pids":128,"timeout_seconds":300},"ttl_seconds":900,"privileged":true}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/v1/sandboxes", strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "idem-1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("未知字段应返回 400，实际 %d", res.StatusCode)
	}
	if api.created {
		t.Fatal("非法请求不得创建 Sandbox")
	}
}

func TestHandlerAssessmentConflictMaps409(t *testing.T) {
	srv := httptest.NewServer(NewHandler(&stubAPI{}, nil))
	defer srv.Close()
	body := `{"organization_id":"org-1","task_id":"t1","attempt":1,"content_hash":"h","archive":"YQ=="}`
	res, err := http.Post(srv.URL+"/internal/v1/assessment-tasks", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("冲突应返回 409，实际 %d", res.StatusCode)
	}
}
