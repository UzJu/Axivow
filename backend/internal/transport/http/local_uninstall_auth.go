package httptransport

import (
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

func (s *server) handleLocalUninstallAuthorization(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deny := func() { writeError(w, r, http.StatusForbidden, "local_uninstall_denied", "卸载授权失败") }
	// The deployment proxy overwrites X-Forwarded-Proto. The CLI itself
	// enforces HTTPS and does not follow redirects.
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		deny()
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || s.inventory == nil || s.identity == nil || s.policySigner == nil {
		deny()
		return
	}
	var req uninstallauth.Request
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if decodeJSON(w, r, &req) != nil || !uninstallauth.ValidOperation(req.Operation) || !uninstallauth.ValidNonce(req.Nonce) || req.Username == "" || req.Password == "" || len(req.Password) > 72 {
		deny()
		return
	}
	tokenHash := uninstallauth.TokenHash(token)
	inst, err := s.inventory.GetAgentInstallationByToken(r.Context(), tokenHash)
	if err != nil || inst.EndpointID == "" || inst.OrganizationID == "" || inst.InstallationID == "" || inst.OrganizationID != req.Organization || inst.InstallationID != req.Installation || req.TokenHash != tokenHash {
		deny()
		return
	}
	key := loginKey(strings.ToLower(strings.TrimSpace(req.Username)), clientIP(r))
	if s.limiter.locked(key, time.Now()) {
		deny()
		return
	}
	user, err := s.identity.GetUserByUsername(r.Context(), inst.OrganizationID, req.Username)
	if err != nil || user.OrganizationID != inst.OrganizationID || user.Disabled || user.MustChangePassword || !identity.HasPermission(user.Role, identity.PermEndpointsRevoke) || !identity.VerifyPassword(user.PasswordHash, req.Password) {
		s.limiter.recordFailure(key, time.Now())
		deny()
		return
	}
	s.limiter.clear(key)
	grant := uninstallauth.Grant{Target: req.Target, Endpoint: inst.EndpointID, Expires: time.Now().Add(uninstallauth.Lifetime).Unix()}
	grant.Signature = s.policySigner.Sign(grant.Payload())
	writeJSON(w, http.StatusOK, grant)
}
