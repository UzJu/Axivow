//go:build !windows

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func dshPreTool(tool string, input map[string]any) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{
		Product:         "deepseek-harness",
		NativeEventName: "tools/pre-execute",
		Fields: map[string]any{
			"tool_name":  tool,
			"tool_input": input,
		},
	}
}

// DeepSeek Harness 的自保护只覆盖已验证的同步工具门禁：Axivow 状态、
// 自有 bundle 与安装文件可拒绝；普通 .dsh 配置与只读访问不得误伤。
func TestDeepSeekHarnessSelfProtection(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(home, ".axivow", "helper.json")
	bundlePath := filepath.Join(home, ".dsh", "profiles", "web", "node_modules", "@axivow", "dsh-security", "package.json")
	userFile := filepath.Join(home, ".dsh", "AGENTS.md")

	cases := []struct {
		name  string
		tool  string
		input map[string]any
		deny  bool
	}{
		{"write-state", "write", map[string]any{"file_path": statePath, "content": "x"}, true},
		{"edit-bundle", "edit", map[string]any{"file_path": bundlePath, "old_string": "a", "new_string": "b"}, true},
		{"bash-remove-state", "bash", map[string]any{"command": `rm -rf "` + filepath.Dir(statePath) + `"`}, true},
		{"bash-remove-bundle", "bash", map[string]any{"command": `rm -rf "` + filepath.Dir(bundlePath) + `"`}, true},
		{"bash-redirect-user-file", "bash", map[string]any{"command": `printf x > "` + userFile + `"`}, false},
		{"write-user-file", "write", map[string]any{"file_path": userFile, "content": "x"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, ok := SelfProtectionDecision(dshPreTool(tc.tool, tc.input))
			if ok != tc.deny {
				t.Fatalf("ok = %v, want %v (decision=%+v)", ok, tc.deny, decision)
			}
			if tc.deny && decision.Action != ActionDeny {
				t.Fatalf("action = %q, want deny", decision.Action)
			}
		})
	}

	// 只读访问不是篡改。
	if _, ok := SelfProtectionDecision(dshPreTool("read", map[string]any{"file_path": statePath})); ok {
		t.Fatal("read of a protected path must not be denied")
	}
}
