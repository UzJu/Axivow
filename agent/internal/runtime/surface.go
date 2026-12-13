package runtime

import (
	"os"
	"strings"
)

// DetectSurface infers the Claude Code runtime surface. It is kept as the
// Claude Code default wrapper for DetectSurfaceFor; codex 等其他产品必须使用
// DetectSurfaceFor，不得把 Claude Code 的信号当成通用表面。
func DetectSurface() string {
	return DetectSurfaceFor("claude-code")
}

// DetectSurfaceFor infers the runtime surface for a product.
//
// Claude Code 已验证 CLI、Desktop、VS Code 三种表面；Codex 与 Hermes 只验证了
// CLI 表面，IDE/Desktop 未验证，因此这里只按已验证的 CLI 表面返回，遇到嵌入
// IDE 的终端信号时返回 unknown，不以 CLI 能力代表其他表面。未知产品一律返回
// unknown：没有该产品的表面证据时不猜测。
func DetectSurfaceFor(product string) string {
	switch product {
	case "claude-code":
		return detectClaudeCodeSurface()
	case "codex":
		return detectCodexSurface()
	case "cursor":
		// Cursor 官方只给出 hooks.json 配置路径，未给出可区分 Desktop/CLI 的
		// 运行表面信号（契约 §1）；无法区分时统一 unknown，不以某一表面代表
		// 其他表面，也不采信 Claude Code 的专属入口变量。
		return "unknown"
	case "openclaw":
		// OpenClaw 的 Gateway、CLI、Desktop 与 node 在 hook 层没有已实机验证的
		// 区分信号；不以 Gateway 的能力代表全部客户端表面，统一返回 unknown。
		return "unknown"
	case "qoder", "qoder-cn":
		return detectQoderSurface()
	case "hermes":
		return detectHermesSurface()
	case "cline":
		// Cline 的运行表面由 payload 契约推断（扩展事件 → vs-code，SDK 事件 →
		// cli），adapter 在 normalize 中覆盖；这里本身不做进程嗅探，
		// 也不假设 VS Code 系扩展的表面对其他发行形态成立（契约 §8.1）。
		return "unknown"
	case "deepseek-harness", "antigravity":
		return ProductSurfaceFromPath(product, os.Args[0])
	default:
		return "unknown"
	}
}

// detectClaudeCodeSurface 是原有的 Claude Code 表面判定，行为保持不变。
//
// Known signals:
//   - VS Code: TERM_PROGRAM=vscode, or CLAUDE_CODE_ENTRYPOINT containing vscode
//   - Desktop: CLAUDE_CODE_ENTRYPOINT containing desktop
//   - otherwise: cli (the default when a terminal or unknown host launches us)
func detectClaudeCodeSurface() string {
	entry := os.Getenv("CLAUDE_CODE_ENTRYPOINT")
	switch {
	case os.Getenv("TERM_PROGRAM") == "vscode":
		return "vs-code"
	case containsFold(entry, "vscode") || containsFold(entry, "vs-code"):
		return "vs-code"
	case containsFold(entry, "desktop"):
		return "desktop"
	default:
		return "cli"
	}
}

// detectCodexSurface 只承认已验证的 CLI 表面。Codex 没有专属的运行表面信号；
// TERM_PROGRAM=vscode 表示 hook 可能由嵌入 IDE 的终端触发，该表面未验证，
// 因此返回 unknown 而不是 cli。
func detectCodexSurface() string {
	if os.Getenv("TERM_PROGRAM") == "vscode" {
		return "unknown"
	}
	return "cli"
}

// detectQoderSurface 只承认已验证的 CLI 表面。Qoder GUI/IDE 声称与 CLI hooks
// 兼容但本 adapter 未覆盖；嵌入式终端信号出现时返回 unknown，不以 CLI 能力
// 代表 GUI 表面。
func detectQoderSurface() string {
	if os.Getenv("TERM_PROGRAM") == "vscode" {
		return "unknown"
	}
	return "cli"
}

// detectHermesSurface 只承认已验证的 CLI 表面。Hermes 没有专属的运行表面信号；
// TERM_PROGRAM=vscode 表示 hook 可能由嵌入 IDE 的终端触发，该表面未验证，返回
// unknown 而不是 cli。不读取 HTTP 代理或 Axivow 自身环境变量，也不猜测
// Desktop/ACP 表面。
func detectHermesSurface() string {
	if os.Getenv("TERM_PROGRAM") == "vscode" {
		return "unknown"
	}
	return "cli"
}

func containsFold(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalsFold(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func equalsFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// ProductSurfaceFromPath recognizes product-owned executable names and
// Antigravity's documented data directories in hook context.
func ProductSurfaceFromPath(product, path string) string {
	path = strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	parts := strings.Split(path, "/")
	base := strings.TrimSuffix(parts[len(parts)-1], ".exe")
	switch product {
	case "deepseek-harness":
		switch base {
		case "dsh", "dsh.cmd", "dsh.ps1":
			return "cli"
		case "deepseek harness", "deepseek-harness":
			return "desktop"
		}
		if strings.Contains(path, "/resources/app/dsh/") {
			return "desktop"
		}
		if strings.Contains(path, "/node_modules/@deepseek-ai/dsh/") {
			return "cli"
		}
	case "antigravity":
		if base == "agy" || strings.Contains(path, "/antigravity-cli/") {
			return "cli"
		}
		// Antigravity 2.x ships the IDE as a separate bundle whose executable
		// and bundle name contain a space ("Antigravity IDE").
		if base == "antigravity-ide" || base == "antigravity ide" ||
			strings.Contains(path, "/antigravity-ide/") || strings.Contains(path, "/antigravity ide.app/") {
			return "ide"
		}
		if base == "antigravity" || strings.Contains(path, "/antigravity/") {
			return "desktop"
		}
	}
	return "unknown"
}
