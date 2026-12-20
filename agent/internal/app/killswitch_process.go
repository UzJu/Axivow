package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// clientStartTimeTolerance 与 sessionmap 解析处的 PID 复用判定保持一致。
const clientStartTimeTolerance = 2 * time.Second

// clientPIDReused verifies that a stored client-kind PID still refers to the
// same process instance before terminating it. When a start time is missing it
// falls back to re-resolving through the recorded hook PID; if that cannot
// confirm the same client it fails closed with a reason.
func clientPIDReused(rec agentruntime.SessionPID, target platform.Process, procs []platform.Process, product string) (bool, string) {
	if rec.ClientStartTime == nil {
		hookPID := rec.HookProcessPID()
		if hookPID > 0 && hookPID != target.PID {
			if resolved, ok := agentruntime.ResolveProductProcess(procs, hookPID, product, agentruntime.SessionPIDMaxDepth); ok && resolved.PID > 0 && resolved.PID != target.PID {
				return true, fmt.Sprintf("记录的客户端 PID %d 与 hook %d 当前解析出的客户端 PID %d 不一致", target.PID, hookPID, resolved.PID)
			}
		}
		if target.StartTime != nil {
			return true, fmt.Sprintf("客户端 PID %d 记录缺少启动时间，无法校验是否被复用", target.PID)
		}
		return false, ""
	}
	if target.StartTime == nil {
		hookPID := rec.HookProcessPID()
		if hookPID > 0 && hookPID != target.PID {
			if resolved, ok := agentruntime.ResolveProductProcess(procs, hookPID, product, agentruntime.SessionPIDMaxDepth); ok && resolved.PID == target.PID {
				return false, ""
			}
		}
		return true, fmt.Sprintf("客户端 PID %d 当前进程缺少启动时间，无法确认与记录一致", target.PID)
	}
	if diff := target.StartTime.Sub(*rec.ClientStartTime).Abs(); diff > clientStartTimeTolerance {
		return true, fmt.Sprintf("客户端 PID %d 启动时间与记录相差 %s，判定 PID 被复用", target.PID, diff.Round(time.Second))
	}
	return false, ""
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
}

// sessionIDPrefix returns a short, log-safe prefix of a native session id: full
// session ids never go into logs.
func sessionIDPrefix(sessionID string) string {
	const maxRunes = 8
	runes := []rune(sessionID)
	if len(runes) <= maxRunes {
		return sessionID
	}
	return string(runes[:maxRunes])
}

// matchedProducts returns the product ids whose matcher accepts p.
func matchedProducts(p platform.Process, matchers []productProcessMatcher) []string {
	var out []string
	for _, matcher := range matchers {
		if matcher.match(p) && !containsFold(out, matcher.product) {
			out = append(out, matcher.product)
		}
	}
	return out
}

// isKillableProcess excludes PID 1, the Agent itself and any other axivow-agent
// process from termination.
func isKillableProcess(p platform.Process, self int) bool {
	if p.PID <= 1 || p.PID == self {
		return false
	}
	return !isAgentProcess(p)
}

// isAgentProcess matches this Agent's own executables by basename.
func isAgentProcess(p platform.Process) bool {
	base := agentruntime.ProcessBasename(p)
	return base != "" && strings.Contains(base, agentProcessToken)
}
