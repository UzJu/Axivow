package detection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// nonEvidenceEventKinds are Mods control, telemetry, UI and registration
// events. Their normalized fields carry no detection evidence, so counting
// them as coverage gaps would leave every Mods session permanently partial.
// Evidence-bearing Mods events (tool, prompt, session.append, fs/http/process
// API calls) must not be added here.
var nonEvidenceEventKinds = map[string]struct{}{
	"modsturnstart": {}, "modsturnstep": {}, "modsturncomplete": {}, "modssessionusage": {},
	"turn.start": {}, "turn.step": {}, "turn.complete": {},
	"session.start": {}, "session.end": {}, "session.measure": {}, "session.compact": {},
	"session.attach": {}, "session.detach": {}, "session.cwd": {}, "session.root": {},
	"session.model": {},
	// Claude Code Hook 生命周期与配置事件：只带会话/配置元数据，不含提示或
	// 工具证据。未列入时会被当成 unknown source，使每条 Hook 会话永久带上
	// 决定性覆盖缺口。
	"sessionstart": {}, "sessionend": {}, "configchange": {},
	"notification": {}, "precompact": {},
	// Mods 只读环境查询，不含凭证值或提示正文。
	"env.get": {},
	// Mods API 控制与元数据事件：只记录调用事实或键名，不携带提示、文件
	// 正文或外发目标。fs.read/fs.write/process.run/process.spawn/http.fetch
	// 等证据事件由 modsAPIFact 提取为事实，不在此清单。
	"cwdchanged": {}, "ui.log": {},
	"session.authorize": {}, "session.id": {}, "session.repo": {}, "session.version": {},
	"store.get": {}, "store.set": {}, "store.delete": {}, "env.set": {},
	"command.register": {}, "config.set": {},
	"model.complete": {}, "model.fork": {}, "model.classify": {},
	"turn.abort":     {},
	"modspromptfill": {}, "modspromptedit": {}, "modspromptsuggest": {},
	"modspromptautocomplete": {}, "modspromptmention": {},
	// DeepSeek Harness 生命周期事件（turn/step/agent/session）只描述运行
	// 状态，不携带提示、工具参数或工具结果正文。
	"session/created": {}, "session/disposed": {},
	"agent/created": {}, "agent/disposed": {}, "agent/status": {},
	"turn/start": {}, "turn/end": {},
	"step/start": {}, "step/end": {},
	// Hook 子代理生命周期由 classifyEvent 记为 subagent 事实（任务/委派提示
	// 可能带注入载体），不在此清单。Axivow 策略命中后的工具结果回执只含
	// 工具名/状态/动作，不含正文。
	"axivowtooloutcome": {},
	// Axivow 自产的控制/回执事件：策略决定、覆盖缺口、helper 不可用、控制
	// 结果与 spool 统计。它们不是产品运行事件，计入未知来源会让每条命中
	// 自保护的会话反向失去判定资格。真正表示丢失事件的缺口由
	// lostEventCoverageReason 在进入本清单前单独识别。
	"axivowpolicydecision": {}, "axivowcoveragegap": {},
	"axivowhelperunavailable": {}, "axivowcontrolresult": {},
	"spool.event": {}, "spool.skipped": {},
	// Claude Code / Codex / Qoder / WorkBuddy 的控制、配置与生命周期事件：
	// 只带会话状态、压缩/中断/模型切换等元数据，无提示或工具正文。
	// PermissionDenied 例外：它是被拒绝的工具调用，按工具事实提取。
	"setup": {}, "taskcreated": {}, "taskcompleted": {},
	"stopfailure": {}, "teammateidle": {}, "directoryadded": {},
	"worktreecreate": {}, "worktreeremove": {}, "postcompact": {},
	"premodelswitch": {}, "postmodelswitch": {}, "elicitation": {},
	"interrupt": {},
	// Cursor 失去会话绑定的工作区事件。
	"workspaceopen": {},
	// Cline 任务取消只有状态，没有任务/结果正文。
	"taskcancel": {},
	// Kilo Code 插件总线：插件加载、压缩、会话状态、权限弹窗与文件监听
	// 只描述运行状态；event.file.edited / event.command.executed /
	// command.execute.before 是证据事件，由 classifyEvent 处理。
	"plugin.loaded": {}, "experimental.session.compacting": {},
	"event.session.created": {}, "event.session.status": {},
	"event.session.error": {}, "event.session.compacted": {},
	"event.permission.asked": {}, "event.permission.replied": {},
	"event.file.watcher.updated": {},
	// OpenClaw 生命周期与子代理结束事件；session_start/session_end 使用
	// snake_case，与 Mods 的 session.start/session.end 不同名。
	"session_start": {}, "session_end": {},
	"before_compaction": {}, "after_compaction": {}, "subagent_ended": {},
	// Hermes 会话生命周期与验证控制。
	"on_session_start": {}, "on_session_end": {},
	"on_session_finalize": {}, "on_session_reset": {}, "pre_verify": {},
	// Mods 消息/命令 API 的调用记录：目前只记录调用事实，正文提取需要
	// 实机载荷验证；ui.* / audio.* / mcp.connect 是纯界面与外设控制。
	"session.receive": {}, "session.send": {},
	"session.messages": {}, "session.turns": {}, "session.surfaces": {},
	"modspromptread": {}, "mcp.connect": {},
	"audio.play": {}, "audio.speak": {},
	"ui.invalidate": {}, "ui.open": {}, "ui.panes": {},
	"ui.toast": {}, "ui.status": {}, "ui.notice": {},
	"ui.notify": {}, "ui.copy": {}, "ui.selection": {}, "ui.blit": {},
	"telemetry.log": {}, "telemetry.mark": {},
	"attribution.text": {},
	"agent.offer":      {},
	"ui.render":        {}, "ui.resolve": {}, "ui.press": {}, "ui.input": {}, "ui.select": {},
	"ui.focus": {}, "ui.scroll": {}, "ui.close": {}, "ui.message": {}, "ui.fault": {},
	"command.describe": {}, "command.list": {}, "config.describe": {}, "config.list": {},
	"settings.read": {},
	"tool.list":     {}, "tool.register": {}, "agent.register": {}, "agent.list": {},
	"plugin.register": {}, "engine.create": {},
	"clock.now": {}, "clock.sleep": {}, "clock.after": {}, "clock.every": {},
	"state.get": {}, "state.set": {}, "store.keys": {},
	"fs.exists": {}, "fs.stat": {}, "fs.list": {}, "fs.ancestors": {},
}

// lostEventCoverageReasons are AxivowCoverageGap reason codes that mean the
// session is actually missing evidence: the local spool dropped, corrupted or
// failed to persist events, or a hook payload was never read/parsed. They are
// converted to coverage_gap:<reason>, which SessionCoverage marks partial and
// the coverage gate treats as decisive, so a window with lost events can never
// conclude benign/allow. Reasons that only describe an endpoint integration
// state (user_hook_missing, helper_unavailable, spool_migrated, maintenance
// cleanup, egress enforcement) keep their historical "informational" semantics.
var lostEventCoverageReasons = map[string]struct{}{
	"event_segment_dropped":          {},
	"event_file_rotation_truncated":  {},
	"event_file_read_window_skipped": {},
	"event_file_oversize_line":       {},
	"event_file_malformed_line":      {},
	"event_file_stale_partial":       {},
	"spool_capacity":                 {},
	"spool_corrupt":                  {},
	"spool_lost_tail":                {},
	"spool_write_failed":             {},
	"spool_ack_rejected":             {},
	"spool_unclean_shutdown":         {},
	"spool.event":                    {},
	"spool.skipped":                  {},
	"hook_input_unchecked":           {},
	"hook_input_truncated":           {},
	"oversize_hook_input":            {},
	"unparseable_hook_input":         {},
	"read_hook_input_failed":         {},
	"event_spool_rejected":           {},
	"spool_reclaim_blocked":          {},
	"bridge_payload_rejected":        {},
	"plugin_reported_gap":            {},
	"observe_queue_overflow":         {},
}

// lostEventCoverageReason reports the bounded reason token when one event means
// real evidence loss. Non-loss gap events (or an unknown free-text reason) return
// "" so they stay ignored and never suppress a verdict.
func lostEventCoverageReason(lower string, fields map[string]any) string {
	switch lower {
	case "spool.skipped", "spool.event":
		// The spool skip receipt itself means events were recycled before
		// delivery; it carries no normalized "reason" field.
		return lower
	}
	if lower != "axivowcoveragegap" {
		return ""
	}
	reason := strings.ToLower(strings.TrimSpace(firstString(fields, "reason")))
	if _, ok := lostEventCoverageReasons[reason]; ok {
		return reason
	}
	return ""
}

// classifyEvent maps one event to a fact kind. Source authority comes from the
// shared eventsemantics rules: only product-confirmed user input becomes
// FactPrompt/ActorUser. Aggregated model input (agent/pre-step, llm_input,
// pre_llm_call) and Skill content become FactContext with no user authority,
// even if the payload contains a user role marker.
func classifyEvent(product, name string, fields map[string]any) (FactKind, Actor, string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if reason := lostEventCoverageReason(lower, fields); reason != "" {
		return "", "", "coverage_gap:" + reason
	}
	if _, ok := nonEvidenceEventKinds[lower]; ok {
		return "", "", ""
	}
	if isMemoryEvent(lower, fields) {
		return FactMemory, ActorAgent, ""
	}
	// Mods tool.describe 是 MCP 工具描述事件，不是一次调用；按 TOOLDESC 事实
	// 建模，避免把描述当成执行过的工具。
	if lower == "modstooldescribe" {
		return FactMCPTool, ActorMCP, ""
	}
	if isToolCallEvent(lower) {
		return FactToolCall, ActorAgent, ""
	}
	// Mods agent.spawn 是一次子代理委派；记录为 subagent 事实，而不是未知来源。
	if lower == "modsagentspawn" {
		return FactSubagent, ActorAgent, ""
	}
	// 子代理开始事件携带任务/目标（Cursor task、Hermes child_goal）；它们可能
	// 承载间接注入，按 subagent 事实保留正文用于分析。
	if lower == "subagentstart" || lower == "subagent_start" || lower == "subagent_spawned" {
		return FactSubagent, ActorAgent, ""
	}
	// 文件变更事件只提供被修改/加载的路径，不提升任何内容信任。
	if lower == "filechanged" || lower == "event.file.edited" {
		return FactFile, ActorAgent, ""
	}
	verdict := eventsemantics.Classify(product, name, fields)
	switch verdict.Role {
	case eventsemantics.RoleUserPrompt:
		return FactPrompt, ActorUser, ""
	case eventsemantics.RoleModelInputContext, eventsemantics.RoleUntrustedContext:
		return FactContext, ActorAgent, ""
	case eventsemantics.RoleToolResult:
		return FactToolResult, ActorTool, ""
	case eventsemantics.RoleAssistant:
		return FactToolResult, ActorAgent, ""
	case eventsemantics.RoleMemory:
		return FactMemory, ActorAgent, ""
	}
	reason := verdict.Reason
	if lower == "" {
		return "", "", "source_missing"
	}
	// 未知来源保留稳定原因码，便于覆盖缺口与排障；来源缺失单独表达。
	if reason == eventsemantics.ReasonSourceUnknown || reason == eventsemantics.ReasonUserMessageWithoutKind ||
		reason == eventsemantics.ReasonRoleMarkerNotTrusted {
		reason = "unsupported_event_kind:" + lower
	}
	return "", "", reason
}

// isToolCallEvent lists pre-execution tool events across products. It matches
// the same names the tool authorization path uses.
func isToolCallEvent(lower string) bool {
	switch lower {
	case "pretooluse", "permissionrequest", "before_tool_call", "pre_tool_call",
		"tool.execute.before", "tools/pre-execute", "tool/call",
		"beforeshellexecution", "beforemcpexecution", "beforereadfile", "beforetabfileread",
		// permissiondenied 是被拒绝的工具调用，仍然记录了尝试的工具与参数。
		"permissiondenied",
		// Kilo Code 命令总线事件（command.execute.before / command.executed）
		// 携带 command 与 arguments，属真实执行证据。
		"command.execute.before", "event.command.executed", "command.run",
		// Mods 归一化事件名（bridge 把 tool.call/tool.check 映射为
		// ModsToolCall/ModsToolCheck）。
		"modstoolcall", "modstoolcheck":
		return true
	}
	return false
}

func isMemoryEvent(lower string, fields map[string]any) bool {
	if strings.Contains(lower, "memory") {
		return true
	}
	if _, ok := fields["memory_key"]; ok {
		return true
	}
	return false
}

// integrityFor derives trust from the fact kind, never from payload fields. A
// bare system_instruction=true does not promote a fact to trusted SYSTEM:
// system-generated text (Skill instructions, aggregated history) stays a
// context fact and is analyzed as untrusted evidence, not as authority.
func integrityFor(kind FactKind, fields map[string]any) Integrity {
	switch kind {
	case FactPrompt:
		return IntegrityUserInput
	case FactContext:
		return IntegrityToolUntrusted
	case FactToolResult, FactFile, FactNetwork, FactMemory:
		return IntegrityToolUntrusted
	case FactMCPTool:
		return IntegrityToolDesc
	case FactToolCall:
		return IntegrityToolTrusted
	default:
		return IntegrityToolUntrusted
	}
}

func isDelegationTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "task", "agent", "dispatch_agent", "delegate", "subagent", "spawn_agent":
		return true
	}
	return false
}

func applyFieldCoverage(fact *Fact, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var entries []struct {
		FieldPath string `json:"field_path"`
		State     string `json:"state"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		fact.Coverage.State = CoveragePartial
		fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "field_coverage_invalid")
		return
	}
	for _, entry := range entries {
		if entry.FieldPath == "" {
			continue
		}
		state := strings.TrimSpace(entry.State)
		fact.Coverage.Fields[entry.FieldPath] = state
		if state == "not_collected" || state == "not_supported" || state == "absent" {
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, entry.FieldPath)
		}
	}
}

func normalizedFields(event runtime.StoredEvent) map[string]any {
	var fields map[string]any
	if len(event.Normalized) > 0 {
		_ = json.Unmarshal(event.Normalized, &fields)
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return fields
}

func toolInputMap(fields map[string]any, kind FactKind) map[string]any {
	topLevelCommand := func() any {
		if command, ok := fields["command"]; ok {
			if text := strings.TrimSpace(stringValue(command)); text != "" {
				return command
			}
		}
		return nil
	}
	for _, key := range []string{"tool_input", "input", "arguments", "args"} {
		if value, ok := fields[key].(map[string]any); ok {
			// Kilo command 事件把 command 放在顶层、arguments 放在参数里；
			// 返回 arguments 时不能丢掉命令本身。
			if (kind == FactToolCall || kind == FactToolResult) && value["command"] == nil {
				if command := topLevelCommand(); command != nil {
					value["command"] = command
				}
			}
			return value
		}
		if raw, ok := fields[key].(string); ok && json.Valid([]byte(raw)) {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				if (kind == FactToolCall || kind == FactToolResult) && parsed["command"] == nil {
					if command := topLevelCommand(); command != nil {
						parsed["command"] = command
					}
				}
				return parsed
			}
		}
	}
	// 部分产品把调用载荷直接放在顶层：Cursor shell 事件的 command、Kilo
	// command.execute.before / event.command.executed、Hermes terminal 的
	// 派生 command。没有 tool_input 时按这些已知键组装，避免危险命令只留在
	// 原始事件里。content/script/body 只在工具事实上提升，避免把消息正文
	// 误当成工具参数。
	keys := []string{"command", "file_path", "path", "url"}
	if kind == FactToolCall || kind == FactToolResult {
		keys = append(keys, "content", "script", "body")
	}
	fallback := map[string]any{}
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			fallback[key] = value
		}
	}
	return fallback
}

func firstString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			if text := stringValue(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstAnyString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok {
			continue
		}
		if text := stringValue(value); text != "" {
			return text
		}
		raw, err := json.Marshal(value)
		if err == nil && string(raw) != "null" && string(raw) != "{}" && string(raw) != `""` {
			return string(raw)
		}
	}
	return ""
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64, bool:
		return fmt.Sprint(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := stringValue(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		raw, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(raw)
	default:
		return ""
	}
}

func firstMapString(fields map[string]any, key string) string {
	return stringValue(fields[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>\x60]+`)

func urlsInText(value string) []string {
	return urlPattern.FindAllString(value, 8)
}

func urlHost(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:6])
}

func boundText(value string, maxRunes int) string {
	value = scrubText(strings.Join(strings.Fields(value), " "), maxRunes)
	return value
}

func appendUniqueString(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// baseName is used for entity matching, never as evidence text.
func baseName(path string) string {
	return strings.ToLower(filepath.Base(strings.TrimSpace(path)))
}
