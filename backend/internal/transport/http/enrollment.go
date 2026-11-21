package httptransport

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// newInstallationID returns a random RFC 4122 version 4 UUID string used as
// the agent installation identity.
func newInstallationID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type enrollmentTokenCreateRequest struct {
	OS               string  `json:"os"`
	DeviceGroupID    *string `json:"device_group_id"`
	ExpiresInSeconds int     `json:"expires_in_seconds"`
}

type enrollmentTokenResponse struct {
	Code          string  `json:"code"`
	ExpiresAt     string  `json:"expires_at"`
	OS            string  `json:"os"`
	DeviceGroupID *string `json:"device_group_id"`
}

func (s *server) handleCreateEnrollmentToken(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	var req enrollmentTokenCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.OS != "" && !validOS(req.OS) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "os 无效")
		return
	}

	ttl := s.enrollmentTTL
	if req.ExpiresInSeconds > 0 {
		ttl = time.Duration(req.ExpiresInSeconds) * time.Second
	}
	code, tokenHash, err := identity.NewSessionToken()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成注册码失败")
		return
	}
	expiresAt := time.Now().Add(ttl)
	if _, err := s.inventory.CreateEnrollmentToken(r.Context(), p.User.OrganizationID, tokenHash, req.OS, req.DeviceGroupID, expiresAt, p.User.ID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建注册码失败")
		return
	}
	writeJSON(w, http.StatusCreated, enrollmentTokenResponse{
		Code:          code,
		ExpiresAt:     expiresAt.Format(time.RFC3339),
		OS:            req.OS,
		DeviceGroupID: req.DeviceGroupID,
	})
}

type enrollRequest struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	AgentVersion string `json:"agent_version"`
	Hostname     string `json:"hostname"`
}

type enrollResponse struct {
	EndpointID     string `json:"endpoint_id"`
	InstallationID string `json:"installation_id"`
	// OrganizationID binds signed v3 commands to the enrolling organization.
	OrganizationID string `json:"organization_id"`
	// AgentToken is returned exactly once; only its SHA-256 hash is persisted.
	AgentToken    string `json:"agent_token"`
	PolicyVersion string `json:"policy_version"`
	// PolicyPublicKey lets the Agent verify signed policy snapshots.
	PolicyPublicKey string `json:"policy_public_key"`
}

// handleEnrollAgent exchanges a one-time enrollment code for a per-Agent
// random Bearer token. The code is authenticated by the X-Enrollment-Code
// header, not by a web session; no CSR or client certificate is involved.
// Token consumption, endpoint creation and installation creation happen in a
// single transaction, and the raw token is never persisted or logged.
func (s *server) handleEnrollAgent(w http.ResponseWriter, r *http.Request) {
	code := r.Header.Get("X-Enrollment-Code")
	if code == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少注册码")
		return
	}
	var req enrollRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.OS == "" || req.Architecture == "" || req.AgentVersion == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少必填字段")
		return
	}

	org, err := s.identity.GetOrganization(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "注册失败")
		return
	}

	agentToken, tokenHash, err := identity.NewSessionToken()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成 Agent 令牌失败")
		return
	}

	hostname := req.Hostname
	if hostname == "" {
		hostname = "unknown"
	}
	installationID := newInstallationID()
	endpoint, err := s.inventory.EnrollAgent(r.Context(), org.ID, identity.HashToken(code), inventory.AgentEnrollment{
		Hostname:       hostname,
		OS:             req.OS,
		Architecture:   req.Architecture,
		AgentVersion:   req.AgentVersion,
		InstallationID: installationID,
		TokenHash:      tokenHash,
	})
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrEnrollmentTokenConsumed):
			writeError(w, r, http.StatusGone, "enrollment_token_consumed", "注册码已被使用")
		case errors.Is(err, inventory.ErrEnrollmentTokenExpired):
			writeError(w, r, http.StatusGone, "enrollment_token_expired", "注册码已过期")
		case errors.Is(err, inventory.ErrEnrollmentTokenOSMismatch):
			writeError(w, r, http.StatusBadRequest, "enrollment_token_os_mismatch", "注册码绑定的操作系统与本次注册不一致")
		case errors.Is(err, inventory.ErrNotFound):
			writeError(w, r, http.StatusGone, "enrollment_token_invalid", "注册码无效")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "注册失败")
		}
		return
	}

	policyKey := ""
	if s.policySigner != nil {
		policyKey = string(s.policySigner.PublicKeyPEM())
	}
	writeJSON(w, http.StatusCreated, enrollResponse{
		EndpointID:      endpoint.ID,
		InstallationID:  installationID,
		OrganizationID:  org.ID,
		AgentToken:      agentToken,
		PolicyVersion:   endpoint.PolicyVersion,
		PolicyPublicKey: policyKey,
	})
}

func validOS(os string) bool {
	switch os {
	case "darwin", "windows", "linux":
		return true
	default:
		return false
	}
}
