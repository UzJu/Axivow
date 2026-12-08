package httptransport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// InstallKeyStore is the persistence port for the organization's reusable
// install key. The PostgreSQL store implements it.
type InstallKeyStore interface {
	GetActiveInstallKey(ctx context.Context, orgID string) (inventory.InstallKey, error)
	EnsureInstallKey(ctx context.Context, orgID, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error)
	RotateInstallKey(ctx context.Context, orgID, name, prefix, tokenHash, ciphertext, createdBy string) (inventory.InstallKey, error)
	RevokeInstallKey(ctx context.Context, orgID string) error
}

type installSettingsResponse struct {
	Key        string  `json:"key"`
	Prefix     string  `json:"prefix"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
}

func installSettingsFromKey(key inventory.InstallKey, plaintext string) installSettingsResponse {
	resp := installSettingsResponse{
		Key:       plaintext,
		Prefix:    key.Prefix,
		Name:      key.Name,
		CreatedAt: key.CreatedAt.Format(time.RFC3339),
	}
	if key.LastUsedAt != nil {
		v := key.LastUsedAt.Format(time.RFC3339)
		resp.LastUsedAt = &v
	}
	return resp
}

// ensureInstallKey returns the active install key, creating the default one on
// first use. Creation is idempotent under concurrent reads via the partial
// unique index in the store.
func (s *server) ensureInstallKey(ctx context.Context, orgID, createdBy string) (inventory.InstallKey, string, error) {
	existing, err := s.installKeys.GetActiveInstallKey(ctx, orgID)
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
	key, err := s.installKeys.EnsureInstallKey(ctx, orgID, "默认安装密钥", prefix, hash, ciphertext, createdBy)
	if err != nil {
		return inventory.InstallKey{}, "", err
	}
	plain, err := identity.DecryptInstallKey(s.installKeySecret, key.SecretCiphertext)
	return key, plain, err
}

// handleGetInstallSettings returns the reusable install key and metadata. Any
// caller allowed to enroll endpoints may read it; the key is the credential
// embedded in the generated deployment command.
func (s *server) handleGetInstallSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil || len(s.installKeySecret) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥封装密钥不可用")
		return
	}
	key, plain, err := s.ensureInstallKey(r.Context(), p.User.OrganizationID, p.User.ID)
	if err != nil {
		s.logger.Error("读取安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取安装密钥失败")
		return
	}
	writeJSON(w, http.StatusOK, installSettingsFromKey(key, plain))
}

// handleRotateInstallKey replaces the active key. Existing device tokens keep
// working; only future installs and re-enrollments use the new key.
func (s *server) handleRotateInstallKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil || len(s.installKeySecret) == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥封装密钥不可用")
		return
	}
	full, prefix, hash, err := identity.GenerateInstallKey()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成安装密钥失败")
		return
	}
	ciphertext, err := identity.EncryptInstallKey(s.installKeySecret, full)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "加密安装密钥失败")
		return
	}
	key, err := s.installKeys.RotateInstallKey(r.Context(), p.User.OrganizationID, "默认安装密钥", prefix, hash, ciphertext, p.User.ID)
	if err != nil {
		s.logger.Error("轮换安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "轮换安装密钥失败")
		return
	}
	s.recordAudit(r, "agent.install_key.rotate", "install_key", key.ID, "success", map[string]any{
		"prefix": prefix,
	})
	writeJSON(w, http.StatusOK, installSettingsFromKey(key, full))
}

// handleRevokeInstallKey disables installation until an administrator rotates.
func (s *server) handleRevokeInstallKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.installKeys == nil {
		writeError(w, r, http.StatusServiceUnavailable, "install_keys_unavailable", "安装密钥不可用")
		return
	}
	if err := s.installKeys.RevokeInstallKey(r.Context(), p.User.OrganizationID); err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "没有可吊销的安装密钥")
			return
		}
		s.logger.Error("吊销安装密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "吊销安装密钥失败")
		return
	}
	s.recordAudit(r, "agent.install_key.revoke", "install_key", "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}
