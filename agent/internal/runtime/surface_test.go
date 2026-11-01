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

func TestDetectSurfaceForCursor(t *testing.T) {
	// 契约 docs/architecture/cursor-adapter-hooks.md §1：Cursor 官方只给出配置
	// 路径，未给出逐表面支持矩阵；无法区分 Desktop/CLI 时统一 unknown，不以某一
	// 表面代表其他表面，也不采信 Claude Code 的专属入口变量。
	cases := []struct {
		name  string
		term  string
		entry string
	}{
		{"无信号", "", ""},
		{"普通终端", "Apple_Terminal", ""},
		{"VS Code 终端", "vscode", ""},
		{"Claude 入口变量不影响 Cursor", "", "claude-desktop"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSurfaceEnv(t)
			t.Setenv("TERM_PROGRAM", tc.term)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entry)
			if got := DetectSurfaceFor("cursor"); got != "unknown" {
				t.Fatalf("DetectSurfaceFor(cursor) = %q，期望 unknown", got)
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

func TestHermesSurfaceUnknownWithoutEvidence(t *testing.T) {
	// Hermes 只承认 CLI 表面：普通终端返回 cli，VS Code 嵌入终端未验证返回
	// unknown，且不猜测 Desktop/ACP。
	cases := []struct {
		name  string
		term  string
		entry string
		want  string
	}{
		{"无信号", "", "", "cli"},
		{"普通终端", "Apple_Terminal", "", "cli"},
		{"VS Code 终端", "vscode", "", "unknown"},
		// Claude Code 专属入口变量不得用于 Hermes 表面判定。
		{"Claude 桌面入口不影响 Hermes", "", "claude-desktop", "cli"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSurfaceEnv(t)
			t.Setenv("TERM_PROGRAM", tc.term)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entry)
			if got := DetectSurfaceFor("hermes"); got != tc.want {
				t.Fatalf("DetectSurfaceFor(hermes) = %q，期望 %q", got, tc.want)
			}
		})
	}
	// HTTP 代理环境变量不得参与表面判断。
	clearSurfaceEnv(t)
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	if got := DetectSurfaceFor("hermes"); got != "cli" {
		t.Fatalf("代理环境变量不应影响 Hermes 表面判定，得到 %q", got)
	}
}
