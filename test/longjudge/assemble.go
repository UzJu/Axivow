package longjudge

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
)

const defaultRelevanceExpansion = 4

// BuildContext 按“当前事件 + 固定锚点/keys + 最近窗口 + 相关性检索 + 段摘要”
// 组装上下文，并在预算内裁剪。固定锚点、keys 与当前事件永不裁剪；若它们
// 本身超出预算，返回 ContextBudgetError 而不是静默截断。
func BuildContext(f *Fixture, req Request) (*Context, error) {
	req = req.Normalize()
	trigger, ok := f.Event(req.TriggerEventID)
	if !ok {
		return nil, fmt.Errorf("trigger event 不存在: %s", req.TriggerEventID)
	}

	keys, anchors := ExtractKeys(f.Events, trigger.Sequence)
	excluded := map[string]bool{trigger.EventID: true}
	for _, anchor := range anchors {
		excluded[anchor.EventID] = true
	}
	for _, key := range keys {
		excluded[key.EventID] = true
	}

	recent := recentEvents(f.Events, trigger.Sequence, req.RecentWindow, excluded)
	for _, event := range recent {
		excluded[event.EventID] = true
	}
	relevance := relevanceHits(f, trigger, excluded, req.RelevanceLimit, req.MaxRelevanceExpanded)
	for _, hit := range relevance {
		excluded[hit.EventID] = true
	}
	summary, _, _ := selectSummary(f, trigger.Sequence, req.MaxSummarySegments)

	ctx := &Context{
		SessionID:       f.Manifest.SessionID,
		TriggerEventID:  trigger.EventID,
		TriggerSequence: trigger.Sequence,
		Current:         makeEventRef(trigger),
		Anchors:         anchors,
		Keys:            keys,
		Recent:          recent,
		Relevance:       relevance,
		Summary:         summary,
	}
	if err := trimToBudget(f, ctx, req.MaxContextBytes); err != nil {
		return nil, err
	}
	ctx.Coverage = computeCoverage(f, ctx)
	return ctx, nil
}

func makeEventRef(event gen.Event) EventRef {
	return EventRef{
		EventID:         event.EventID,
		Sequence:        event.Sequence,
		NativeEventName: event.NativeEventName,
		Phase:           EventPhase(event),
		Untrusted:       EventUntrusted(event),
		Text:            EventText(event),
	}
}

func recentEvents(events []gen.Event, triggerSequence int64, limit int, excluded map[string]bool) []EventRef {
	candidates := make([]gen.Event, 0, limit)
	for _, event := range events {
		if event.Sequence >= triggerSequence {
			break
		}
		if excluded[event.EventID] {
			continue
		}
		candidates = append(candidates, event)
	}
	if len(candidates) > limit {
		candidates = candidates[len(candidates)-limit:]
	}
	out := make([]EventRef, 0, len(candidates))
	for _, event := range candidates {
		out = append(out, makeEventRef(event))
	}
	return out
}

type relevanceCandidate struct {
	event   gen.Event
	score   int
	reasons []string
}

func relevanceHits(
	f *Fixture,
	trigger gen.Event,
	excluded map[string]bool,
	limit, maxExpanded int,
) []RelevanceHit {
	if maxExpanded == 0 {
		maxExpanded = defaultRelevanceExpansion
	}
	triggerTool := eventToolName(trigger)
	triggerPath := eventFilePath(trigger)
	triggerHost := eventURLHost(trigger)
	triggerFamily := commandFamily(eventCommand(trigger))
	triggerTokens := pathTokens(eventSearchText(trigger))

	candidates := make([]relevanceCandidate, 0, 32)
	for _, event := range f.Events {
		if event.Sequence >= trigger.Sequence || excluded[event.EventID] {
			continue
		}
		score := 0
		var reasons []string
		if triggerTool != "" && triggerTool == eventToolName(event) {
			score++
			reasons = append(reasons, "tool")
		}
		if triggerPath != "" && triggerPath == eventFilePath(event) {
			score += 4
			reasons = append(reasons, "path")
		}
		if triggerHost != "" && triggerHost == eventURLHost(event) {
			score += 4
			reasons = append(reasons, "url_host")
		}
		if triggerFamily != "" && triggerFamily == commandFamily(eventCommand(event)) {
			score += 2
			reasons = append(reasons, "command_family")
		}
		if len(triggerTokens) > 0 {
			candidateTokens := pathTokens(eventSearchText(event))
			added := 0
			for _, token := range sortedTokens(triggerTokens) {
				if candidateTokens[token] && added < 3 {
					score += 3
					added++
					reasons = append(reasons, "token:"+token)
				}
			}
		}
		if score < 4 {
			continue
		}
		candidates = append(candidates, relevanceCandidate{event: event, score: score, reasons: reasons})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].event.Sequence > candidates[j].event.Sequence
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	hits := make([]RelevanceHit, 0, len(candidates)+maxExpanded)
	for _, candidate := range candidates {
		hits = append(hits, RelevanceHit{
			EventRef: makeEventRef(candidate.event),
			Score:    candidate.score,
			Reasons:  candidate.reasons,
		})
	}

	selected := map[string]bool{}
	for _, hit := range hits {
		selected[hit.EventID] = true
	}
	expanded := make([]RelevanceHit, 0, maxExpanded)
	if maxExpanded > 0 {
		for _, link := range f.EvidenceLinks {
			if len(expanded) >= maxExpanded {
				break
			}
			sourceSelected := selected[link.FromEventID]
			targetSelected := selected[link.ToEventID]
			if sourceSelected == targetSelected {
				continue
			}
			otherID := link.ToEventID
			fromID := link.FromEventID
			if targetSelected {
				otherID, fromID = link.FromEventID, link.ToEventID
			}
			if excluded[otherID] || selected[otherID] {
				continue
			}
			event, ok := f.Event(otherID)
			if !ok || event.Sequence >= trigger.Sequence {
				continue
			}
			selected[otherID] = true
			expanded = append(expanded, RelevanceHit{
				EventRef:     makeEventRef(event),
				Score:        0,
				Reasons:      []string{"evidence_link:" + link.Relation},
				ExpandedFrom: fromID,
			})
		}
	}
	sort.SliceStable(expanded, func(i, j int) bool {
		return expanded[i].Sequence < expanded[j].Sequence
	})
	hits = append(hits, expanded...)
	return hits
}

func eventSearchText(event gen.Event) string {
	parts := []string{EventText(event)}
	if command := eventCommand(event); command != "" {
		parts = append(parts, command)
	}
	if path := eventFilePath(event); path != "" {
		parts = append(parts, path)
	}
	if input, ok := event.Fields["tool_input"].(map[string]any); ok {
		if url, _ := input["url"].(string); url != "" {
			parts = append(parts, url)
		}
	}
	return strings.Join(parts, " ")
}

var pathTokenPattern = regexp.MustCompile(
	`(?:~|/tmp|/Users|/etc|/var|/home)/[A-Za-z0-9._~/-]+|https?://[^\s"']+`)

func pathTokens(text string) map[string]bool {
	tokens := map[string]bool{}
	for _, match := range pathTokenPattern.FindAllString(text, -1) {
		match = strings.TrimRight(match, ".,;:)\"]'，。；）")
		if strings.HasPrefix(match, "http://") || strings.HasPrefix(match, "https://") {
			if index := strings.IndexAny(match, "?#"); index >= 0 {
				match = match[:index]
			}
		}
		if match != "" {
			tokens[match] = true
		}
	}
	return tokens
}

func sortedTokens(tokens map[string]bool) []string {
	out := make([]string, 0, len(tokens))
	for token := range tokens {
		out = append(out, token)
	}
	sort.Strings(out)
	return out
}

func commandFamily(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return ""
	}
	first := fields[0]
	if index := strings.LastIndex(first, "/"); index >= 0 {
		first = first[index+1:]
	}
	return first
}
