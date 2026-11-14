//go:build !darwin

package egress

import "errors"

// SetSystemProxy is only implemented on macOS; other platforms report the
// proxy layer as partial because clients must be configured by hand.
func SetSystemProxy(_, _ string) error {
	return errors.New("当前平台不支持自动改写系统代理")
}

// RestoreSystemProxy is a no-op where SetSystemProxy is unsupported.
func RestoreSystemProxy(_ string) error { return nil }

// SetSystemPAC is only implemented on macOS.
func SetSystemPAC(_, _ string) error {
	return errors.New("当前平台不支持自动改写 PAC")
}

// RestoreSystemPAC is a no-op where SetSystemPAC is unsupported.
func RestoreSystemPAC(_ string) error { return nil }
