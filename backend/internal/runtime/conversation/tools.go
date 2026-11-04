package conversation

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type toolRecord struct {
	anchor        int
	turnID        string
	name          string
	toolID        string
	startID       string
	endID         string
	input         string
	output        string
	hasInput      bool
	hasOutput     bool
	status        string
	truncated     bool
	redacted      bool
	denied        bool
	closed        bool
	modsEvent     bool
	modsEventName string
	observedAt    time.Time
}

func (b *itemBuilder) toolItems() []orderedItem {
	records := make([]*toolRecord, 0)
	openByID := map[string][]int{}
	openByName := map[string][]int{}

	// popOpen removes the newest still-open record from one stack. Closing via
	// the native id leaves the record in the name stack; the closed flag makes
	// later name-based pops skip it.
	popOpen := func(stack []int) (int, []int, bool) {
		for len(stack) > 0 {
			index := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !records[index].closed {
				return index, stack, true
			}
		}
		return -1, stack, false
	}

	for i := 0; i < b.end; i++ {
		p := b.parsed[i]
		switch p.role {
		case runtime.RoleToolStart:
			record := &toolRecord{
				anchor: i, turnID: b.turns[i], name: toolName(p), toolID: toolID(p),
				startID: p.event.EventID, status: ToolUnpaired, denied: !b.sensitive,
				modsEvent: isModsToolEvent(p.event.NativeEventName), modsEventName: p.event.NativeEventName,
				observedAt: p.event.ObservedAt,
			}
			if b.sensitive {
				var cut bool
				record.input, record.hasInput, cut = toolInput(p)
				record.truncated = record.truncated || cut
				record.redacted = record.redacted || hasDLPMarker(p.fields)
			}
			records = append(records, record)
			index := len(records) - 1
			if record.toolID != "" {
				openByID[record.toolID] = append(openByID[record.toolID], index)
			}
			openByName[record.name] = append(openByName[record.name], index)
		case runtime.RoleToolEnd:
			name := toolName(p)
			id := toolID(p)
			index, inferred := -1, false
			if id != "" {
				if opened, rest, ok := popOpen(openByID[id]); ok {
					index = opened
					openByID[id] = rest
				}
			}
			if index < 0 {
				if opened, rest, ok := popOpen(openByName[name]); ok {
					index = opened
					inferred = true
					openByName[name] = rest
				}
			}
			if index < 0 {
				record := &toolRecord{
					anchor: i, turnID: b.turns[i], name: name, toolID: id, endID: p.event.EventID,
					status: ToolUnpaired, denied: !b.sensitive,
					modsEvent: isModsToolEvent(p.event.NativeEventName), modsEventName: p.event.NativeEventName,
					observedAt: p.event.ObservedAt,
				}
				if b.sensitive {
					var cut bool
					record.output, record.hasOutput, cut = toolOutput(p)
					record.truncated = record.truncated || cut
					record.redacted = record.redacted || hasDLPMarker(p.fields)
				}
				records = append(records, record)
				continue
			}
			record := records[index]
			record.closed = true
			record.endID = p.event.EventID
			if b.sensitive {
				var cut bool
				record.output, record.hasOutput, cut = toolOutput(p)
				record.truncated = record.truncated || cut
				record.redacted = record.redacted || hasDLPMarker(p.fields)
			}
			if inferred {
				record.status = ToolInferred
			} else {
				record.status = toolEndStatus(p)
			}
		}
	}

	out := make([]orderedItem, 0, len(records))
	for _, record := range records {
		out = append(out, orderedItem{order: record.anchor, item: b.toolItem(record)})
	}
	return out
}

func (b *itemBuilder) toolItem(record *toolRecord) Item {
	tool := &ToolInfo{Name: record.name, Status: record.status}
	state := TextNotObserved
	if record.denied {
		state = TextPermissionDenied
	} else {
		tool.InputSummary = record.input
		tool.OutputSummary = record.output
		if record.hasInput || record.hasOutput {
			state = TextObserved
		}
		if record.redacted {
			state = TextRedacted
		}
		if record.truncated {
			state = TextTruncated
		}
	}
	id := "tool:" + record.toolID
	// The event id keeps the item unique when Hook and Mods fragments report
	// the same native tool id.
	if record.startID != "" {
		id += ":" + record.startID
	}
	if record.toolID == "" {
		id = "tool:" + record.startID
		if record.startID == "" {
			id = "tool:" + record.endID
		}
	}
	attrs := map[string]any{}
	if record.toolID != "" {
		attrs["tool_use_id"] = record.toolID
	}
	if record.modsEvent && record.modsEventName != "" {
		attrs["native_event_name"] = record.modsEventName
	}
	return Item{
		ID:         id,
		Kind:       KindToolCall,
		TurnID:     record.turnID,
		Actor:      ActorTool,
		ObservedAt: record.observedAt,
		TextState:  state,
		Source:     SourceNormalized,
		EventIDs:   uniqueStrings([]string{record.startID, record.endID}),
		Tool:       tool,
		Attrs:      attrsOrNil(attrs),
	}
}

func toolEndStatus(p parsedEvent) string {
	switch p.endStatus {
	case "ok", "":
		return ToolOK
	default:
		return ToolError
	}
}
