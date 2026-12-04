package runtime

import "time"

const (
	UninstallOperatorReportEvent     = "uninstall_operator_report"
	UninstallCredentialRevokedEvent  = "uninstall_credential_revoked"
	UninstallLegacyReclassifiedEvent = "uninstall_legacy_reclassified"
)

// UninstallVerificationTarget identifies the recorded dispatch. Its credential
// state and heartbeat describe only that installation, and never prove cleanup.
type UninstallVerificationTarget struct {
	ActionID       string    `json:"action_id"`
	EndpointID     string    `json:"endpoint_id"`
	InstallationID string    `json:"installation_id"`
	OS             string    `json:"os"`
	DeliveredAt    time.Time `json:"delivered_at"`
	StateVersion   int64     `json:"state_version"`
}

type UninstallReportTarget struct {
	UninstallVerificationTarget
	CredentialState string     `json:"credential_state"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
}

// UninstallVerification retains the original wire shape for operator reports.
// Source is supplied by the client and has no authority to classify evidence.
type UninstallVerification struct {
	UninstallVerificationTarget
	ObservedAt time.Time `json:"observed_at"`
	Service    string    `json:"service"`
	Processes  string    `json:"processes"`
	Files      string    `json:"files"`
	Source     string    `json:"source"`
}

func (v UninstallVerification) ValidAt(now time.Time) bool {
	return v.ValidObservation() && !v.ObservedAt.Before(v.DeliveredAt) && !v.ObservedAt.After(now) && now.Sub(v.ObservedAt) <= 15*time.Minute
}

func (v UninstallVerification) ValidObservation() bool {
	if v.OS != "windows" && v.OS != "linux" && v.OS != "darwin" {
		return false
	}
	if v.ActionID == "" || v.EndpointID == "" || v.InstallationID == "" || v.StateVersion < 1 || v.DeliveredAt.IsZero() || v.ObservedAt.IsZero() {
		return false
	}
	return (v.Source == "operator_os_postcheck" || v.Source == "operator_report") &&
		uninstallObservation(v.Service, "present", "running") && uninstallObservation(v.Processes, "present", "running") &&
		uninstallObservation(v.Files, "present", "pending_reboot")
}

func uninstallObservation(value, present, other string) bool {
	return value == "absent" || value == present || value == other || value == "unknown" || value == "query_failed"
}
