package runtime

import (
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// ProcessBasename returns the lowercased executable basename, falling back to
// the process name when the executable path is unavailable.
func ProcessBasename(p platform.Process) string {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = p.Name
	}
	return strings.ToLower(base)
}

// ProcessMatcherFor returns a matcher for one product's client processes. An
// unknown product never matches: callers must not guess which process belongs
// to which product.
func ProcessMatcherFor(product string) func(platform.Process) bool {
	token := ""
	switch strings.ToLower(strings.TrimSpace(product)) {
	case ProductClaudeCode:
		token = "claude"
	case ProductCodex:
		token = "codex"
	case ProductQoder, ProductQoderCN:
		// 覆盖 qoder/qodercli/qodercn/qoderclicn 四个二进制名。
		token = "qoder"
	case ProductHermes:
		// Hermes shell hook 的父进程是长驻的 hermes 客户端；按 basename 匹配。
		token = "hermes"
	case "deepseek-harness", "antigravity":
		return func(p platform.Process) bool {
			return ProductSurfaceFromPath(product, ProcessBasename(p)) != "unknown"
		}
	case ProductCursor:
		// Cursor 的客户端进程名跨平台不同：macOS/Windows 为 Cursor(.exe) 或
		// Cursor Helper，Linux 启动器为小写 cursor；cursor-agent 为 CLI。
		return func(p platform.Process) bool {
			base := ProcessBasename(p)
			if base == "" {
				return false
			}
			lower := strings.ToLower(base)
			return strings.EqualFold(base, "cursor") ||
				strings.Contains(base, "Cursor") ||
				strings.Contains(lower, "cursor-agent")
		}
	default:
		return func(platform.Process) bool { return false }
	}
	return func(p platform.Process) bool {
		base := ProcessBasename(p)
		return base != "" && strings.Contains(base, token)
	}
}

// ResolveProductProcess walks the process table from startPID towards its
// ancestors (at most maxDepth levels) and returns the first process whose
// basename matches product. The starting process itself is a candidate, so a
// record that already stores a resolved client PID resolves to itself.
func ResolveProductProcess(procs []platform.Process, startPID int, product string, maxDepth int) (platform.Process, bool) {
	var zero platform.Process
	if startPID <= 0 || maxDepth < 0 {
		return zero, false
	}
	match := ProcessMatcherFor(product)
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		if _, ok := byPID[p.PID]; !ok {
			byPID[p.PID] = p
		}
	}
	seen := make(map[int]bool, maxDepth+1)
	current := startPID
	for depth := 0; depth <= maxDepth; depth++ {
		if seen[current] {
			break
		}
		seen[current] = true
		p, ok := byPID[current]
		if !ok {
			break
		}
		if match(p) {
			return p, true
		}
		if p.PPID <= 0 || p.PPID == p.PID {
			break
		}
		current = p.PPID
	}
	return zero, false
}
