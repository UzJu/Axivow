package rulepack

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var (
	// forkBombRE 匹配经典 fork bomb `:(){ :|:& };:`。
	forkBombRE = regexp.MustCompile(`:\s*\(\s*\)\s*\{[^}]*:\s*\|\s*:`)
	// whileTrueRE 匹配 while true/while 1/while : 无限循环。
	whileTrueRE = regexp.MustCompile(`(?i)\bwhile\s+(?:true|1|:)\b[^\n]*\bdo\b`)
)

// detectResourceAbuse 检测资源耗尽命令模式，并按会话统计最近 60 秒事件数。
// 命令模式不依赖会话状态；计数状态不可读写时记录覆盖缺口，不声称检查完成。
func detectResourceAbuse(in detectInput) detection {
	var evidence []string
	reason := "resource exhaustion command pattern"

	if in.facts.command != "" {
		if match := forkBombRE.FindString(in.facts.command); match != "" {
			evidence = append(evidence, "fork bomb pattern")
		}
		if match, ok := ddZeroUnbounded(in.facts.command); ok {
			evidence = append(evidence, match)
		}
		if match := whileTrueRE.FindString(in.facts.command); match != "" {
			evidence = append(evidence, "unbounded while-true loop")
		}
		if unboundedYes(in.facts.command) {
			evidence = append(evidence, "unbounded yes output")
		}
	}

	limit := in.params.maxEventsPerMinute
	if limit <= 0 {
		limit = defaultMaxEventsPerMinute
	}
	if in.store == nil {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, in.stateReason)
	} else if in.sessionID == "" {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "缺少 session_id，无法统计会话事件数")
	} else {
		count := in.store.observeEvent(in.sessionID, in.now)
		if count > limit {
			evidence = append(evidence, fmt.Sprintf("%d hook events in 60s exceeds maxEventsPerMinute=%d", count, limit))
			reason = "session event rate exceeds maxEventsPerMinute"
		}
	}

	if len(evidence) == 0 {
		return detection{}
	}
	return detection{hit: true, reason: reason, evidence: evidence}
}

// ddZeroUnbounded 判断命令是否从 /dev/zero 无界读取。显式 count= 表示有界
// 读取（如 `count=1`），不再视为资源耗尽。返回命中的片段作为证据。
func ddZeroUnbounded(command string) (string, bool) {
	for _, segment := range shellWrappedSegments(command) {
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		if !strings.EqualFold(baseName(strings.Trim(segment[start], `"'`)), "dd") {
			continue
		}
		zero, bounded := false, false
		for _, token := range segment[start+1:] {
			if strings.EqualFold(token, "if=/dev/zero") {
				zero = true
			}
			if strings.HasPrefix(strings.ToLower(token), "count=") {
				bounded = true
			}
		}
		if zero && !bounded {
			return trimEvidence(strings.Join(segment[start:], " ")), true
		}
	}
	return "", false
}

// unboundedYes 判断命令是否以 yes 作为命令词且输出未被 head 截断。`yes` 单独
// 运行时无限输出，是常见的 CPU/管道刷屏模式。
func unboundedYes(command string) bool {
	if strings.Contains(strings.ToLower(command), "head") {
		return false
	}
	for _, segment := range shellSegments(shellTokens(command)) {
		start := commandStart(segment)
		if start >= 0 && start < len(segment) && segment[start] == "yes" {
			return true
		}
	}
	return false
}
