package httptransport

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// maxEnrollmentTokenTTLSeconds bounds a caller-supplied enrollment token
// lifetime at 24 hours. Anything longer turns a one-time code into a durable
// credential; larger values also risk duration overflow.
const maxEnrollmentTokenTTLSeconds = 24 * 60 * 60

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
	if req.ExpiresInSeconds < 0 || req.ExpiresInSeconds > maxEnrollmentTokenTTLSeconds {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "expires_in_seconds 必须在 0 到 86400 之间")
		return
	}
	// The group must exist inside the caller's organization. Validating before
	// creating the token means an invalid group never consumes an enrollment
	// code (a token is only generated after this check).
	if req.DeviceGroupID != nil {
		if _, err := s.inventory.GetEndpointGroup(r.Context(), p.User.OrganizationID, *req.DeviceGroupID); err != nil {
			if errors.Is(err, inventory.ErrNotFound) {
				writeError(w, r, http.StatusBadRequest, "invalid_device_group", "device_group_id 不存在或不属于当前组织")
			} else {
				writeError(w, r, http.StatusInternalServerError, "internal_error", "校验设备组失败")
			}
			return
		}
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
	tokenID, err := s.inventory.CreateEnrollmentToken(r.Context(), p.User.OrganizationID, tokenHash, req.OS, req.DeviceGroupID, expiresAt, p.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建注册码失败")
		return
	}
	// 审计只记录标识与期限，绝不写入注册码原文（明文只返回给创建者一次）。
	s.recordAudit(r, "agent.enrollment_token.create", "enrollment_token", tokenID, "success", map[string]any{
		"os":              req.OS,
		"device_group_id": req.DeviceGroupID,
		"expires_at":      expiresAt.Format(time.RFC3339),
	})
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
	if !validOS(req.OS) || req.Architecture == "" || req.AgentVersion == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "os/architecture/agent_version 缺失或无效")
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
	// Agent-originated audit: the enrollment code is the only credential here,
	// so the actor is the new installation. Best-effort, like other audit writes.
	if s.identity != nil {
		_ = s.identity.AppendAudit(r.Context(), org.ID, audit.Record{
			ActorID:    installationID,
			ActorType:  "agent",
			Action:     "agent.enroll",
			TargetType: "endpoint",
			TargetID:   endpoint.ID,
			RequestID:  requestIDFrom(r.Context()),
			Result:     "success",
			Diff: map[string]any{
				"installation_id": installationID,
				"os":              req.OS,
				"architecture":    req.Architecture,
				"agent_version":   req.AgentVersion,
			},
		})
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

// handleAgentAuthCheck validates the presenting Agent's Bearer token without
// any side effect. It lets the installer verify an existing installed identity
// before skipping enrollment, so a revoked/expired token does not silently
// leave the endpoint unauthenticated until it fails later at gRPC connect.
func (s *server) handleAgentAuthCheck(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.agentInstallation(r); !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Agent 令牌无效或已失效")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validOS(os string) bool {
	switch os {
	case "darwin", "windows", "linux":
		return true
	default:
		return false
	}
}
