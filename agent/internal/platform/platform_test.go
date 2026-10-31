package platform

import "testing"

func TestPlatformCapabilityMatrix(t *testing.T) {
	for _, osName := range []string{"darwin", "windows", "linux"} {
		d, ok := ForOS(osName)
		if !ok {
			t.Fatalf("缺少 %s 的能力声明", osName)
		}
		if d.MinOSVersion == "" {
			t.Errorf("%s 缺少最低 OS 版本", osName)
		}
		if len(d.Observable) == 0 {
			t.Errorf("%s 缺少可观察字段", osName)
		}
		if len(d.Blocking) == 0 {
			t.Errorf("%s 缺少阻断动作", osName)
		}
		if len(d.Gaps) == 0 {
			t.Errorf("%s 缺少已知缺口", osName)
		}
	}
}

func TestBlockingIsHookBasedAcrossOS(t *testing.T) {
	// 运行时 Block 主要依赖 Claude Hooks/Mods；OS 层只做自有进程终止。
	for _, osName := range []string{"darwin", "windows", "linux"} {
		d, _ := ForOS(osName)
		hasHook := false
		for _, b := range d.Blocking {
			if b == "claude_hooks" || b == "claude_mods" {
				hasHook = true
			}
		}
		if !hasHook {
			t.Errorf("%s 的阻断能力缺少 claude_hooks/claude_mods", osName)
		}
	}
}
