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
	alsoStartIDs  []string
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
	// latestByID also indexes closed records: a Mods fragment can reach the
	// projection after the Hook result already closed the call.
	latestByID := map[string]int{}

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
			// Hook PreToolUse and the observe-only Mods tool.call report the same
			// native invocation. Only the Hook family receives a result, so a
			// second item would stay "unpaired" forever.
			if index, ok := duplicateToolStart(records, openByID, openByName, latestByID, record); ok {
				adoptID := records[index].toolID == "" && record.toolID != ""
				mergeToolStart(records[index], record)
				if adoptID {
					openByID[record.toolID] = append(openByID[record.toolID], index)
					latestByID[record.toolID] = index
				}
				continue
			}
			records = append(records, record)
			index := len(records) - 1
			if record.toolID != "" {
				openByID[record.toolID] = append(openByID[record.toolID], index)
				latestByID[record.toolID] = index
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
				if record.toolID != "" {
					latestByID[record.toolID] = len(records) - 1
				}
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

// duplicateToolStart finds the open record a tool start should fold into
// instead of opening a second item. The native tool id is authoritative; the
// name is a fallback for Mods fragments that carry no id and for older events
// stored before the id was extracted. Name matching never crosses two records
// of the same event family and never overrides a contradicting known id, so
// two consecutive calls of the same tool stay separate.
func duplicateToolStart(records []*toolRecord, openByID, openByName map[string][]int, latestByID map[string]int, start *toolRecord) (int, bool) {
	if start.toolID != "" {
		if index, ok := newestOpen(records, openByID[start.toolID]); ok {
			return index, true
		}
		if index, ok := latestByID[start.toolID]; ok {
			return index, true
		}
	}
	if start.name == "" {
		return 0, false
	}
	stack := openByName[start.name]
	for pos := len(stack) - 1; pos >= 0; pos-- {
		index := stack[pos]
		candidate := records[index]
		if candidate.closed || candidate.modsEvent == start.modsEvent {
			continue
		}
		if candidate.toolID != "" && start.toolID != "" && candidate.toolID != start.toolID {
			continue
		}
		return index, true
	}
	return 0, false
}

func newestOpen(records []*toolRecord, stack []int) (int, bool) {
	for pos := len(stack) - 1; pos >= 0; pos-- {
		index := stack[pos]
		if !records[index].closed {
			return index, true
		}
	}
	return 0, false
}

// mergeToolStart folds a second fragment of the same native call into the
// record. The Hook fragment becomes the primary event because it carries
// tool_input, prompt_id and cwd; the Mods fragment remains as an additional
// source event on the same item.
func mergeToolStart(record, start *toolRecord) {
	if record.modsEvent && !start.modsEvent {
		if record.startID != "" {
			record.alsoStartIDs = append(record.alsoStartIDs, record.startID)
		}
		record.startID = start.startID
		record.observedAt = start.observedAt
		record.modsEvent = false
		record.modsEventName = ""
	} else if start.startID != "" {
		record.alsoStartIDs = append(record.alsoStartIDs, start.startID)
	}
	if record.toolID == "" {
		record.toolID = start.toolID
	}
	if record.name == "" {
		record.name = start.name
	}
	if !record.hasInput && start.hasInput {
		record.input, record.hasInput = start.input, start.hasInput
	}
	record.truncated = record.truncated || start.truncated
	record.redacted = record.redacted || start.redacted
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
	// The event id keeps the item unique when the native id is empty or two
	// fragments reported the same call before they were merged.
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
	eventIDs := make([]string, 0, len(record.alsoStartIDs)+2)
	eventIDs = append(eventIDs, record.startID)
	eventIDs = append(eventIDs, record.alsoStartIDs...)
	eventIDs = append(eventIDs, record.endID)
	return Item{
		ID:         id,
		Kind:       KindToolCall,
		TurnID:     record.turnID,
		Actor:      ActorTool,
		ObservedAt: record.observedAt,
		TextState:  state,
		Source:     SourceNormalized,
		EventIDs:   uniqueStrings(eventIDs),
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
