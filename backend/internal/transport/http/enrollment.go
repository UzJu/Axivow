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
	CSR          string `json:"csr"`
}

type enrollResponse struct {
	EndpointID     string `json:"endpoint_id"`
	InstallationID string `json:"installation_id"`
	ClientCert     string `json:"client_certificate"`
	ServerCA       string `json:"server_ca"`
	PolicyVersion  string `json:"policy_version"`
}

// handleEnrollAgent exchanges a one-time enrollment code for a device
// identity. It is authenticated by the X-Enrollment-Code header over TLS, not
// by a web session.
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
	if req.OS == "" || req.Architecture == "" || req.AgentVersion == "" || req.CSR == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少必填字段")
		return
	}

	org, err := s.identity.GetOrganization(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "注册失败")
		return
	}
	tok, err := s.inventory.ConsumeEnrollmentToken(r.Context(), org.ID, identity.HashToken(code))
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrEnrollmentTokenConsumed):
			writeError(w, r, http.StatusGone, "enrollment_token_consumed", "注册码已被使用")
		case errors.Is(err, inventory.ErrEnrollmentTokenExpired):
			writeError(w, r, http.StatusGone, "enrollment_token_expired", "注册码已过期")
		default:
			writeError(w, r, http.StatusGone, "enrollment_token_invalid", "注册码无效")
		}
		return
	}

	certPEM, serial, err := s.ca.SignCSR([]byte(req.CSR), 90*24*time.Hour)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_csr", "证书请求无效")
		return
	}

	hostname := req.Hostname
	if hostname == "" {
		hostname = "unknown"
	}
	var groupID *string
	if tok.DeviceGroupID != nil {
		groupID = tok.DeviceGroupID
	}
	endpoint, err := s.inventory.CreateEndpoint(r.Context(), org.ID, inventory.Endpoint{
		Hostname:     hostname,
		OS:           req.OS,
		Architecture: req.Architecture,
		GroupID:      groupID,
		Status:       inventory.EndpointRegistered,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "注册失败")
		return
	}
	installationID := newInstallationID()
	if err := s.inventory.CreateAgentInstallation(r.Context(), org.ID, endpoint.ID, installationID, req.AgentVersion, serial); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "注册失败")
		return
	}

	writeJSON(w, http.StatusCreated, enrollResponse{
		EndpointID:     endpoint.ID,
		InstallationID: installationID,
		ClientCert:     string(certPEM),
		ServerCA:       string(s.ca.CertificatePEM()),
		PolicyVersion:  "",
	})
}

// handleListAgentReleases returns the signed, versioned agent release index.
// No releases are packaged until the release pipeline runs, so the list is
// honestly empty.
func (s *server) handleListAgentReleases(w http.ResponseWriter, r *http.Request) {
	writeList(w, []inventory.AgentRelease{}, "")
}

func (s *server) handleGetAgentRelease(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, "not_found", "该版本/平台的 Agent 制品尚未发布")
}

func validOS(os string) bool {
	switch os {
	case "darwin", "windows", "linux":
		return true
	default:
		return false
	}
}

type renewAgentRequest struct {
	InstallationID string `json:"installation_id"`
	CSR            string `json:"csr"`
}

type renewAgentResponse struct {
	ClientCert string `json:"client_certificate"`
	ServerCA   string `json:"server_ca"`
}

// handleRenewAgent rotates a device certificate over the existing mTLS
// channel. The presented certificate must still be valid; the new serial
// replaces the old one so only the newest certificate authenticates.
func (s *server) handleRenewAgent(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		writeError(w, r, http.StatusUnauthorized, "agent_identity_required", "需要经过验证的 Agent 客户端证书")
		return
	}
	serial := r.TLS.VerifiedChains[0][0].SerialNumber.Text(16)
	inst, err := s.inventory.GetAgentInstallationByCertificate(r.Context(), serial)
	if err != nil {
		writeError(w, r, http.StatusUnauthorized, "agent_identity_invalid", "Agent 身份不存在或已撤销")
		return
	}
	var req renewAgentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.InstallationID != inst.InstallationID || req.CSR == "" {
		writeError(w, r, http.StatusForbidden, "identity_mismatch", "安装身份不匹配")
		return
	}
	certPEM, newSerial, err := s.ca.SignCSR([]byte(req.CSR), 90*24*time.Hour)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_csr", "证书请求无效")
		return
	}
	if err := s.inventory.UpdateInstallationCertificate(r.Context(), inst.InstallationID, newSerial); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新证书失败")
		return
	}
	writeJSON(w, http.StatusOK, renewAgentResponse{
		ClientCert: string(certPEM),
		ServerCA:   string(s.ca.CertificatePEM()),
	})
}
