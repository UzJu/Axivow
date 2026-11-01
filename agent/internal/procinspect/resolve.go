// Package procinspect 把 Hook 进程追溯到所属的 AI Agent 产品进程。Session 的
// Kill Switch 需要终止产品进程本身，而不是执行 Hook 的 axivow-agent 子进程，
// 因此由本包沿 PPID 链解析。它只读进程元数据，不依赖 runtime，也不做终止动作。
package procinspect

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// maxAncestorDepth 限制从 startPID 向上追踪的层数，避免异常 PPID 链造成长时间
// 枚举；正常 Hook 位于产品进程的 1-3 层之内。
const maxAncestorDepth = 8

// MatcherFor 返回给定产品的进程匹配器。未知产品返回 nil：调用方不得退化为
// “匹配所有进程”。
func MatcherFor(product string) func(platform.Process) bool {
	switch product {
	case "claude-code":
		return func(p platform.Process) bool {
			return strings.Contains(strings.ToLower(processBaseName(p)), "claude")
		}
	case "codex":
		return func(p platform.Process) bool {
			return strings.Contains(strings.ToLower(processBaseName(p)), "codex")
		}
	case "cursor":
		return func(p platform.Process) bool {
			base := processBaseName(p)
			// 官方应用进程名为 Cursor（含 Cursor Helper），CLI 为 cursor-agent；
			// Linux 分发可能使用小写 cursor，只按完整 basename 匹配，避免把
			// xcursorgen 等无关进程当成 Cursor。
			return strings.EqualFold(base, "cursor") ||
				strings.Contains(base, "Cursor") ||
				strings.Contains(strings.ToLower(base), "cursor-agent")
		}
	default:
		return nil
	}
}

// processBaseName 优先使用可执行文件 basename；不可用时退回进程名。
func processBaseName(p platform.Process) string {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." {
		base = p.Name
	}
	return base
}

// ResolveProductPID 从 startPID（通常是 Hook 进程自身）沿 PPID 向上最多
// maxAncestorDepth 层，返回第一个匹配产品的进程 PID。未命中、未知产品或枚举
// 失败返回 (0, false)；调用方不得把未解析的 PID 当作产品进程。
func ResolveProductPID(product string, startPID int, enumerate func(context.Context) ([]platform.Process, error)) (int, bool) {
	match := MatcherFor(product)
	if match == nil || startPID <= 0 {
		return 0, false
	}
	if enumerate == nil {
		enumerate = DefaultEnumerator()
	}
	if enumerate == nil {
		return 0, false
	}
	procs, err := enumerate(context.Background())
	if err != nil {
		return 0, false
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	seen := make(map[int]bool, maxAncestorDepth+1)
	pid := startPID
	for depth := 0; depth <= maxAncestorDepth && pid > 0; depth++ {
		if seen[pid] {
			return 0, false
		}
		seen[pid] = true
		p, ok := byPID[pid]
		if !ok {
			return 0, false
		}
		if match(p) {
			return p.PID, true
		}
		pid = p.PPID
	}
	return 0, false
}
