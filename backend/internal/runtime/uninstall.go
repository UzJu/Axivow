package runtime

import "time"

// UninstallVerificationTarget is the recorded dispatch and the version an operator inspected.
type UninstallVerificationTarget struct {
	ActionID       string    `json:"action_id"`
	EndpointID     string    `json:"endpoint_id"`
	InstallationID string    `json:"installation_id"`
	OS             string    `json:"os"`
	DeliveredAt    time.Time `json:"delivered_at"`
	StateVersion   int64     `json:"state_version"`
}

const UninstallVerifierActor = "uninstall_verifier"

// The authenticated operator attests these three independent observations.
// Collection failures, live objects and files awaiting reboot cannot satisfy them.
type UninstallVerification struct {
	UninstallVerificationTarget
	ObservedAt time.Time `json:"observed_at"`
	Service    string    `json:"service"`
	Processes  string    `json:"processes"`
	Files      string    `json:"files"`
	Source     string    `json:"source"`
}

func (v UninstallVerification) ValidAt(now time.Time) bool {
	if v.OS != "windows" && v.OS != "linux" && v.OS != "darwin" {
		return false
	}
	return v.Source == "operator_os_postcheck" && v.Service == "absent" && v.Processes == "absent" && v.Files == "absent" &&
		!v.ObservedAt.Before(v.DeliveredAt) && !v.ObservedAt.After(now) && now.Sub(v.ObservedAt) <= 15*time.Minute
}
