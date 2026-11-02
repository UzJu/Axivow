package runtime

import (
	"encoding/json"
	"sort"
	"time"
)

// Harness v2 的 Span 构建：先按 run 分组独立配对，再合并到一个逻辑 Session
// 根。run 分组节点复用 kind=session，用 Attributes.scope 区分，不新增 wire
// kind；逻辑根为 scope=session。其他产品不进入本文件。

const (
	spanScopeRun     = "run"
	spanScopeSession = "session"
	spanAttrScope    = "scope"
	spanAttrRunID    = "session_run_id"
)

func isHarnessProfiles(profiles []TraceProfile) bool {
	for _, profile := range profiles {
		return profile.AgentProduct == "deepseek-harness"
	}
	return false
}

// harnessV2Evidence 只在确实存在 v2 身份时启用按 run 构建，避免把 v1 历史
// 会话解释成多个 run。
func harnessV2Evidence(profiles []TraceProfile, events []StoredEvent) bool {
	if !isHarnessProfiles(profiles) {
		return false
	}
	for _, event := range events {
		if event.SessionRunID != "" || event.NativeSchemaVersion == "v2" {
			return true
		}
		switch event.NativeEventName {
		case HarnessAgentCreated, HarnessAgentDisposed, HarnessSessionDisposed:
			return true
		}
	}
	return false
}

// harnessProfilesMatching 选择与数据版本一致的 Profile：有 v2 证据时只用 v2
// Profile，否则只用 v1，避免同一会话出现两套开始解释。
func harnessProfilesMatching(profiles []TraceProfile, events []StoredEvent) []TraceProfile {
	if !isHarnessProfiles(profiles) {
		return profiles
	}
	wantV2 := harnessV2Evidence(profiles, events)
	for _, profile := range profiles {
		if (profile.ProfileVersion == "v2") == wantV2 {
			return []TraceProfile{profile}
		}
	}
	return profiles
}

func harnessProfilesV2(profiles []TraceProfile) []TraceProfile {
	for _, profile := range profiles {
		if profile.ProfileVersion == "v2" {
			return []TraceProfile{profile}
		}
	}
	return harnessProfilesMatching(profiles, nil)
}

func harnessProfilesV1(profiles []TraceProfile) []TraceProfile {
	for _, profile := range profiles {
		if profile.ProfileVersion == "v1" {
			return []TraceProfile{profile}
		}
	}
	return profiles
}

// sourceSeqOf 读取标准化字段里的 source_seq；缺失返回 0。
func sourceSeqOf(event StoredEvent) int64 {
	if len(event.Normalized) == 0 {
		return 0
	}
	var fields struct {
		SourceSeq json.Number `json:"source_seq"`
	}
	if err := json.Unmarshal(event.Normalized, &fields); err != nil || fields.SourceSeq == "" {
		return 0
	}
	value, err := fields.SourceSeq.Int64()
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func buildHarnessV2Spans(profiles []TraceProfile, status SessionStatus, sessionID string, events []StoredEvent, decisions []Decision) []Span {
	v2Profiles := harnessProfilesV2(profiles)
	groups := map[string][]StoredEvent{}
	var order []string
	var legacyEvents []StoredEvent
	for _, event := range events {
		if event.SessionRunID == "" {
			// 旧 v1 记录没有 run：仍按旧方式配对并标低置信度，不能因为
			// 同会话出现 v2 事件就整段消失。
			legacyEvents = append(legacyEvents, event)
			continue
		}
		if _, ok := groups[event.SessionRunID]; !ok {
			order = append(order, event.SessionRunID)
		}
		groups[event.SessionRunID] = append(groups[event.SessionRunID], event)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return firstObservedAt(groups[order[i]]).Before(firstObservedAt(groups[order[j]]))
	})

	spans := make([]Span, 0, len(events)+len(decisions)+len(order)+1)
	runSessionIDs := make([]string, 0, len(order))
	for _, runID := range order {
		runEvents := append([]StoredEvent(nil), groups[runID]...)
		sort.SliceStable(runEvents, func(i, j int) bool {
			left, right := sourceSeqOf(runEvents[i]), sourceSeqOf(runEvents[j])
			if left > 0 && right > 0 && left != right {
				return left < right
			}
			if !runEvents[i].ObservedAt.Equal(runEvents[j].ObservedAt) {
				return runEvents[i].ObservedAt.Before(runEvents[j].ObservedAt)
			}
			return runEvents[i].Sequence < runEvents[j].Sequence
		})
		primary := IntervalProfileID(v2Profiles, runEvents)
		if primary == "" && len(v2Profiles) > 0 {
			// 缺 agent/created 的 partial run 没有任何开始事件可打分：
			// 仍然允许该 run 的唯一 Profile 打开 turn/tool 区间。
			primary = v2Profiles[0].ID
		}
		b := &spanBuilder{
			sessionID:        sessionID,
			idPrefix:         sessionID + ":run:" + runID,
			profiles:         v2Profiles,
			primaryProfileID: primary,
			status:           harnessRunStatus(runEvents, status),
			spans:            make([]Span, 0, len(runEvents)),
			session:          -1,
			turn:             -1,
			byEventID:        make(map[string]int),
		}
		for _, event := range runEvents {
			b.observe(event)
		}
		// agent/disposed 会把 b.session 置回 -1，因此不能只看当前开放指针：
		// 本次 run 已经开过区间就以它为 run 节点。
		runSessionID := ""
		for _, span := range b.spans {
			if span.Kind == spanKindSession {
				runSessionID = span.ID
				break
			}
		}
		if runSessionID == "" {
			// 缺 agent/created：合成一个标记不完整的 run 区间，而不是
			// 伪造开始事件。
			at := firstObservedAt(runEvents)
			idx := b.open("", spanKindSession, spanKindSession, at, -1, map[string]any{
				"source":         spanAttrSource,
				"start_observed": false,
			})
			b.spans[idx].Status = spanStatusIncomplete
			b.spans[idx].Incomplete = true
			runSessionID = b.spans[idx].ID
		}
		// finalize 会排序 b.spans，下标在排序后失效，先取出 ID。
		b.finalize()
		annotateRunSpans(b.spans, runSessionID, runID)
		spans = append(spans, b.spans...)
		runSessionIDs = append(runSessionIDs, runSessionID)
	}

	if len(legacyEvents) > 0 {
		// v1 记录与 v2 混在同一会话：保留旧配对，单独成组并标低置信度。
		legacyProfiles := harnessProfilesV1(profiles)
		sortedLegacy := append([]StoredEvent(nil), legacyEvents...)
		sort.SliceStable(sortedLegacy, func(i, j int) bool {
			if !sortedLegacy[i].ObservedAt.Equal(sortedLegacy[j].ObservedAt) {
				return sortedLegacy[i].ObservedAt.Before(sortedLegacy[j].ObservedAt)
			}
			return sortedLegacy[i].Sequence < sortedLegacy[j].Sequence
		})
		primary := IntervalProfileID(legacyProfiles, sortedLegacy)
		if primary == "" && len(legacyProfiles) > 0 {
			primary = legacyProfiles[0].ID
		}
		b := &spanBuilder{
			sessionID:        sessionID,
			idPrefix:         sessionID + ":legacy:",
			profiles:         legacyProfiles,
			primaryProfileID: primary,
			status:           status,
			spans:            make([]Span, 0, len(sortedLegacy)),
			session:          -1,
			turn:             -1,
			byEventID:        make(map[string]int),
		}
		for _, event := range sortedLegacy {
			b.observe(event)
		}
		legacyNodeID := ""
		for _, span := range b.spans {
			if span.Kind == spanKindSession {
				legacyNodeID = span.ID
				break
			}
		}
		if legacyNodeID == "" {
			at := firstObservedAt(sortedLegacy)
			idx := b.open("", spanKindSession, spanKindSession, at, -1, map[string]any{
				"source":         spanAttrSource,
				"start_observed": false,
			})
			b.spans[idx].Status = spanStatusIncomplete
			b.spans[idx].Incomplete = true
			legacyNodeID = b.spans[idx].ID
		}
		b.finalize()
		annotateLegacySpans(b.spans, legacyNodeID)
		spans = append(spans, b.spans...)
		runSessionIDs = append(runSessionIDs, legacyNodeID)
	}

	root := harnessRootSpan(sessionID, status, spans)
	spans = append([]Span{root}, spans...)
	for i := range spans {
		if spans[i].ID != root.ID && containsString(runSessionIDs, spans[i].ID) {
			spans[i].ParentID = root.ID
		}
	}

	if len(decisions) > 0 {
		b := &spanBuilder{
			sessionID: sessionID,
			spans:     spans,
			session:   -1,
			turn:      -1,
			byEventID: make(map[string]int, len(spans)),
		}
		for i := range spans {
			if eventID, ok := spans[i].Attributes["event_id"].(string); ok && eventID != "" {
				b.byEventID[eventID] = i
			}
		}
		for _, decision := range decisions {
			b.policy(decision)
		}
		spans = b.spans
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if !spans[i].StartAt.Equal(spans[j].StartAt) {
			return spans[i].StartAt.Before(spans[j].StartAt)
		}
		return spans[i].ID < spans[j].ID
	})
	return spans
}

// harnessRunStatus 由该 run 自己的结束事实决定，不能借用整个 Session 的
// 状态：已结束的旧 run 不得因为会话恢复而显示 running。
func harnessRunStatus(events []StoredEvent, sessionStatus SessionStatus) SessionStatus {
	for _, event := range events {
		if event.NativeEventName == HarnessAgentDisposed || event.NativeEventName == HarnessSessionDisposed {
			return SessionEnded
		}
	}
	return sessionStatus
}

func annotateRunSpans(spans []Span, runSessionID, runID string) {
	for i := range spans {
		if spans[i].ID == runSessionID {
			continue
		}
		// 缺开始事件的 run 里，区间打开时还没有 run 节点可挂：补挂到
		// 该 run 节点，不跨 run 猜测。
		if spans[i].ParentID == "" && spans[i].Kind != spanKindPolicy {
			spans[i].ParentID = runSessionID
		}
	}
	for i := range spans {
		if spans[i].ID != runSessionID {
			continue
		}
		if spans[i].Attributes == nil {
			spans[i].Attributes = map[string]any{}
		}
		spans[i].Attributes[spanAttrScope] = spanScopeRun
		spans[i].Attributes[spanAttrRunID] = runID
		if _, ok := spans[i].Attributes["start_observed"]; !ok {
			spans[i].Attributes["start_observed"] = true
		}
	}
}

// annotateLegacySpans 标记缺 run 的旧记录：低置信度，且挂在独立的 legacy
// 节点下，不与 v2 run 混配。
func annotateLegacySpans(spans []Span, legacyNodeID string) {
	for i := range spans {
		if spans[i].Attributes == nil {
			spans[i].Attributes = map[string]any{}
		}
		spans[i].Attributes["low_confidence"] = true
		spans[i].Attributes[spanAttrScope] = "legacy"
		if spans[i].ID != legacyNodeID && spans[i].ParentID == "" && spans[i].Kind != spanKindPolicy {
			spans[i].ParentID = legacyNodeID
		}
	}
}

func harnessRootSpan(sessionID string, status SessionStatus, spans []Span) Span {
	root := Span{
		ID:        sessionID + ":session:root",
		TraceID:   sessionID,
		SessionID: sessionID,
		Name:      "session",
		Kind:      spanKindSession,
		Status:    spanStatusRunning,
		Attributes: map[string]any{
			"source":      spanAttrSource,
			spanAttrScope: spanScopeSession,
		},
	}
	if status == SessionEnded {
		root.Status = spanStatusOK
	}
	for i := range spans {
		if root.StartAt.IsZero() || spans[i].StartAt.Before(root.StartAt) {
			root.StartAt = spans[i].StartAt
		}
		if spans[i].EndAt.After(root.EndAt) {
			root.EndAt = spans[i].EndAt
		}
	}
	if root.StartAt.IsZero() {
		now := time.Now().UTC()
		root.StartAt = now
		root.EndAt = now
	}
	return root
}

func firstObservedAt(events []StoredEvent) time.Time {
	var at time.Time
	for _, event := range events {
		if at.IsZero() || event.ObservedAt.Before(at) {
			at = event.ObservedAt
		}
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return at
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// toolEndStatus 让 Harness 的实际结果决定工具区间状态；只有字段缺失才
// 使用 Profile 的静态 EndStatus，绝不把所有 result 固定标成 ok。
func toolEndStatus(event StoredEvent, fallback string) string {
	if event.AgentProduct != "deepseek-harness" {
		return fallback
	}
	switch harnessToolStatus(event) {
	case "error":
		return spanStatusError
	case "interrupted":
		return spanStatusInterrupted
	case "ok":
		return spanStatusOK
	default:
		return fallback
	}
}

func harnessToolStatus(event StoredEvent) string {
	if len(event.Normalized) == 0 {
		return ""
	}
	var fields struct {
		ToolStatus string `json:"tool_status"`
	}
	if err := json.Unmarshal(event.Normalized, &fields); err != nil {
		return ""
	}
	return fields.ToolStatus
}
