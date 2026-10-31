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

	spanStatusOK         = "ok"
	spanStatusError      = "error"
	spanStatusIncomplete = "incomplete"

	// spanAttrSource 标记关联方式：只按同 Session 的事件时间和原生 ID 配对。
	spanAttrSource = "observed-pair"
	// 原生 ID 配对结果。unknown 表示该次配对依赖事件顺序，原生 ID 缺失或
	// 未能匹配，不能声称是可靠的 ID 关联。
	spanAttrPairing       = "pairing"
	spanPairingNativeID   = "native-id"
	spanPairingUnknown    = "unknown"
	spanAttrNativeAgentID = "native_agent_id"
	spanAttrNativeToolID  = "native_tool_id"
)

// BuildSpans 从某 Session 已持久化的事件与策略决定构建 Span 列表。
// 事件按 observed_at（同时间按 sequence）排序后按产品 profile 配对；策略
// 决定按 observed_at 合并进同一时间线，生成零长度点 Span。没有可靠 parent
// 的 Span 不设置 ParentID，绝不跨 Session 关联。未知产品使用空 profile，
// 只保留策略点 Span。
func BuildSpans(product, sessionID string, events []StoredEvent, decisions []Decision) []Span {
	b := &spanBuilder{
		sessionID:    sessionID,
		profile:      spanProfileFor(product),
		spans:        make([]Span, 0, len(events)+len(decisions)),
		session:      -1,
		turn:         -1,
		toolByID:     make(map[string]int),
		subagentByID: make(map[string]int),
		byEventID:    make(map[string]int),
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
	sessionID    string
	profile      compiledSpanProfile
	spans        []Span
	session      int // 当前开放 session Span 下标，-1 表示无
	turn         int // 当前开放 turn Span 下标，-1 表示无
	tools        []int
	toolByID     map[string]int
	subagents    []int
	subagentByID map[string]int
	lastAt       time.Time
	byEventID    map[string]int // 起始 event_id -> span 下标，仅事件 Span
}

// open 追加一个尚未闭合的 Span，初始状态为 incomplete；只有匹配到原生
// 结束事件时才改为 ok/error。
func (b *spanBuilder) open(eventID, kind, name string, at time.Time, parent int, attrs map[string]any) int {
	s := Span{
		ID:         b.sessionID + ":" + kind + ":" + eventID,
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

func (b *spanBuilder) observe(e StoredEvent) {
	b.lastAt = e.ObservedAt
	switch b.profile.roles[e.NativeEventName] {
	case spanRoleSessionStart:
		// 同一 Session 上再次出现 SessionStart 视为旧区间缺失结束事件。
		if b.session >= 0 {
			b.closeOpenTools(e.ObservedAt)
			b.closeOpenSubagents(e.ObservedAt)
			b.closeAt(b.session, e.ObservedAt, "", true)
		}
		b.session = b.open(e.EventID, spanKindSession, spanKindSession, e.ObservedAt, -1, baseAttrs(e))
	case spanRoleSessionEnd:
		b.closeTurn(e.ObservedAt, "", true)
		if b.session >= 0 {
			b.closeAt(b.session, e.ObservedAt, spanStatusOK, false)
			b.session = -1
		}
	case spanRoleTurnStart:
		// 新 turn 开始意味着上一个 turn 没有等到结束事件。
		b.closeTurn(e.ObservedAt, "", true)
		b.turn = b.open(e.EventID, spanKindTurn, spanKindTurn, e.ObservedAt, b.session, baseAttrs(e))
	case spanRoleTurnEnd, spanRoleTurnError:
		status := spanStatusOK
		if b.profile.roles[e.NativeEventName] == spanRoleTurnError || eventReportsError(e) {
			status = spanStatusError
		}
		b.closeTurn(e.ObservedAt, status, false)
	case spanRoleToolStart:
		attrs := baseAttrs(e)
		name := spanKindTool
		if tool := normalizedToolName(e); tool != "" {
			name = spanKindTool + ":" + tool
			attrs["tool_name"] = tool
		}
		var id string
		if b.profile.pairToolsByNativeID {
			id = nativeToolID(e)
			attrs[spanAttrPairing] = pairingFor(id)
			setAttr(attrs, spanAttrNativeToolID, id)
		}
		parent := b.turn
		if parent < 0 {
			parent = b.session
		}
		idx := b.open(e.EventID, spanKindTool, name, e.ObservedAt, parent, attrs)
		b.tools = append(b.tools, idx)
		if id != "" {
			b.toolByID[id] = idx
		}
	case spanRoleToolEnd, spanRoleToolError:
		status := spanStatusOK
		if b.profile.roles[e.NativeEventName] == spanRoleToolError {
			status = spanStatusError
		}
		b.closeTool(e, status)
	case spanRoleSubagentStart:
		attrs := baseAttrs(e)
		var id string
		if b.profile.pairSubagentsByNativeID {
			id = nativeAgentID(e)
			attrs[spanAttrPairing] = pairingFor(id)
			setAttr(attrs, spanAttrNativeAgentID, id)
		}
		parent := b.turn
		if parent < 0 {
			parent = b.session
		}
		idx := b.open(e.EventID, spanKindSubagent, spanKindSubagent, e.ObservedAt, parent, attrs)
		b.subagents = append(b.subagents, idx)
		if id != "" {
			b.subagentByID[id] = idx
		}
	case spanRoleSubagentEnd, spanRoleSubagentError:
		status := spanStatusOK
		// Cursor subagentStop 携带 status=completed/error/aborted；明确 error
		// 时把子代理区间标为 error。
		if b.profile.roles[e.NativeEventName] == spanRoleSubagentError || eventReportsError(e) {
			status = spanStatusError
		}
		b.closeSubagent(e, status)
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
		ID:         b.sessionID + ":" + spanKindPolicy + ":" + d.EventID,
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

// closeTool 关闭匹配的工具区间。产品启用原生 ID 配对时先按 NativeToolID
// 精确匹配；ID 缺失或未命中时退回“最近一个同名开放区间”，并把配对标记为
// unknown（不能把事件序推断伪装成可靠的 ID 关联）。
func (b *spanBuilder) closeTool(e StoredEvent, status string) {
	name := toolSpanName(e)
	var id string
	if b.profile.pairToolsByNativeID {
		id = nativeToolID(e)
		if id != "" {
			if idx, ok := b.toolByID[id]; ok {
				b.closeAt(idx, e.ObservedAt, status, false)
				delete(b.toolByID, id)
				b.removeTool(idx)
				return
			}
		}
	}
	for i := len(b.tools) - 1; i >= 0; i-- {
		idx := b.tools[i]
		if b.spans[idx].Name != name {
			continue
		}
		b.closeAt(idx, e.ObservedAt, status, false)
		if b.profile.pairToolsByNativeID {
			b.spans[idx].Attributes[spanAttrPairing] = spanPairingUnknown
		}
		b.forgetToolID(idx)
		b.tools = append(b.tools[:i], b.tools[i+1:]...)
		return
	}
}

func (b *spanBuilder) removeTool(idx int) {
	for i, open := range b.tools {
		if open == idx {
			b.tools = append(b.tools[:i], b.tools[i+1:]...)
			return
		}
	}
}

func (b *spanBuilder) forgetToolID(idx int) {
	for id, open := range b.toolByID {
		if open == idx {
			delete(b.toolByID, id)
			return
		}
	}
}

// closeSubagent 与 closeTool 对称：启用原生 ID 时按 NativeAgentID 精确匹配，
// 否则退回事件序。Cursor 的 subagentStop 官方不提供 subagent_id，因此该事件
// 总是走事件序回退并标记 unknown。
func (b *spanBuilder) closeSubagent(e StoredEvent, status string) {
	var id string
	if b.profile.pairSubagentsByNativeID {
		id = nativeAgentID(e)
		if id != "" {
			if idx, ok := b.subagentByID[id]; ok {
				b.closeAt(idx, e.ObservedAt, status, false)
				delete(b.subagentByID, id)
				b.removeSubagent(idx)
				return
			}
		}
	}
	if n := len(b.subagents); n > 0 {
		idx := b.subagents[n-1]
		b.subagents = b.subagents[:n-1]
		b.closeAt(idx, e.ObservedAt, status, false)
		if b.profile.pairSubagentsByNativeID {
			if b.spans[idx].Attributes == nil {
				b.spans[idx].Attributes = map[string]any{}
			}
			b.spans[idx].Attributes[spanAttrPairing] = spanPairingUnknown
		}
		b.forgetSubagentID(idx)
	}
}

func (b *spanBuilder) removeSubagent(idx int) {
	for i, open := range b.subagents {
		if open == idx {
			b.subagents = append(b.subagents[:i], b.subagents[i+1:]...)
			return
		}
	}
}

func (b *spanBuilder) forgetSubagentID(idx int) {
	for id, open := range b.subagentByID {
		if open == idx {
			delete(b.subagentByID, id)
			return
		}
	}
}

func (b *spanBuilder) closeOpenTools(at time.Time) {
	for _, idx := range b.tools {
		b.closeAt(idx, at, "", true)
	}
	b.tools = b.tools[:0]
	b.toolByID = make(map[string]int)
}

func (b *spanBuilder) closeOpenSubagents(at time.Time) {
	for _, idx := range b.subagents {
		b.closeAt(idx, at, "", true)
	}
	b.subagents = b.subagents[:0]
	b.subagentByID = make(map[string]int)
}

// finalize 将时间线末尾仍未闭合的 Span 截至最后一个事件时间，保持
// incomplete，避免把缺失结束事件误报为正常完成。
func (b *spanBuilder) finalize() {
	for i := range b.spans {
		if !b.spans[i].EndAt.IsZero() {
			continue
		}
		at := b.lastAt
		if at.IsZero() {
			at = b.spans[i].StartAt
		}
		b.spans[i].EndAt = at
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
	return map[string]any{
		"event_id":          e.EventID,
		"native_event_name": e.NativeEventName,
		"source":            spanAttrSource,
	}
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

// eventReportsError 读取产品标准化字段中的结束状态，仅把明确的 error 映射为
// error；缺失或未知状态不推断失败。
func eventReportsError(e StoredEvent) bool {
	if len(e.Normalized) == 0 {
		return false
	}
	var fields struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(e.Normalized, &fields); err != nil {
		return false
	}
	return fields.Status == "error"
}
