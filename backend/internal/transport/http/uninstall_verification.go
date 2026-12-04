package httptransport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *server) handleUninstallVerification(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := principalFrom(r.Context())
	targets, ok := s.runtime.(interface {
		GetUninstallVerificationTarget(context.Context, string, string, string) (runtime.UninstallVerificationTarget, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "uninstall_verification_unavailable", "Uninstall verification is unavailable")
		return
	}
	org := p.User.OrganizationID
	target, err := targets.GetUninstallVerificationTarget(r.Context(), org, r.PathValue("action"), r.PathValue("id"))
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, target)
		return
	}
	var v runtime.UninstallVerification
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if decodeJSON(w, r, &v) != nil || !v.ValidAt(time.Now()) {
		writeError(w, r, http.StatusBadRequest, "invalid_uninstall_verification", "Current service, process and file absence observations are required")
		return
	}
	action, err := s.runtime.GetAction(r.Context(), org, target.ActionID)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	if !runtime.CanTransitionAction("uninstall", action.Status, runtime.ActionVerified) || runtime.ActionStatusEquivalent(action.Status, runtime.ActionVerified) {
		s.writeActionError(w, r, runtime.ErrInvalidActionTransition)
		return
	}
	evidence := map[string]any{
		"action_id": v.ActionID, "endpoint_id": v.EndpointID, "installation_id": v.InstallationID, "os": v.OS,
		"delivered_at": v.DeliveredAt, "state_version": v.StateVersion, "observed_at": v.ObservedAt,
		"service": v.Service, "processes": v.Processes, "files": v.Files, "source": v.Source,
	}
	action, err = s.runtime.TransitionAction(r.Context(), org, target.ActionID, action.Status, runtime.ActionVerified,
		runtime.UninstallVerifierActor, p.User.ID, "independent_os_postcheck", evidence)
	if err != nil {
		if errors.Is(err, runtime.ErrActionStateConflict) {
			writeError(w, r, http.StatusConflict, "uninstall_verification_conflict", "Evidence no longer matches the dispatched installation or action version")
			return
		}
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, action)
}
