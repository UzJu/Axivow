package httptransport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// enrollmentStore covers the inventory calls used by enrollment handlers; the
// embedded nil interface is never called by these tests.
type enrollmentStore struct {
	inventory.Store
	groupErr   error
	created    bool
	createdOS  string
	groupID    string
	enrollErr  error
	enrollCall int
}

func (s *enrollmentStore) GetEndpointGroup(_ context.Context, orgID, groupID string) (inventory.EndpointGroup, error) {
	if s.groupErr != nil {
		return inventory.EndpointGroup{}, s.groupErr
	}
	s.groupID = groupID
	return inventory.EndpointGroup{ID: groupID, OrganizationID: orgID}, nil
}

func (s *enrollmentStore) CreateEnrollmentToken(_ context.Context, _, _, osName string, _ *string, _ time.Time, _ string) (string, error) {
	s.created = true
	s.createdOS = osName
	return "token-1", nil
}

func (s *enrollmentStore) EnrollAgent(_ context.Context, orgID, _ string, in inventory.AgentEnrollment) (inventory.Endpoint, error) {
	s.enrollCall++
	if s.enrollErr != nil {
		return inventory.Endpoint{}, s.enrollErr
	}
	return inventory.Endpoint{ID: "ep-1", OrganizationID: orgID, OS: in.OS, Architecture: in.Architecture}, nil
}

type enrollmentIdentity struct {
	identity.Store
	records []audit.Record
}

func (e *enrollmentIdentity) GetOrganization(context.Context) (identity.Organization, error) {
	return identity.Organization{ID: "org-1", Name: "default"}, nil
}

func (e *enrollmentIdentity) AppendAudit(_ context.Context, _ string, rec audit.Record) error {
	e.records = append(e.records, rec)
	return nil
}

func createTokenRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/enrollment-tokens", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
}

func TestCreateEnrollmentTokenRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		store    *enrollmentStore
		wantCode string
	}{
		{"ttl above 24h", `{"expires_in_seconds":86401}`, &enrollmentStore{}, "invalid_request"},
		{"negative ttl", `{"expires_in_seconds":-1}`, &enrollmentStore{}, "invalid_request"},
		{"invalid os", `{"os":"freebsd"}`, &enrollmentStore{}, "invalid_request"},
		{"foreign device group", `{"device_group_id":"g-other"}`, &enrollmentStore{groupErr: inventory.ErrNotFound}, "invalid_device_group"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &server{inventory: c.store, enrollmentTTL: 15 * time.Minute}
			rec := httptest.NewRecorder()
			s.handleCreateEnrollmentToken(rec, createTokenRequest(c.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), c.wantCode) {
				t.Fatalf("响应缺少 %q: %s", c.wantCode, rec.Body.String())
			}
			if c.store.created {
				t.Fatal("非法输入不得创建注册码（不应消耗注册码/生成令牌）")
			}
		})
	}
}

func TestCreateEnrollmentTokenValidGroupAndAudit(t *testing.T) {
	store := &enrollmentStore{}
	s := &server{
		inventory:     store,
		identity:      &enrollmentIdentity{},
		enrollmentTTL: 15 * time.Minute,
	}
	rec := httptest.NewRecorder()
	s.handleCreateEnrollmentToken(rec, createTokenRequest(`{"os":"linux","device_group_id":"g-1"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d，期望 201: %s", rec.Code, rec.Body.String())
	}
	if !store.created || store.groupID != "g-1" {
		t.Fatalf("合法设备组应创建注册码: created=%v group=%q", store.created, store.groupID)
	}
}

func TestEnrollRejectsInvalidOSBeforeConsumingCode(t *testing.T) {
	store := &enrollmentStore{}
	s := &server{inventory: store}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/enroll",
		strings.NewReader(`{"os":"freebsd","architecture":"amd64","agent_version":"1.0.0"}`))
	req.Header.Set("X-Enrollment-Code", "code")
	rec := httptest.NewRecorder()
	s.handleEnrollAgent(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	if store.enrollCall != 0 {
		t.Fatal("非法 OS 不得进入注册事务（注册码不应被消耗）")
	}
}

func TestEnrollWritesAgentAudit(t *testing.T) {
	store := &enrollmentStore{}
	ident := &enrollmentIdentity{}
	s := &server{inventory: store, identity: ident}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/enroll",
		strings.NewReader(`{"os":"darwin","architecture":"arm64","agent_version":"1.0.0","hostname":"host-1"}`))
	req.Header.Set("X-Enrollment-Code", "code")
	rec := httptest.NewRecorder()
	s.handleEnrollAgent(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d，期望 201: %s", rec.Code, rec.Body.String())
	}
	if len(ident.records) != 1 {
		t.Fatalf("审计记录数 = %d，期望 1", len(ident.records))
	}
	got := ident.records[0]
	if got.Action != "agent.enroll" || got.TargetID != "ep-1" || got.ActorType != "agent" {
		t.Fatalf("注册审计内容不正确: %+v", got)
	}
	if got.ActorID == "" || got.ActorID == "code" {
		t.Fatalf("审计主体应为 installation_id，而非注册码: %q", got.ActorID)
	}
}

func TestAgentAuthCheck(t *testing.T) {
	cases := []struct {
		name       string
		header     string
		store      *agentTokenStore
		wantStatus int
	}{
		{"valid token", "Bearer good-token", &agentTokenStore{inst: inventory.AgentInstallation{OrganizationID: "org-1"}}, http.StatusNoContent},
		{"revoked token", "Bearer bad-token", &agentTokenStore{err: inventory.ErrNotFound}, http.StatusUnauthorized},
		{"missing bearer", "", &agentTokenStore{err: inventory.ErrNotFound}, http.StatusUnauthorized},
		{"lookup failure", "Bearer err-token", &agentTokenStore{err: errors.New("db down")}, http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/auth-check", nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			rec := httptest.NewRecorder()
			NewRouter(Options{Inventory: c.store}).ServeHTTP(rec, req)
			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d，期望 %d: %s", rec.Code, c.wantStatus, rec.Body.String())
			}
		})
	}
}
