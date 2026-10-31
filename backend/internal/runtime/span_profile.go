package runtime

import (
	"strings"
	"sync"
)

// SpanProfile 描述一个产品的原生事件名与 Span 配对方式。不同产品的事件名
// 不互译：Cursor 使用官方 camelCase，Claude/Codex 使用 PascalCase。
// Pair*ByNativeID 为 true 时优先用原生 ID 配对，缺失或不匹配时退回事件序
// 并在 Span 属性中标记 unknown；为 false 时保持按事件顺序配对（Claude 现状）。
type SpanProfile struct {
	SessionStart  []string
	SessionEnd    []string
	TurnStart     []string
	TurnEnd       []string
	TurnError     []string
	ToolStart     []string
	ToolEnd       []string
	ToolError     []string
	SubagentStart []string
	SubagentEnd   []string
	SubagentError []string

	PairToolsByNativeID     bool
	PairSubagentsByNativeID bool
}

type spanEventRole int

const (
	spanRoleNone spanEventRole = iota
	spanRoleSessionStart
	spanRoleSessionEnd
	spanRoleTurnStart
	spanRoleTurnEnd
	spanRoleTurnError
	spanRoleToolStart
	spanRoleToolEnd
	spanRoleToolError
	spanRoleSubagentStart
	spanRoleSubagentEnd
	spanRoleSubagentError
)

type compiledSpanProfile struct {
	roles                   map[string]spanEventRole
	pairToolsByNativeID     bool
	pairSubagentsByNativeID bool
}

var (
	spanProfilesMu sync.RWMutex
	spanProfiles   = map[string]compiledSpanProfile{}
)

// RegisterSpanProfile registers or replaces a product's span pairing profile.
// An empty product name is ignored. Registering one product never changes how
// another product's events are paired.
func RegisterSpanProfile(product string, p SpanProfile) {
	product = strings.TrimSpace(product)
	if product == "" {
		return
	}
	compiled := compiledSpanProfile{
		roles:                   make(map[string]spanEventRole),
		pairToolsByNativeID:     p.PairToolsByNativeID,
		pairSubagentsByNativeID: p.PairSubagentsByNativeID,
	}
	add := func(role spanEventRole, events []string) {
		for _, event := range events {
			if event = strings.TrimSpace(event); event != "" {
				compiled.roles[event] = role
			}
		}
	}
	add(spanRoleSessionStart, p.SessionStart)
	add(spanRoleSessionEnd, p.SessionEnd)
	add(spanRoleTurnStart, p.TurnStart)
	add(spanRoleTurnEnd, p.TurnEnd)
	add(spanRoleTurnError, p.TurnError)
	add(spanRoleToolStart, p.ToolStart)
	add(spanRoleToolEnd, p.ToolEnd)
	add(spanRoleToolError, p.ToolError)
	add(spanRoleSubagentStart, p.SubagentStart)
	add(spanRoleSubagentEnd, p.SubagentEnd)
	add(spanRoleSubagentError, p.SubagentError)

	spanProfilesMu.Lock()
	defer spanProfilesMu.Unlock()
	spanProfiles[product] = compiled
}

// spanProfileFor returns the registered profile. Unknown products get an empty
// profile: events are still accepted and persisted, but no event interval is
// inferred. Policy decision spans remain available because they do not depend
// on product event names. This is an explicit degradation, not a fallback to
// another product's pairing rules.
func spanProfileFor(product string) compiledSpanProfile {
	spanProfilesMu.RLock()
	defer spanProfilesMu.RUnlock()
	if p, ok := spanProfiles[strings.TrimSpace(product)]; ok {
		return p
	}
	return compiledSpanProfile{}
}

func init() {
	// Claude Code 保持既有配对：事件名 PascalCase，工具按名称 + 事件序，
	// 子代理按事件序。
	claudeProfile := SpanProfile{
		SessionStart:  []string{"SessionStart"},
		SessionEnd:    []string{"SessionEnd"},
		TurnStart:     []string{"UserPromptSubmit"},
		TurnEnd:       []string{"Stop"},
		TurnError:     []string{"StopFailure"},
		ToolStart:     []string{"PreToolUse"},
		ToolEnd:       []string{"PostToolUse"},
		ToolError:     []string{"PostToolUseFailure"},
		SubagentStart: []string{"SubagentStart"},
		SubagentEnd:   []string{"SubagentStop"},
	}
	RegisterSpanProfile("claude-code", claudeProfile)
	// Codex 只共享同名生命周期事件；保持与旧行为一致的事件序配对，原生 ID
	// 配对由 Codex 专属任务补充。
	RegisterSpanProfile("codex", claudeProfile)
	// Cursor 官方 camelCase 事件：turn 由 beforeSubmitPrompt 开始、stop 结束；
	// 工具按 tool_use_id 配对，子代理按 subagent_id 配对。
	RegisterSpanProfile("cursor", SpanProfile{
		SessionStart:  []string{"sessionStart"},
		SessionEnd:    []string{"sessionEnd"},
		TurnStart:     []string{"beforeSubmitPrompt"},
		TurnEnd:       []string{"stop"},
		ToolStart:     []string{"preToolUse"},
		ToolEnd:       []string{"postToolUse"},
		ToolError:     []string{"postToolUseFailure"},
		SubagentStart: []string{"subagentStart"},
		SubagentEnd:   []string{"subagentStop"},

		PairToolsByNativeID:     true,
		PairSubagentsByNativeID: true,
	})
}

func pairingFor(id string) string {
	if id == "" {
		return spanPairingUnknown
	}
	return spanPairingNativeID
}

// nativeToolID 只读取持久化的原生字段。原生 ID 按契约不进入 normalized
// fields；tool_use_id → tool_call_id 的回退由 Agent adapter 在映射
// NativeToolID 时完成。
func nativeToolID(e StoredEvent) string {
	return strings.TrimSpace(e.NativeToolID)
}

// nativeAgentID 只读取持久化的原生字段，理由同 nativeToolID。
func nativeAgentID(e StoredEvent) string {
	return strings.TrimSpace(e.NativeAgentID)
}
