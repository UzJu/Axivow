package httptransport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// InstallKeyStore is the persistence port for install keys. Keys are scoped to
// the organization or to one department; nil departmentID means organization
// scope. The PostgreSQL store implements it.
type InstallKeyStore interface {
	GetActiveInstallKey(ctx context.Context, orgID string, departmentID *string) (inventory.InstallKey, error)
	EnsureInstallKey(ctx context.Context, orgID string, departmentID *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error)
	RotateInstallKey(ctx context.Context, orgID string, departmentID *string, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error)
	RevokeInstallKey(ctx context.Context, orgID string, departmentID *string) error
}

type installSettingsResponse struct {
	Key            string  `json:"key"`
	Prefix         string  `json:"prefix"`
	Name           string  `json:"name"`
	DepartmentID   *string `json:"department_id,omitempty"`
	DepartmentName string  `json:"department_name,omitempty"`
	CreatedAt      string  `json:"created_at"`
	LastUsedAt     *string `json:"last_used_at,omitempty"`
}

// installKeyScopeRequest is the optional body of rotate/revoke. Omitting
// department_id targets the organization-level key.
type installKeyScopeRequest struct {
	DepartmentID *string `json:"department_id"`
}

func installSettingsFromKey(key inventory.InstallKey, plaintext, departmentName string) installSettingsResponse {
	resp := installSettingsResponse{
		Key:            plaintext,
		Prefix:         key.Prefix,
		Name:           key.Name,
		DepartmentID:   key.DepartmentID,
		DepartmentName: departmentName,
		CreatedAt:      key.CreatedAt.Format(time.RFC3339),
	}
	if key.LastUsedAt != nil {
		v := key.LastUsedAt.Format(time.RFC3339)
		resp.LastUsedAt = &v
	}
	return resp
}

// resolveInstallKeyScope validates a requested department. An empty value means
// organization scope. A department outside the organization is reported as
// not found, so callers can return invalid_department without leaking other
// organizations' identifiers.
func (s *server) resolveInstallKeyScope(ctx context.Context, orgID, raw string) (*string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", nil
	}
	if s.inventory == nil {
		return nil, "", inventory.ErrNotFound
	}
	group, err := s.inventory.GetEndpointGroup(ctx, orgID, raw)
	if err != nil {
		return nil, "", err
	}
	id := group.ID
	return &id, group.Name, nil
}

// ensureInstallKey returns the active key for the scope, creating the default
// one on first use. Creation is idempotent under concurrent reads via the
// partial unique index in the store.
func (s *server) ensureInstallKey(ctx context.Context, orgID, createdBy string, departmentID *string) (inventory.InstallKey, string, error) {
	existing, err := s.installKeys.GetActiveInstallKey(ctx, orgID, departmentID)
	if err == nil {
		plain, decErr := identity.DecryptInstallKey(s.installKeySecret, existing.SecretCiphertext)
		return existing, plain, decErr
	}
	if !errors.Is(err, inventory.ErrNotFound) {
		return inventory.InstallKey{}, "", err
	}
	full, prefix, hash, err := identity.GenerateInstallKey()
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	ciphertext, err := identity.EncryptInstallKey(s.installKeySecret, full)
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	key, err := s.installKeys.EnsureInstallKey(ctx, orgID, departmentID, "默认安装密钥", prefix, hash, ciphertext, createdBy)
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	plain, err := identity.DecryptInstallKey(s.installKeySecret, key.SecretCiphertext)
	return key, plain, err
}

// issueInstallKey generates a new key for the scope, replaces the active one and
// records the rotation audit. Used by the explicit rotate endpoint and by the
// read path when the stored ciphertext can no longer be opened.
func (s *server) issueInstallKey(r *http.Request, orgID, userID string, departmentID *string) (inventory.InstallKey, string, error) {
	full, prefix, hash, err := identity.GenerateInstallKey()
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	ciphertext, err := identity.EncryptInstallKey(s.installKeySecret, full)
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	key, err := s.installKeys.RotateInstallKey(r.Context(), orgID, departmentID, "默认安装密钥", prefix, hash, ciphertext, userID)
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	s.recordAudit(r, "agent.install_key.rotate", "install_key", key.ID, "success", map[string]any{
		"prefix":        prefix,
		"department_id": departmentID,
	})
	return key, full, nil
}

// handleGetInstallSettings returns the reusable install key and metadata for
// the organization or for the requested department. Any caller allowed to
// enroll endpoints may read it; the key is the credential embedded in the
// generated deployment command.
func (s *server) handleGetInstallSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil || len(s.installKeySecret) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥封装密钥不可用")
		return
	}
	departmentID, departmentName, err := s.resolveInstallKeyScope(r.Context(), p.User.OrganizationID, r.URL.Query().Get("department_id"))
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusBadRequest, "invalid_department", "department_id 不存在或不属于当前组织")
			return
		}
		s.logger.Error("校验安装密钥部门失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "校验部门失败")
		return
	}
	key, plain, err := s.ensureInstallKey(r.Context(), p.User.OrganizationID, p.User.ID, departmentID)
	if errors.Is(err, identity.ErrInstallKeyUndecryptable) {
		// 封装密钥变更或密文损坏后原密钥不可恢复：直接为该范围重新签发，
		// 否则控制台永远无法再为这个部门生成安装命令。
		s.logger.Warn("安装密钥密文无法解密，重新签发", "department_id", departmentID)
		key, plain, err = s.issueInstallKey(r, p.User.OrganizationID, p.User.ID, departmentID)
	}
	if err != nil {
		s.logger.Error("读取安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取安装密钥失败")
		return
	}
	writeJSON(w, http.StatusOK, installSettingsFromKey(key, plain, departmentName))
}

// decodeInstallKeyScope reads the optional body of rotate/revoke. An empty body
// means organization scope.
func decodeInstallKeyScope(w http.ResponseWriter, r *http.Request) (*string, bool) {
	var req installKeyScopeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, true
		}
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return nil, false
	}
	return req.DepartmentID, true
}

func (s *server) resolveRequestedInstallKeyScope(w http.ResponseWriter, r *http.Request, orgID string) (*string, string, bool) {
	requested, ok := decodeInstallKeyScope(w, r)
	if !ok {
		return nil, "", false
	}
	raw := ""
	if requested != nil {
		raw = *requested
	}
	departmentID, departmentName, err := s.resolveInstallKeyScope(r.Context(), orgID, raw)
	if err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusBadRequest, "invalid_department", "department_id 不存在或不属于当前组织")
			return nil, "", false
		}
		s.logger.Error("校验安装密钥部门失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "校验部门失败")
		return nil, "", false
	}
	return departmentID, departmentName, true
}

// handleRotateInstallKey replaces the active key for the requested scope.
// Existing device tokens keep working; only future installs and
// re-enrollments use the new key.
func (s *server) handleRotateInstallKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil || len(s.installKeySecret) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥封装密钥不可用")
		return
	}
	departmentID, departmentName, ok := s.resolveRequestedInstallKeyScope(w, r, p.User.OrganizationID)
	if !ok {
		return
	}
	key, full, err := s.issueInstallKey(r, p.User.OrganizationID, p.User.ID, departmentID)
	if err != nil {
		s.logger.Error("轮换安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "轮换安装密钥失败")
		return
	}
	writeJSON(w, http.StatusOK, installSettingsFromKey(key, full, departmentName))
}

// handleRevokeInstallKey disables installation for the requested scope until an
// administrator rotates a replacement.
func (s *server) handleRevokeInstallKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥不可用")
		return
	}
	departmentID, _, ok := s.resolveRequestedInstallKeyScope(w, r, p.User.OrganizationID)
	if !ok {
		return
	}
	if err := s.installKeys.RevokeInstallKey(r.Context(), p.User.OrganizationID, departmentID); err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "没有可吊销的安装密钥")
			return
		}
		s.logger.Error("吊销安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "吊销安装密钥失败")
		return
	}
	s.recordAudit(r, "agent.install_key.revoke", "install_key", "", "success", map[string]any{
		"department_id": departmentID,
	})
	w.WriteHeader(http.StatusNoContent)
}
