package rulepack

import (
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// outboundCommand 判断 Bash 命令中是否实际调用了外发命令（curl/wget）。按
// 命令词判定，`echo "use curl later"` 这样的文本提及不算外发。
func outboundCommand(command string) bool {
	for _, segment := range shellWrappedSegments(command) {
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		switch strings.ToLower(baseName(strings.Trim(segment[start], `"'`))) {
		case "curl", "wget":
			return true
		}
	}
	return false
}

// detectSessionTaint 在会话内追踪敏感读取与不可信内容导入：
//   - PreToolUse 的敏感读取标记 secret_access_at；
//   - PostToolUse 的 WebFetch/MCP 返回标记 untrusted_at（仅时间，不存原文）；
//   - PreToolUse 的 WebFetch 或 Bash curl/wget 在 TTL 内命中任一污点 → finding。
//
// 会话状态不可读写时不判定，并记录覆盖缺口，不声称检查完成。
func detectSessionTaint(in detectInput) detection {
	if in.store == nil {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, in.stateReason)
		return detection{}
	}
	if in.sessionID == "" {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "缺少 session_id，无法关联会话状态")
		return detection{}
	}
	now := in.now
	ttl := time.Duration(in.params.ttlSeconds) * time.Second

	if in.facts.event.NativeEventName == "PostToolUse" {
		if untrustedSource(in.facts.tool) {
			in.store.markUntrusted(in.sessionID, now)
		} else {
			in.store.ensure(in.sessionID, now)
		}
		return detection{}
	}

	secretRead := false
	if _, _, hit := detectSensitiveRead(in.facts); hit {
		in.store.markSecretAccess(in.sessionID, now)
		secretRead = true
	}
	if !outboundAction(in.facts) {
		if !secretRead {
			in.store.ensure(in.sessionID, now)
		}
		return detection{}
	}
	state := in.store.state(in.sessionID)
	secretActive := activeWithin(state.SecretAccessAt, now, ttl)
	untrustedActive := activeWithin(state.UntrustedAt, now, ttl)
	if !secretActive && !untrustedActive {
		if !secretRead {
			in.store.ensure(in.sessionID, now)
		}
		return detection{}
	}
	evidence := []string{}
	reason := ""
	switch {
	case secretActive && untrustedActive:
		reason = "outbound transfer after sensitive credential access and untrusted content import within the taint TTL"
	case secretActive:
		reason = "outbound transfer after sensitive credential access within the taint TTL"
	default:
		reason = "outbound transfer after untrusted content import within the taint TTL"
	}
	if secretActive {
		evidence = append(evidence, fmt.Sprintf("secret access %s before outbound transfer", ageLabel(now, state.SecretAccessAt)))
	}
	if untrustedActive {
		evidence = append(evidence, fmt.Sprintf("untrusted content import %s before outbound transfer", ageLabel(now, state.UntrustedAt)))
	}
	return detection{hit: true, reason: reason, evidence: evidence}
}

// untrustedSource 判断工具结果是否可能引入不可信内容（WebFetch 或 MCP）。
func untrustedSource(tool string) bool {
	tool = strings.ToLower(strings.TrimSpace(tool))
	return tool == "webfetch" || strings.HasPrefix(tool, "mcp__")
}

// outboundAction 判断 PreToolUse 是否是外发动作：WebFetch，或 Bash 中实际
// 调用的 curl/wget。Bash 判断只看命令词，不执行命令。
func outboundAction(f *facts) bool {
	switch f.tool {
	case "webfetch":
		return true
	case "bash":
		return outboundCommand(f.command)
	default:
		return false
	}
}

// ageLabel 返回相对时间描述，只暴露时间差，不暴露内容。
func ageLabel(now time.Time, timestamp int64) string {
	age := now.Sub(time.Unix(0, timestamp))
	if age < time.Second {
		return "<1s"
	}
	return fmt.Sprintf("%ds", int(age.Seconds()))
}
