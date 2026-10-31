package runtime

import "testing"

// clearSurfaceEnv 隔离运行测试机器的终端环境，避免外层终端影响断言。
func clearSurfaceEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TERM_PROGRAM", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")
}

func TestDetectSurfaceForClaudeCode(t *testing.T) {
	cases := []struct {
		name  string
		term  string
		entry string
		want  string
	}{
		{"无信号默认 cli", "", "", "cli"},
		{"TERM_PROGRAM=vscode", "vscode", "", "vs-code"},
		{"入口含 vscode", "", "claude-vscode", "vs-code"},
		{"入口含 vs-code", "", "claude-vs-code", "vs-code"},
		{"入口含 desktop", "", "claude-desktop", "desktop"},
		// 原有优先级：TERM_PROGRAM 先于入口判断。
		{"vscode 终端优先于 desktop 入口", "vscode", "claude-desktop", "vs-code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSurfaceEnv(t)
			t.Setenv("TERM_PROGRAM", tc.term)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entry)
			if got := DetectSurfaceFor("claude-code"); got != tc.want {
				t.Fatalf("DetectSurfaceFor(claude-code) = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestDetectSurfaceKeepsClaudeDefault(t *testing.T) {
	clearSurfaceEnv(t)
	t.Setenv("TERM_PROGRAM", "vscode")
	if got, want := DetectSurface(), DetectSurfaceFor("claude-code"); got != want {
		t.Fatalf("DetectSurface() 应等同于 Claude Code 默认，得到 %q vs %q", got, want)
	}
}

func TestDetectSurfaceForCodex(t *testing.T) {
	// Codex 只验证了 CLI 表面：没有专属信号时按 cli 报告，嵌入 IDE 的终端
	// 无法区分 CLI/IDE，返回 unknown 而不是冒充 cli。
	cases := []struct {
		name  string
		term  string
		entry string
		want  string
	}{
		{"无信号", "", "", "cli"},
		{"普通终端", "Apple_Terminal", "", "cli"},
		{"VS Code 终端", "vscode", "", "unknown"},
		// Claude Code 专属入口变量不得用于 Codex 表面判定。
		{"Claude 入口变量不影响 Codex", "", "claude-desktop", "cli"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSurfaceEnv(t)
			t.Setenv("TERM_PROGRAM", tc.term)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entry)
			if got := DetectSurfaceFor("codex"); got != tc.want {
				t.Fatalf("DetectSurfaceFor(codex) = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestClineSurfaceUnknown(t *testing.T) {
	// Cline 表面由 payload 契约推断（契约 §8.1），环境变量不能冒充已验证表面。
	clearSurfaceEnv(t)
	for _, term := range []string{"", "vscode", "Apple_Terminal"} {
		t.Setenv("TERM_PROGRAM", term)
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", "claude-vscode")
		if got := DetectSurfaceFor("cline"); got != "unknown" {
			t.Fatalf("DetectSurfaceFor(cline) 应返回 unknown，TERM_PROGRAM=%q 时得到 %q", term, got)
		}
	}
}

func TestDetectSurfaceForUnknownProduct(t *testing.T) {
	clearSurfaceEnv(t)
	t.Setenv("TERM_PROGRAM", "vscode")
	for _, product := range []string{"", "unknown-product"} {
		if got := DetectSurfaceFor(product); got != "unknown" {
			t.Fatalf("未知产品 %q 应返回 unknown，得到 %q", product, got)
		}
	}
}
