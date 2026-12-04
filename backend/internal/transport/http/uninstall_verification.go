package httptransport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type uninstallOperatorStore interface {
	GetUninstallVerificationTarget(context.Context, string, string, string) (runtime.UninstallReportTarget, error)
	RecordUninstallOperatorReport(context.Context, string, string, string, string, runtime.UninstallVerification) error
	RevokeUninstallCredential(context.Context, string, string, string, string, string) (string, error)
}

func decodeUninstallOperatorBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}

// The old verification path accepts the original report wire format. The
// response has the actual action state and the report is only a timeline entry.
func (s *server) handleUninstallVerification(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(uninstallOperatorStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "uninstall_report_unavailable", "卸载报告暂不可用")
		return
	}
	org, actionID, endpoint := p.User.OrganizationID, r.PathValue("action"), r.PathValue("id")
	if r.Method == http.MethodGet {
		target, err := store.GetUninstallVerificationTarget(r.Context(), org, actionID, endpoint)
		if err != nil {
			s.writeActionError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, target.UninstallVerificationTarget)
		return
	}
	var report runtime.UninstallVerification
	if !decodeUninstallOperatorBody(w, r, &report) || !report.ValidObservation() {
		writeError(w, r, http.StatusBadRequest, "invalid_uninstall_report", "需要目标、观测时间及逐项人工报告结果")
		return
	}
	if err := store.RecordUninstallOperatorReport(r.Context(), org, p.User.ID, actionID, endpoint, report); err != nil {
		s.writeActionError(w, r, err)
		return
	}
	action, err := s.runtime.GetAction(r.Context(), org, actionID)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, action)
}

func (s *server) handleRevokeUninstallCredential(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(uninstallOperatorStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "uninstall_credential_revoke_unavailable", "派发凭据撤销暂不可用")
		return
	}
	var req struct {
		InstallationID string `json:"installation_id"`
	}
	if !decodeUninstallOperatorBody(w, r, &req) || req.InstallationID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_uninstall_credential_revoke", "需要确认派发安装 ID")
		return
	}
	result, err := store.RevokeUninstallCredential(r.Context(), p.User.OrganizationID, p.User.ID,
		r.PathValue("action"), r.PathValue("id"), req.InstallationID)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"credential_state": "revoked", "outcome": result, "installation_id": req.InstallationID})
}
