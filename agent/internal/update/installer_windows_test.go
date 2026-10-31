//go:build windows

package update

import (
	"runtime"
	"testing"
)

func TestWindowsPlatformIsSupported(t *testing.T) {
	if err := supportedPlatform("windows"); err != nil {
		t.Fatalf("Windows 应由独立 updater 支持，得到 %v", err)
	}
}

// TestApplyRejectsMissingArtifactOnWindows 确认 Windows 也会先做摘要校验，
// 不会在缺少制品时启动 updater。
func TestApplyRejectsMissingArtifactOnWindows(t *testing.T) {
	inst := NewInstaller(`C:\axivow\axivow-agent.exe`)
	res, err := inst.Apply(Offer{Version: "0.2.0", OS: "windows", Arch: runtime.GOARCH}, nil)
	if err == nil {
		t.Fatal("缺少制品应失败")
	}
	if res.Stage != StageVerifyDigest {
		t.Fatalf("Result.Stage=%q，期望 verify_digest", res.Stage)
	}
}
