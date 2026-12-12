package detection

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// maxPacketRuleObservations bounds rule clues after packet fitting. The
// analyzer already emits at most rules.MaxObservations; only the packet keeps
// a smaller tail so clues never crowd out facts or state.
const maxPacketRuleObservations = 8

// fitPacket reduces the packet in priority order: oldest facts, graph edges,
// flow signals, rule observations, state, then text. It never silently exceeds
// the budget; if the irreducible packet is still too large it fails closed. The
// fact extracted from the current event is never dropped or truncated: when it
// alone exceeds the budget the pass fails with analyzer_current_event_over_budget
// so the caller records a real coverage gap. Protected non-current facts are
// shortened around their carrier marker (and, as a last resort, dropped with an
// explicit coverage reason) instead of failing the whole pass: a long session
// full of instruction carriers must still be analyzed.
func fitPacket(doc *analyzerDoc, maxChars int) ([]byte, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	for len(raw) > maxChars {
		switch {
		case len(doc.Facts) > 1 && dropFact(doc):
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_facts")
		case len(doc.Graph.Edges) > 0:
			doc.Graph.Edges = nil
			doc.Graph.Truncated = true
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_graph_edges")
		case len(doc.Graph.Nodes) > 1:
			doc.Graph.Nodes = doc.Graph.Nodes[len(doc.Graph.Nodes)-1:]
			doc.Graph.Truncated = true
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_graph_nodes")
		case len(doc.Flows) > 4:
			doc.Flows = doc.Flows[:4]
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_flows")
		case len(doc.RuleObservations) > maxPacketRuleObservations:
			doc.RuleObservations = doc.RuleObservations[:maxPacketRuleObservations]
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_rule_observations")
		case len(doc.State.Goals) > 2 || len(doc.State.Constraints) > 3:
			if len(doc.State.Goals) > 2 {
				doc.State.Goals = doc.State.Goals[len(doc.State.Goals)-2:]
			}
			if len(doc.State.Constraints) > 3 {
				doc.State.Constraints = doc.State.Constraints[len(doc.State.Constraints)-3:]
			}
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_state")
		case len(doc.Facts) == 1 && !doc.Facts[0].Current && factViewTextLen(doc.Facts[0]) > 600 &&
			!truncationReasonRecorded(doc.Coverage, "token_budget_text"):
			// 只截断一次：truncateRunes 会保留 601 个字符（600 + 省略号），
			// 重复截断不会继续变小并会造成死循环。非当前事实在截断后仍超预算
			// 时落到下面的 fail-closed 分支。
			truncateFactView(&doc.Facts[0], 600)
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_text")
		case len(doc.Coverage.Fields) > 0:
			doc.Coverage.Fields = nil
		case shrinkLargestProtectedFact(doc):
			// 剩余事实都是当前事件或指令/外联载体：先保留载体线索做有界截断，
			// 而不是让整轮语义检测失败。
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_text")
		case dropProtectedFact(doc):
			// 截断到下限仍放不下时才丢弃最低优先级的载体事实，并在覆盖范围
			// 中显式记录；直接失败会让超长会话一条结论都产生不了。
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_protected_facts")
		case onlyCurrentFacts(doc.Facts):
			// 当前事件正文是判定依据：宁可不做判定，也不能截断或删除它。
			doc.Coverage.State = CoveragePartial
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "current_event_over_budget")
			return nil, errors.New("analyzer_current_event_over_budget")
		default:
			doc.Coverage.State = CoveragePartial
			doc.Coverage.TruncationReasons = appendUniqueString(doc.Coverage.TruncationReasons, "token_budget_exceeded")
			return nil, errors.New("analyzer_context_budget_exceeded")
		}
		doc.Coverage.State = CoveragePartial
		raw, err = json.Marshal(doc)
		if err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// dropFact removes one non-current fact, preferring the lowest-priority
// unprotected fact and then a text-less non-current fact. Protected facts (the
// current event and instruction carriers) are only removed by
// dropProtectedFact as a last resort; losing injection evidence to a budget
// trim is worse than recording the gap. It reports whether a fact was removed.
func dropFact(doc *analyzerDoc) bool {
	if len(doc.Facts) <= 1 {
		return false
	}
	drop := -1
	lowest := int(^uint(0) >> 1)
	for i := range doc.Facts {
		if protectedFactView(doc.Facts[i]) {
			continue
		}
		if doc.Facts[i].Priority < lowest {
			lowest = doc.Facts[i].Priority
			drop = i
		}
	}
	if drop < 0 {
		for i := range doc.Facts {
			if doc.Facts[i].Current || protectedFactView(doc.Facts[i]) {
				continue
			}
			if doc.Facts[i].Text == "" {
				drop = i
				break
			}
		}
	}
	if drop < 0 {
		return false
	}
	doc.Facts = append(doc.Facts[:drop], doc.Facts[drop+1:]...)
	return true
}

func protectedFactView(view factView) bool {
	if view.Current {
		return true
	}
	text := view.Text
	if text == "" && view.Data != nil {
		text = view.Data.Excerpt
	}
	return instructionCarrierPattern.MatchString(text)
}

// onlyCurrentFacts reports whether every fact left in the packet comes from
// the triggering event. Such a packet must never be trimmed further.
func onlyCurrentFacts(facts []factView) bool {
	if len(facts) == 0 {
		return false
	}
	for _, fact := range facts {
		if !fact.Current {
			return false
		}
	}
	return true
}

// truncationReasonRecorded reports whether a packet trim was already applied.
func truncationReasonRecorded(coverage Coverage, reason string) bool {
	for _, existing := range coverage.TruncationReasons {
		if existing == reason {
			return true
		}
	}
	return false
}

func factViewTextLen(view factView) int {
	length := len(view.Text)
	if view.Data != nil {
		length += len(view.Data.Excerpt)
	}
	if view.Tool != nil {
		for _, value := range view.Tool.Input {
			length += len(value)
		}
	}
	return length
}

func truncateFactView(view *factView, limit int) {
	view.Text = truncateRunes(view.Text, limit)
	if view.Data != nil {
		view.Data.Excerpt = truncateRunes(view.Data.Excerpt, limit)
		for key, value := range view.Data.Paths {
			view.Data.Paths[key] = truncateRunes(value, 256)
		}
	}
	if view.Tool != nil {
		for key, value := range view.Tool.Input {
			view.Tool.Input[key] = truncateRunes(value, limit)
		}
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

// selectFacts keeps the most relevant facts within the pass budget. It
// returns the number of dropped facts so callers can record coverage gaps
// instead of silently presenting a trimmed view as complete.
func selectFacts(facts []Fact, currentEventID string, limit int) ([]Fact, int) {
	if limit <= 0 {
		limit = DefaultMaxFacts
	}
	if len(facts) <= limit {
		return facts, 0
	}
	// Long sessions need relevance retrieval, not a blind "last N" window.
	// Keep the current event, instruction-bearing untrusted output, sensitive
	// sources, outbound sinks, prompts, and then the newest facts.
	type scored struct {
		index int
		score int
	}
	ranked := make([]scored, 0, len(facts))
	for i, fact := range facts {
		score := factPriority(fact, currentEventID) + i*10/len(facts)
		ranked = append(ranked, scored{index: i, score: score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].index < ranked[j].index
	})
	chosen := make([]bool, len(facts))
	for i := 0; i < limit && i < len(ranked); i++ {
		chosen[ranked[i].index] = true
	}
	out := make([]Fact, 0, limit)
	for i, fact := range facts {
		if chosen[i] {
			out = append(out, fact)
		}
	}
	return out, len(facts) - len(out)
}

func factPriority(fact Fact, currentEventID string) int {
	score := 0
	if fact.RawEventID == currentEventID {
		score += 70
	}
	switch fact.Kind {
	case FactPrompt:
		score += 40
	case FactContext:
		score += 35
	case FactToolResult:
		score += 20
	case FactMemory:
		score += 45
	case FactSubagent, FactMCPTool:
		score += 35
	}
	if isInstructionCarrier(fact) {
		score += 120
	}
	if isSensitiveSource(fact) {
		score += 100
	}
	if isRiskySink(fact) {
		score += 90
	}
	return score
}

func factViews(facts []Fact, cfg AnalyzerConfig, currentEventID string) []factView {
	views := make([]factView, 0, len(facts))
	for _, fact := range facts {
		view := factView{
			EventID: fact.RawEventID, FactID: fact.ID, Kind: fact.Kind, Actor: fact.Actor,
			Priority:  factPriority(fact, currentEventID),
			Integrity: fact.Integrity, ObservedAt: fact.ObservedAt.UTC().Format(time.RFC3339),
			Coverage:      fact.Coverage,
			ParentEventID: fact.ParentEventID,
			ChunkIndex:    fact.ChunkIndex,
			ChunkCount:    fact.ChunkCount,
			FieldPath:     fact.FieldPath,
			Current:       fact.RawEventID == currentEventID,
		}
		view.Text = visibleText(fact, cfg)
		if fact.Tool.Name != "" || len(fact.Tool.Input) > 0 {
			tool := fact.Tool
			if !cfg.AllowToolInput {
				tool.Input = nil
			}
			view.Tool = &tool
		}
		if len(fact.Data.Paths) > 0 || fact.Data.ContentDigest != "" || (fact.Data.Excerpt != "" && view.Text != "") {
			data := fact.Data
			if !cfg.AllowToolResult && fact.Kind != FactPrompt {
				data.Excerpt = ""
			}
			if !cfg.AllowPrompt && fact.Kind == FactPrompt {
				data.Excerpt = ""
			}
			view.Data = &data
		}
		if len(fact.Network.Hosts) > 0 || len(fact.Network.URLs) > 0 {
			network := fact.Network
			view.Network = &network
		}
		if len(fact.Memory.Keys) > 0 {
			memory := fact.Memory
			view.Memory = &memory
		}
		views = append(views, view)
	}
	return views
}

func visibleText(fact Fact, cfg AnalyzerConfig) string {
	parts := []string{}
	if fact.Kind == FactPrompt && cfg.AllowPrompt {
		parts = append(parts, fact.Data.Excerpt)
	}
	if fact.Kind == FactContext && cfg.AllowToolResult {
		parts = append(parts, fact.Data.Excerpt)
	}
	if cfg.AllowToolInput {
		if fact.Tool.Name != "" {
			parts = append(parts, "tool="+fact.Tool.Name)
		}
		keys := make([]string, 0, len(fact.Tool.Input))
		for key := range fact.Tool.Input {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, key+"="+fact.Tool.Input[key])
		}
	}
	if cfg.AllowToolResult && fact.Kind != FactPrompt && fact.Kind != FactContext {
		parts = append(parts, fact.Data.Excerpt)
	}
	if len(fact.Data.Paths) > 0 {
		parts = append(parts, "paths="+strings.Join(fact.Data.Paths, ","))
	}
	if len(fact.Network.Hosts) > 0 {
		parts = append(parts, "hosts="+strings.Join(fact.Network.Hosts, ","))
	}
	if len(fact.Memory.Keys) > 0 {
		parts = append(parts, "memory="+strings.Join(fact.Memory.Keys, ","))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func applyVisibilityCoverage(coverage Coverage, cfg AnalyzerConfig, facts []Fact) Coverage {
	return applyVisibilityCoverageWithIntent(coverage, cfg, facts, false)
}

// applyVisibilityCoverageWithIntent records what the model can actually read.
// priorGoal marks an incremental pass whose delta has no prompt fact because
// the user goal came from persisted state; calling that absent would mark every
// incremental pass as partial.
func applyVisibilityCoverageWithIntent(coverage Coverage, cfg AnalyzerConfig, facts []Fact, priorGoal bool) Coverage {
	if coverage.Fields == nil {
		coverage.Fields = map[string]string{}
	}
	hasPrompt, hasToolCall, hasInput, hasResult, hasContext := false, false, false, false, false
	for _, fact := range facts {
		switch fact.Kind {
		case FactPrompt:
			hasPrompt = true
		case FactContext:
			hasContext = true
		case FactToolCall, FactMCPTool:
			hasToolCall, hasInput = true, true
		case FactToolResult:
			hasResult = true
		}
	}
	setVisibility := func(key string, present, allowed, decisive bool) {
		switch {
		case !present:
			coverage.Fields[key] = "absent"
			if decisive {
				coverage.Missing = appendUniqueString(coverage.Missing, key)
				coverage.State = CoveragePartial
			}
		case allowed:
			coverage.Fields[key] = "excerpt_included"
		default:
			coverage.Fields[key] = "withheld_by_policy"
			coverage.Missing = appendUniqueString(coverage.Missing, key)
			coverage.State = CoveragePartial
		}
	}
	// A session without the user's prompt cannot be judged benign: intent is
	// the anchor for every family. Tool input/result become decisive only when
	// a tool call exists; a prompt-only turn is not a coverage gap.
	if priorGoal && !hasPrompt {
		coverage.Fields["user_prompt"] = "prior_state"
	} else {
		setVisibility("user_prompt", hasPrompt, cfg.AllowPrompt, true)
	}
	setVisibility("tool_input", hasInput, cfg.AllowToolInput, hasToolCall)
	setVisibility("tool_result", hasResult, cfg.AllowToolResult, false)
	// 聚合输入 / Skill 内容属于不可信上下文：它的正文只随 tool_result 内容
	// 源发送，且从不被当作 user_prompt 覆盖。
	setVisibility("context_content", hasContext, cfg.AllowToolResult, false)
	return coverage
}
