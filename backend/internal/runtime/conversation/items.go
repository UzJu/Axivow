package conversation

import (
	"sort"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type orderedItem struct {
	order int
	item  Item
}

type itemBuilder struct {
	parsed    []parsedEvent
	end       int
	turns     []string
	skip      []bool
	sensitive bool
}

func (b *itemBuilder) build() ([]Item, bool) {
	var items []orderedItem
	items = append(items, b.assistantItems()...)
	items = append(items, b.toolItems()...)
	items = append(items, b.policyItems()...)
	items = append(items, b.systemItems()...)
	items = append(items, b.userItems()...)

	sort.SliceStable(items, func(i, j int) bool { return items[i].order < items[j].order })
	page := make([]Item, 0, len(items))
	used := 0
	truncated := false
	for _, ordered := range items {
		size := itemSize(ordered.item)
		if used+size > MaxPageBytes {
			truncated = true
			break
		}
		used += size
		page = append(page, ordered.item)
	}
	return page, truncated
}

func (b *itemBuilder) userItems() []orderedItem {
	var out []orderedItem
	for i := 0; i < b.end; i++ {
		p := b.parsed[i]
		if p.messageRole != runtime.MessageRoleUser || b.skip[i] {
			continue
		}
		text, source, state := promptProjection(p, b.sensitive)
		if !b.sensitive {
			text = ""
			state = TextPermissionDenied
		}
		text, cut := boundText(text, MaxItemBytes)
		if cut {
			state = TextTruncated
		}
		attrs := map[string]any{}
		if promptID := stringField(p.fields, "prompt_id"); promptID != "" {
			attrs["prompt_id"] = promptID
		}
		out = append(out, orderedItem{order: i, item: Item{
			ID:         "user:" + p.event.EventID,
			Kind:       KindUserMessage,
			TurnID:     b.turns[i],
			Actor:      ActorUser,
			ObservedAt: p.event.ObservedAt,
			Text:       text,
			TextState:  state,
			Source:     source,
			EventIDs:   []string{p.event.EventID},
			Attrs:      attrsOrNil(attrs),
		}})
	}
	return out
}

func (b *itemBuilder) policyItems() []orderedItem {
	var out []orderedItem
	for i := 0; i < b.end; i++ {
		p := b.parsed[i]
		if p.role != runtime.RoleDecision {
			continue
		}
		action := fieldString(p, "action")
		reason := fieldString(p, "reason")
		// The UI reads the action badge from attrs.action and renders text as
		// the human reason; fall back to the action when no reason was reported.
		text := reason
		if text == "" {
			text = action
		}
		text, _ = boundText(text, MaxItemBytes)
		attrs := map[string]any{}
		for _, key := range []string{"policy_id", "policy_version", "rule_id", "action", "control_point", "execution_status", "target_event_id"} {
			if value := fieldString(p, key); value != "" {
				attrs[key] = value
			}
		}
		target := fieldString(p, "target_event_id")
		out = append(out, orderedItem{order: i, item: Item{
			ID:         "policy:" + p.event.EventID,
			Kind:       KindPolicy,
			TurnID:     b.turns[i],
			Actor:      ActorPolicy,
			ObservedAt: p.event.ObservedAt,
			Text:       text,
			TextState:  TextObserved,
			Source:     SourceNormalized,
			EventIDs:   uniqueStrings([]string{p.event.EventID, target}),
			Attrs:      attrsOrNil(attrs),
		}})
	}
	return out
}

var systemEventNames = map[string]bool{
	"SessionStart": true, "SessionEnd": true, "SubagentStart": true, "SubagentStop": true,
	"Notification": true, "PermissionRequest": true, "PermissionDenied": true,
	"PreCompact": true, "PostCompact": true, "ConfigChange": true,
	"Elicitation": true, "ElicitationResult": true, "StopFailure": true, "Interrupt": true,
	"session.start": true, "session.end": true, "session.compact": true,
	"agent.spawn": true, "session.usage": true,
}

func isSystemEvent(p parsedEvent) bool {
	switch p.role {
	case runtime.RoleSessionStart, runtime.RoleSessionEnd, runtime.RoleSubagentStart, runtime.RoleSubagentEnd:
		return true
	}
	return systemEventNames[p.event.NativeEventName]
}

func (b *itemBuilder) systemItems() []orderedItem {
	var out []orderedItem
	for i := 0; i < b.end; i++ {
		p := b.parsed[i]
		if !isSystemEvent(p) {
			continue
		}
		attrs := map[string]any{"native_event_name": p.event.NativeEventName}
		for _, key := range []string{"reason", "source"} {
			if value := fieldString(p, key); value != "" {
				attrs[key] = value
			}
		}
		out = append(out, orderedItem{order: i, item: Item{
			ID:         "system:" + p.event.EventID,
			Kind:       KindSystemEvent,
			TurnID:     b.turns[i],
			Actor:      ActorSystem,
			ObservedAt: p.event.ObservedAt,
			Text:       p.event.NativeEventName,
			TextState:  TextObserved,
			Source:     SourceNormalized,
			EventIDs:   []string{p.event.EventID},
			Attrs:      attrsOrNil(attrs),
		}})
	}
	return out
}

func attrsOrNil(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

func itemSize(item Item) int {
	size := len(item.Text)
	if item.Tool != nil {
		size += len(item.Tool.Name) + len(item.Tool.InputSummary) + len(item.Tool.OutputSummary)
	}
	return size
}

func coverageFor(items []Item) Coverage {
	return Coverage{
		Prompt:        aggregateStates(statesFor(items, KindUserMessage)),
		AssistantText: aggregateStates(statesFor(items, KindAssistantMessage)),
		ToolIO:        aggregateStates(statesFor(items, KindToolCall)),
	}
}

func statesFor(items []Item, kind string) []string {
	var states []string
	for _, item := range items {
		if item.Kind == kind {
			states = append(states, item.TextState)
		}
	}
	return states
}

func aggregateStates(states []string) string {
	if len(states) == 0 {
		return CoverageNotObserved
	}
	observed, denied, missing := 0, 0, 0
	for _, state := range states {
		switch state {
		case TextObserved, TextRedacted, TextTruncated:
			observed++
		case TextPermissionDenied:
			denied++
		default:
			missing++
		}
	}
	switch {
	case observed > 0 && (missing > 0 || denied > 0):
		return CoveragePartial
	case observed > 0:
		return CoverageObserved
	case denied > 0:
		return CoveragePermissionDenied
	default:
		return CoverageNotObserved
	}
}
