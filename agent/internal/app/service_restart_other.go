//go:build !darwin

package app

// reRegisterService reports whether an external service re-registration was
// scheduled. On these platforms the service manager restarts the replaced
// binary directly, so the caller stops the process and lets KeepAlive/systemd
// bring it back.
func reRegisterService() (bool, error) { return false, nil }
