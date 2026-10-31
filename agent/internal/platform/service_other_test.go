//go:build !windows

package platform

import "testing"

// 非 Windows 平台的清理辅助必须是无副作用的 no-op。
func TestWindowsPurgeHelpersAreNoOps(t *testing.T) {
	if err := RemoveHelperTask(); err != nil {
		t.Fatalf("RemoveHelperTask = %v，期望 nil", err)
	}
	if err := RemoveMachineStateDir(); err != nil {
		t.Fatalf("RemoveMachineStateDir = %v，期望 nil", err)
	}
	removed, scheduled, failures := PurgeInstallDir()
	if len(removed) != 0 || len(scheduled) != 0 || len(failures) != 0 {
		t.Fatalf("PurgeInstallDir = %v/%v/%v，期望全空", removed, scheduled, failures)
	}
}
