package runtime

import (
	"encoding/json"
	"sort"
	"time"
)

// Span 是 Session Trace 中一段可解释的执行区间。区间只能由同一 Session
// 内已知的原生事件配对得到：开始/结束事件名、事件时间顺序和事件自带的
// 原生 ID。没有可靠配对的事件不推断因果关系，只标记为未完成。
type Span struct {
	ID         string         `json:"span_id"`
	TraceID    string         `json:"trace_id"`
	SessionID  string         `json:"session_id"`
	ParentID   string         `json:"parent_span_id,omitempty"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	Status     string         `json:"status"`
	StartAt    time.Time      `json:"started_at"`
	EndAt      time.Time      `json:"ended_at,omitzero"`
	Attributes map[string]any `json:"attributes,omitempty"`
	// Incomplete 表示该区间没有等到原生结束事件，EndAt 来自心跳式回退
	// （turn 结束、SessionEnd 或时间线末尾），不代表动作正常完成。
	Incomplete bool `json:"incomplete"`
}

// Span kinds and statuses. Status 只描述配对完整度，不推断安全结论。
const (
	spanKindSession  = "session"
	spanKindTurn     = "turn"
	spanKindTool     = "tool"
	spanKindSubagent = "subagent"
	spanKindPolicy   = "policy"

	spanStatusOK          = "ok"
	spanStatusError       = "error"
	spanStatusInterrupted = "interrupted"
	spanStatusRunning     = "running"
	spanStatusIncomplete  = "incomplete"

	// spanAttrSource 标记关联方式：只按同 Session 的事件时间和原生 ID 配对。
	spanAttrSource = "observed-pair"

	// 工具区间配对方式，写入闭合后 Span 的 pairing 属性。
	spanPairingNativeID = "native_id"
	spanPairingName     = "name"
	// spanPairingAlias 表示区间由别名结束事件（如 Cursor afterShellExecution）
	// 闭合；它和开始事件同属一次原生调用。
	spanPairingAlias = "alias"

	// 子代理区间配对方式，写入闭合后 Span 的 pairing 属性。
	spanPairingAgentID = "native_agent_id"
	spanPairingLIFO    = "lifo"
)

// BuildSpans 从某 Session 已持久化的事件与策略决定构建 Span 列表。
// 事件按 observed_at（同时间按 sequence）排序后顺序配对；策略决定按
// observed_at 合并进同一时间线，生成零长度点 Span。没有可靠 parent 的
// Span 不设置 ParentID，绝不跨 Session 关联。
//
// 保留该函数作为 Claude Code 兼容入口；多产品调用使用 BuildSpansFor。
func BuildSpans(sessionID string, events []StoredEvent, decisions []Decision) []Span {
	return BuildSpansFor(ProfilesFor("claude-code"), SessionEnded, sessionID, events, decisions)
}

// BuildSpansFor 按给定产品的 Trace Profile 构建 Span 列表。事件角色来自
// profiles；不在任何 Profile 中的事件不生成 Span。status 决定时间线末尾
// 仍未闭合的 Span 是运行中（active/resumed）还是未完成。
func BuildSpansFor(profiles []TraceProfile, status SessionStatus, sessionID string, events []StoredEvent, decisions []Decision) []Span {
	// DeepSeek Harness v2 先按 run 独立构建，再合并到逻辑 Session 根；
	// v1 或没有 run 证据的会话保持原解释。
	if harnessV2Evidence(profiles, events) {
		return buildHarnessV2Spans(profiles, status, sessionID, events, decisions)
	}
	profiles = harnessProfilesMatching(profiles, events)
	b := &spanBuilder{
		sessionID:        sessionID,
		profiles:         profiles,
		primaryProfileID: IntervalProfileID(profiles, events),
		status:           status,
		spans:            make([]Span, 0, len(events)+len(decisions)),
		session:          -1,
		turn:             -1,
		byEventID:        make(map[string]int),
	}

	evs := append([]StoredEvent(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool {
		if !evs[i].ObservedAt.Equal(evs[j].ObservedAt) {
			return evs[i].ObservedAt.Before(evs[j].ObservedAt)
		}
		return evs[i].Sequence < evs[j].Sequence
	})
	decs := append([]Decision(nil), decisions...)
	sort.SliceStable(decs, func(i, j int) bool {
		return decs[i].ObservedAt.Before(decs[j].ObservedAt)
	})

	// 同一时间戳的事件先于决定处理：决定由事件评估产生，事件是已知锚点。
	ei, di := 0, 0
	for ei < len(evs) || di < len(decs) {
		takeEvent := ei < len(evs) && (di >= len(decs) || !decs[di].ObservedAt.Before(evs[ei].ObservedAt))
		if takeEvent {
			b.observe(evs[ei])
			ei++
			continue
		}
		b.policy(decs[di])
		di++
	}

	b.finalize()
	return b.spans
}

type spanBuilder struct {
	sessionID string
	// idPrefix 是 Span ID 的作用域前缀；run 分组构建时包含 run 身份，
	// 避免不同 run 的同名事件聚合到同一节点。
	idPrefix         string
	profiles         []TraceProfile
	primaryProfileID string
	status           SessionStatus
	spans            []Span
	session          int // 当前开放 session Span 下标，-1 表示无
	turn             int // 当前开放 turn Span 下标，-1 表示无
	tools            []int
	subagents        []openSubagent
	lastAt           time.Time
	byEventID        map[string]int // 起始 event_id -> span 下标，仅事件 Span
}

// spanID 生成 Span 标识。idPrefix 为空时退回 Session 作用域。
func (b *spanBuilder) spanID(kind, eventID string) string {
	prefix := b.idPrefix
	if prefix == "" {
		prefix = b.sessionID
	}
	return prefix + ":" + kind + ":" + eventID
}

// openSubagent 记录一个尚未闭合的子代理区间。agentID 是该产品原生 agent_id；
// 结束事件带同一 ID 时优先按 ID 配对，缺失时回退 LIFO。
type openSubagent struct {
	idx     int
	agentID string
}

// open 追加一个尚未闭合的 Span，初始状态为 incomplete；只有匹配到原生
// 结束事件时才改为 ok/error/interrupted。
func (b *spanBuilder) open(eventID, kind, name string, at time.Time, parent int, attrs map[string]any) int {
	s := Span{
		ID:         b.spanID(kind, eventID),
		TraceID:    b.sessionID,
		SessionID:  b.sessionID,
		Name:       name,
		Kind:       kind,
		Status:     spanStatusIncomplete,
		StartAt:    at,
		Attributes: attrs,
		Incomplete: true,
	}
	if parent >= 0 && parent < len(b.spans) {
		s.ParentID = b.spans[parent].ID
	}
	b.spans = append(b.spans, s)
	idx := len(b.spans) - 1
	if eventID != "" {
		b.byEventID[eventID] = idx
	}
	return idx
}

// closeAt 闭合 Span。首个闭合结果生效，重复闭合不会覆盖。fallback 为 true
// 表示没有原生结束事件，保持 incomplete 并记录回退时间。
func (b *spanBuilder) closeAt(idx int, at time.Time, status string, fallback bool) {
	if idx < 0 || idx >= len(b.spans) {
		return
	}
	s := &b.spans[idx]
	if !s.EndAt.IsZero() {
		return
	}
	s.EndAt = at
	if fallback {
		s.Status = spanStatusIncomplete
		s.Incomplete = true
		return
	}
	s.Status = status
	s.Incomplete = false
}

// observe 按 ProfileEvent.Role 分派事件，不依赖具体产品的原生事件名。
// 未知事件、point 事件与 decision 事件不生成 Span。
func (b *spanBuilder) observe(e StoredEvent) {
	b.lastAt = e.ObservedAt
	profile, event, ok := LookupEvent(b.profiles, e.NativeEventName)
	if !ok {
		return
	}
	// A session may contain several event families (Claude Hooks + Mods). Only
	// the dominant family may open/close intervals; the others stay points and
	// are rendered alongside the graph instead of creating a second tree.
	if profile.ID != b.primaryProfileID {
		switch event.Role {
		case RoleSessionStart, RoleSessionEnd, RoleTurnStart, RoleTurnEnd,
			RoleToolStart, RoleToolEnd, RoleSubagentStart, RoleSubagentEnd:
			return
		}
	}
	switch event.Role {
	case RoleSessionStart:
		// 同一 Session 上再次出现 session_start 视为旧区间缺失结束事件。
		if b.session >= 0 {
			b.closeOpenTools(e.ObservedAt)
			b.closeOpenSubagents(e.ObservedAt)
			b.closeAt(b.session, e.ObservedAt, "", true)
		}
		b.session = b.open(e.EventID, spanKindSession, spanKindSession, e.ObservedAt, -1, baseAttrs(e))
	case RoleSessionEnd:
		b.closeTurn(e.ObservedAt, "", true)
		if b.session >= 0 {
			b.closeAt(b.session, e.ObservedAt, spanStatusOK, false)
			b.session = -1
		}
	case RoleTurnStart:
		// 新 turn 开始意味着上一个 turn 没有等到结束事件。
		b.closeTurn(e.ObservedAt, "", true)
		b.turn = b.open(e.EventID, spanKindTurn, spanKindTurn, e.ObservedAt, b.session, baseAttrs(e))
	case RoleTurnEnd:
		b.closeTurn(e.ObservedAt, endStatusSpan(event.EndStatus), false)
	case RoleToolStart:
		if event.AliasOf != "" {
			// 别名事件（Cursor beforeShellExecution 等）与通用 preToolUse 是
			// 同一次调用：已有通用区间时只登记来源，不另开区间。
			if idx := b.openToolByAttr("native_event_name", event.AliasOf); idx >= 0 {
				b.markAliasSpan(idx, e.EventID, event.PairWith)
				return
			}
		} else if idx := b.openToolByAttr("alias_of", event.Name); idx >= 0 && b.spans[idx].Attributes["primary_event_id"] == nil {
			// 别名先到：把它提升为通用调用的区间，后续通用结束事件按原生 ID
			// 闭合同一区间。
			b.adoptPrimaryStart(idx, e)
			return
		}
		attrs := baseAttrs(e)
		name := spanKindTool
		if tool := normalizedToolName(e); tool != "" {
			name = spanKindTool + ":" + tool
			attrs["tool_name"] = tool
		} else if event.ToolName != "" {
			// 别名事件载荷没有 tool_name；Profile 声明的动作名只作展示。
			name = spanKindTool + ":" + event.ToolName
			attrs["tool_name"] = event.ToolName
		}
		if event.AliasOf != "" {
			attrs["alias_of"] = event.AliasOf
			if event.PairWith != "" {
				attrs["alias_end"] = event.PairWith
			}
		}
		if e.NativeToolID != "" {
			attrs["native_tool_id"] = e.NativeToolID
		}
		parent := b.turn
		if parent < 0 {
			parent = b.session
		}
		b.tools = append(b.tools, b.open(e.EventID, spanKindTool, name, e.ObservedAt, parent, attrs))
	case RoleToolEnd:
		if event.AliasOf != "" {
			// 别名结束事件只闭合由对应别名开始事件打开的区间；通用区间由
			// postToolUse 闭合，重复结束不再生成第二个区间。
			if idx := b.openToolByAttr("alias_end", e.NativeEventName); idx >= 0 {
				b.closeToolByIndex(idx, e.ObservedAt, toolEndStatus(e, endStatusSpan(event.EndStatus)), spanPairingAlias)
			}
			return
		}
		b.closeTool(e, toolSpanName(e), e.ObservedAt, toolEndStatus(e, endStatusSpan(event.EndStatus)))
	case RoleSubagentStart:
		attrs := baseAttrs(e)
		if e.NativeAgentID != "" {
			attrs["native_agent_id"] = e.NativeAgentID
		}
		parent := b.turn
		if parent < 0 {
			parent = b.session
		}
		idx := b.open(e.EventID, spanKindSubagent, spanKindSubagent, e.ObservedAt, parent, attrs)
		b.subagents = append(b.subagents, openSubagent{idx: idx, agentID: e.NativeAgentID})
	case RoleSubagentEnd:
		b.closeSubagent(e, endStatusSpan(event.EndStatus), e.ObservedAt)
	case RoleDecision, RolePoint:
		// decision 事件已由 decisions 生成 policy Span，避免重复；point
		// 事件不构成区间。
	}
}

// endStatusSpan 把 ProfileEvent.EndStatus 映射为 Span 状态；未声明时按 ok。
func endStatusSpan(endStatus string) string {
	switch endStatus {
	case "error":
		return spanStatusError
	case "interrupted":
		return spanStatusInterrupted
	default:
		return spanStatusOK
	}
}

// policy 为每条策略决定生成零长度点 Span。parent 优先指向决定关联的
// 原生事件 Span（已知 event_id），否则指向该时刻开放的 turn/session。
func (b *spanBuilder) policy(d Decision) {
	attrs := map[string]any{
		"event_id": d.EventID,
		"action":   d.Action,
		"source":   spanAttrSource,
	}
	setAttr(attrs, "rule_id", d.RuleID)
	setAttr(attrs, "control_point", d.ControlPoint)
	setAttr(attrs, "execution_status", d.ExecutionStatus)

	parent := -1
	if idx, ok := b.byEventID[d.EventID]; ok {
		parent = idx
	} else if b.turn >= 0 {
		parent = b.turn
	} else {
		parent = b.session
	}
	span := Span{
		ID:         b.spanID(spanKindPolicy, d.EventID),
		TraceID:    b.sessionID,
		SessionID:  b.sessionID,
		Name:       spanKindPolicy + ":" + d.Action,
		Kind:       spanKindPolicy,
		Status:     spanStatusOK,
		StartAt:    d.ObservedAt,
		EndAt:      d.ObservedAt,
		Attributes: attrs,
	}
	if parent >= 0 && parent < len(b.spans) {
		span.ParentID = b.spans[parent].ID
	}
	b.spans = append(b.spans, span)
}

// closeTurn 结束当前 turn，并回退闭合仍未结束的工具与子代理区间。
func (b *spanBuilder) closeTurn(at time.Time, status string, fallback bool) {
	b.closeOpenTools(at)
	b.closeOpenSubagents(at)
	if b.turn >= 0 {
		b.closeAt(b.turn, at, status, fallback)
		b.turn = -1
	}
}

// openToolByAttr returns the newest open tool span whose attribute equals
// value. Alias events use it to find the generic call of the same invocation.
func (b *spanBuilder) openToolByAttr(key, value string) int {
	for i := len(b.tools) - 1; i >= 0; i-- {
		idx := b.tools[i]
		if attr, _ := b.spans[idx].Attributes[key].(string); attr == value {
			return idx
		}
	}
	return -1
}

// markAliasSpan records an alias start event on the generic call's span and
// remembers its end event, so a missing generic end can still close the
// interval without opening a second span.
func (b *spanBuilder) markAliasSpan(idx int, eventID, endName string) {
	if idx < 0 || idx >= len(b.spans) {
		return
	}
	s := &b.spans[idx]
	if s.Attributes == nil {
		s.Attributes = make(map[string]any)
	}
	if eventID != "" {
		ids, _ := s.Attributes["alias_event_ids"].([]string)
		s.Attributes["alias_event_ids"] = append(ids, eventID)
	}
	if endName != "" {
		if _, exists := s.Attributes["alias_end"]; !exists {
			s.Attributes["alias_end"] = endName
		}
	}
}

// adoptPrimaryStart attaches the generic start event to a span that was opened
// by its alias first, so later ends pair by native id instead of by name.
func (b *spanBuilder) adoptPrimaryStart(idx int, e StoredEvent) {
	if idx < 0 || idx >= len(b.spans) {
		return
	}
	s := &b.spans[idx]
	if s.Attributes == nil {
		s.Attributes = make(map[string]any)
	}
	s.Attributes["primary_event_id"] = e.EventID
	if e.NativeToolID != "" {
		s.Attributes["native_tool_id"] = e.NativeToolID
	}
	if tool := normalizedToolName(e); tool != "" {
		s.Name = spanKindTool + ":" + tool
		s.Attributes["tool_name"] = tool
	}
}

// closeToolByIndex closes tools[pos] by span index and records how it paired.
func (b *spanBuilder) closeToolByIndex(idx int, at time.Time, status, pairing string) {
	for pos, toolIdx := range b.tools {
		if toolIdx != idx {
			continue
		}
		b.closeToolAt(pos, idx, at, status, pairing)
		return
	}
}

// closeTool 关闭一个开放工具区间。结束事件带原生工具 ID 时优先按 ID
// 精确配对；否则按同名 LIFO 配对。没有匹配区间时不推断配对。
func (b *spanBuilder) closeTool(e StoredEvent, name string, at time.Time, status string) {
	if id := e.NativeToolID; id != "" {
		for i := len(b.tools) - 1; i >= 0; i-- {
			idx := b.tools[i]
			if b.toolNativeID(idx) != id {
				continue
			}
			b.closeToolAt(i, idx, at, status, spanPairingNativeID)
			return
		}
		// Harness 提供了原生 ID 却找不到同 run 的区间时，不得退回去闭合
		// 另一个 ID 的同名工具。其他产品保持历史 name_lifo 语义。
		if strictToolPairing(e) {
			return
		}
	}
	for i := len(b.tools) - 1; i >= 0; i-- {
		idx := b.tools[i]
		if b.spans[idx].Name != name {
			continue
		}
		// 严格产品只在“两端都没有 ID”时允许同名回退：起点带 ID 而结果
		// 缺失 ID 时不能闭合同名的另一个调用。
		if strictToolPairing(e) && b.toolNativeID(idx) != "" {
			continue
		}
		b.closeToolAt(i, idx, at, status, spanPairingName)
		return
	}
}

// strictToolPairing 只对 Harness 启用严格配对：提供了 ID 就必须按 ID 配对，
// 找不到时保持未闭合，而不是闭合同名但不同 ID 的区间。
func strictToolPairing(e StoredEvent) bool {
	return e.AgentProduct == "deepseek-harness"
}

func (b *spanBuilder) toolNativeID(idx int) string {
	if idx < 0 || idx >= len(b.spans) {
		return ""
	}
	id, _ := b.spans[idx].Attributes["native_tool_id"].(string)
	return id
}

// closeToolAt 闭合 tools[pos] 指向的 Span 并记录配对方式。
func (b *spanBuilder) closeToolAt(pos, idx int, at time.Time, status, pairing string) {
	b.closeAt(idx, at, status, false)
	if idx >= 0 && idx < len(b.spans) {
		if b.spans[idx].Attributes == nil {
			b.spans[idx].Attributes = make(map[string]any)
		}
		b.spans[idx].Attributes["pairing"] = pairing
	}
	b.tools = append(b.tools[:pos], b.tools[pos+1:]...)
}

// closeSubagent 闭合一个开放的子代理区间。结束事件带原生 agent_id 时优先
// 按 ID 精确配对：并发子代理（Codex SubagentStart/SubagentStop）可能乱序
// 结束，只用 LIFO 会把结束事件挂到错误的区间上。没有可匹配的 ID 时才回退
// 到最近打开的子代理。
func (b *spanBuilder) closeSubagent(e StoredEvent, status string, at time.Time) {
	if id := e.NativeAgentID; id != "" {
		for i := len(b.subagents) - 1; i >= 0; i-- {
			if b.subagents[i].agentID != id {
				continue
			}
			b.closeSubagentAt(i, at, status, spanPairingAgentID)
			return
		}
	}
	if n := len(b.subagents); n > 0 {
		b.closeSubagentAt(n-1, at, status, spanPairingLIFO)
	}
}

// closeSubagentAt 闭合 subagents[pos] 指向的 Span 并记录配对方式。
func (b *spanBuilder) closeSubagentAt(pos int, at time.Time, status, pairing string) {
	ref := b.subagents[pos]
	b.closeAt(ref.idx, at, status, false)
	if ref.idx >= 0 && ref.idx < len(b.spans) {
		if b.spans[ref.idx].Attributes == nil {
			b.spans[ref.idx].Attributes = make(map[string]any)
		}
		b.spans[ref.idx].Attributes["pairing"] = pairing
	}
	b.subagents = append(b.subagents[:pos], b.subagents[pos+1:]...)
}

func (b *spanBuilder) closeOpenTools(at time.Time) {
	for _, idx := range b.tools {
		b.closeAt(idx, at, "", true)
	}
	b.tools = b.tools[:0]
}

func (b *spanBuilder) closeOpenSubagents(at time.Time) {
	for _, ref := range b.subagents {
		b.closeAt(ref.idx, at, "", true)
	}
	b.subagents = b.subagents[:0]
}

// finalize 将时间线末尾仍未闭合的 Span 截至最后一个事件时间。会话仍在
// active/resumed 时标记 running；否则标记 incomplete，避免把缺失结束
// 事件误报为正常完成。
func (b *spanBuilder) finalize() {
	active := b.status == SessionActive || b.status == SessionResumed
	for i := range b.spans {
		if !b.spans[i].EndAt.IsZero() {
			continue
		}
		at := b.lastAt
		if at.IsZero() {
			at = b.spans[i].StartAt
		}
		b.spans[i].EndAt = at
		if active {
			b.spans[i].Status = spanStatusRunning
			b.spans[i].Incomplete = false
			continue
		}
		b.spans[i].Status = spanStatusIncomplete
		b.spans[i].Incomplete = true
	}
	sort.SliceStable(b.spans, func(i, j int) bool {
		if !b.spans[i].StartAt.Equal(b.spans[j].StartAt) {
			return b.spans[i].StartAt.Before(b.spans[j].StartAt)
		}
		return b.spans[i].ID < b.spans[j].ID
	})
}

// baseAttrs 只保留非敏感的结构化关联字段，不放 prompt/tool_input 原文。
func baseAttrs(e StoredEvent) map[string]any {
	attrs := map[string]any{
		"event_id":          e.EventID,
		"native_event_name": e.NativeEventName,
		"source":            spanAttrSource,
	}
	setAttr(attrs, "agent_product", e.AgentProduct)
	setAttr(attrs, "surface", e.Surface)
	return attrs
}

func setAttr(attrs map[string]any, key, value string) {
	if value != "" {
		attrs[key] = value
	}
}

// normalizedToolName 从标准化字段中读取 tool_name；解析失败或缺失时返回空。
func normalizedToolName(e StoredEvent) string {
	if len(e.Normalized) == 0 {
		return ""
	}
	var fields struct {
		ToolName string `json:"tool_name"`
	}
	if err := json.Unmarshal(e.Normalized, &fields); err != nil {
		return ""
	}
	return fields.ToolName
}

func toolSpanName(e StoredEvent) string {
	if tool := normalizedToolName(e); tool != "" {
		return spanKindTool + ":" + tool
	}
	return spanKindTool
}
