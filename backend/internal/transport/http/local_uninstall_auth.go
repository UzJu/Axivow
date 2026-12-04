package httptransport

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

func (s *server) handleLocalUninstallAuthorization(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	deny := func() { writeError(w, r, http.StatusForbidden, "local_uninstall_denied", "卸载授权失败") }
	if !s.localUninstallSecureTransport(r) {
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
	claims, ok := s.inventory.(interface {
		ClaimLocalUninstallChallenge(context.Context, string, string, string, string, string) (bool, error)
	})
	if !ok {
		deny()
		return
	}
	claimed, err := claims.ClaimLocalUninstallChallenge(r.Context(), inst.OrganizationID, inst.EndpointID, inst.InstallationID, tokenHash, req.Nonce)
	if err != nil || !claimed {
		deny()
		return
	}
	grant := uninstallauth.Grant{Target: req.Target, Endpoint: inst.EndpointID, Expires: time.Now().Add(uninstallauth.Lifetime).Unix()}
	grant.Signature = s.policySigner.Sign(grant.Payload())
	writeJSON(w, http.StatusOK, grant)
}

// The allowlist is for dedicated proxy peers. A configured proxy must replace
// the protocol header on every request and restrict access to its backend link.
func (s *server) localUninstallSecureTransport(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	values := r.Header.Values("X-Forwarded-Proto")
	if err != nil || len(values) != 1 || values[0] != "https" {
		return false
	}
	for _, trusted := range s.localUninstallTrustedTLSProxyIPs {
		if peer.Addr().Unmap() == trusted.Unmap() {
			return true
		}
	}
	return false
}
