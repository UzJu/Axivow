//go:build !windows

package platform

import (
	"errors"
	"path/filepath"
	"testing"
)

// 非 Windows 平台的清理辅助必须是无副作用的 no-op。
func TestWindowsPurgeHelpersAreNoOps(t *testing.T) {
	// Linux/macOS 的 helper 单元清理是真实操作；没有单元时应报告未安装。
	if err := RemoveHelperTask(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("RemoveHelperTask = %v，期望 ErrNotInstalled", err)
	}
	if err := RemoveMachineStateDir(); err != nil {
		t.Fatalf("RemoveMachineStateDir = %v，期望 nil", err)
	}
	removed, scheduled, failures := PurgeInstallDir()
	if len(removed) != 0 || len(scheduled) != 0 || len(failures) != 0 {
		t.Fatalf("PurgeInstallDir = %v/%v/%v，期望全空", removed, scheduled, failures)
	}
}

func TestDefaultPathsAreAbsolute(t *testing.T) {
	if DefaultStateDir() == "" || DefaultInstallDir() == "" {
		t.Fatal("默认状态/安装目录不能为空")
	}
	for _, home := range DefaultHomes() {
		if !filepath.IsAbs(home) {
			t.Fatalf("默认 home 必须是绝对路径：%q", home)
		}
	}
}
