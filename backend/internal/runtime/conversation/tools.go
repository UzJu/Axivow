package conversation

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type toolRecord struct {
	anchor       int
	turnID       string
	name         string
	toolID       string
	startID      string
	endID        string
	alsoStartIDs []string
	alsoEndIDs   []string
	// nativeName is the primary start event name; aliasName is the
	// supplementary alias event (e.g. Cursor beforeShellExecution) folded into
	// the same native call. aliasPrimary marks a record that so far only has
	// the alias start (the generic event has not arrived).
	nativeName    string
	aliasName     string
	aliasPrimary  bool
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
	// latestByID also indexes closed records: a Mods fragment or a duplicate
	// end can reach the projection after the call was already closed.
	latestByID := map[string]int{}
	// Alias events (Cursor before*/after* hooks) describe the same native call
	// as the generic preToolUse/postToolUse pair. They are indexed separately so
	// the two halves can find each other regardless of arrival order:
	// openAliasByTarget keys standalone alias starts by the generic event they
	// alias, openAliasByName keys every record carrying an alias by that alias
	// event name.
	openPrimaryByName := map[string][]int{}
	openAliasByName := map[string][]int{}
	openAliasByTarget := map[string][]int{}
	latestAlias := map[string]int{}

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
			if p.aliasOf != "" {
				record.aliasName = p.event.NativeEventName
				record.aliasPrimary = true
			} else {
				record.nativeName = p.event.NativeEventName
			}
			if b.sensitive {
				var cut bool
				record.input, record.hasInput, cut = toolInput(p)
				record.truncated = record.truncated || cut
				record.redacted = record.redacted || hasDLPMarker(p.fields)
			}
			// An alias start supplements the generic call it names; fold it into
			// that record instead of opening a second item. When the generic
			// start is absent (surfaces that only deliver the specific hook) the
			// alias keeps its own record.
			if p.aliasOf != "" {
				if index, ok := newestOpen(records, openPrimaryByName[p.aliasOf]); ok && records[index].startID != "" {
					foldAliasStart(records[index], record)
					openAliasByName[record.aliasName] = append(openAliasByName[record.aliasName], index)
					latestAlias[record.aliasName] = index
					continue
				}
			} else if index, ok := newestStandaloneAlias(records, openAliasByTarget[p.event.NativeEventName]); ok {
				// The alias arrived first; the generic event becomes the primary
				// start of the record the alias already opened.
				adoptID := records[index].toolID == "" && record.toolID != ""
				promotePrimaryStart(records[index], record)
				if adoptID {
					openByID[record.toolID] = append(openByID[record.toolID], index)
					latestByID[record.toolID] = index
				}
				openPrimaryByName[records[index].nativeName] = append(openPrimaryByName[records[index].nativeName], index)
				continue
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
			if record.nativeName != "" {
				openPrimaryByName[record.nativeName] = append(openPrimaryByName[record.nativeName], index)
			}
			if record.aliasName != "" {
				openAliasByName[record.aliasName] = append(openAliasByName[record.aliasName], index)
				latestAlias[record.aliasName] = index
				if record.aliasPrimary {
					openAliasByTarget[p.aliasOf] = append(openAliasByTarget[p.aliasOf], index)
				}
			}
		case runtime.RoleToolEnd:
			name := toolName(p)
			id := toolID(p)
			index, inferred := -1, false
			if p.aliasOf != "" {
				aliasName := p.aliasStart
				if aliasName == "" {
					aliasName = p.event.NativeEventName
				}
				if opened, ok := newestOpen(records, openAliasByName[aliasName]); ok {
					index = opened
				} else if idx, ok := latestAlias[aliasName]; ok && records[idx].closed {
					// The generic end (or an earlier alias end) already closed the
					// shared record; keep this event as an additional source.
					records[idx].alsoEndIDs = append(records[idx].alsoEndIDs, p.event.EventID)
					continue
				}
			} else {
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
				if index < 0 && id != "" {
					// A duplicate end (or an alias end that closed the record
					// first) must not become another unpaired item.
					if idx, ok := latestByID[id]; ok && records[idx].closed && records[idx].endID != "" {
						records[idx].alsoEndIDs = append(records[idx].alsoEndIDs, p.event.EventID)
						continue
					}
				}
			}
			if index < 0 {
				// No start was observed for this end; the end-only record keeps
				// that coverage gap visible.
				record := b.newToolEndRecord(i, p, name, id)
				records = append(records, record)
				if record.toolID != "" {
					latestByID[record.toolID] = len(records) - 1
				}
				continue
			}
			status := toolEndStatus(p)
			if inferred {
				status = ToolInferred
			}
			b.closeToolRecord(records[index], p, status)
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

// newestStandaloneAlias returns the newest open record that was opened by an
// alias start alone (its generic start has not arrived yet).
func newestStandaloneAlias(records []*toolRecord, stack []int) (int, bool) {
	for pos := len(stack) - 1; pos >= 0; pos-- {
		index := stack[pos]
		record := records[index]
		if !record.closed && record.aliasPrimary && record.nativeName == "" && record.startID != "" {
			return index, true
		}
	}
	return 0, false
}

// foldAliasStart attaches a supplementary alias start (Cursor before*) to the
// record opened by the generic event of the same call.
func foldAliasStart(record, aliasStart *toolRecord) {
	if aliasStart.startID != "" {
		record.alsoStartIDs = append(record.alsoStartIDs, aliasStart.startID)
	}
	record.aliasName = aliasStart.aliasName
	record.aliasPrimary = false
	if record.name == "" {
		record.name = aliasStart.name
	}
	if !record.hasInput && aliasStart.hasInput {
		record.input, record.hasInput = aliasStart.input, aliasStart.hasInput
	}
	record.truncated = record.truncated || aliasStart.truncated
	record.redacted = record.redacted || aliasStart.redacted
}

// promotePrimaryStart turns a record opened by an alias event into the generic
// call once its primary start arrives.
func promotePrimaryStart(record, start *toolRecord) {
	if record.startID != "" {
		record.alsoStartIDs = append(record.alsoStartIDs, record.startID)
	}
	record.startID = start.startID
	record.nativeName = start.nativeName
	record.aliasPrimary = false
	record.observedAt = start.observedAt
	if start.name != "" {
		record.name = start.name
	}
	if record.toolID == "" {
		record.toolID = start.toolID
	}
	if !record.hasInput && start.hasInput {
		record.input, record.hasInput = start.input, start.hasInput
	}
	record.truncated = record.truncated || start.truncated
	record.redacted = record.redacted || start.redacted
}

func (b *itemBuilder) closeToolRecord(record *toolRecord, p parsedEvent, status string) {
	record.closed = true
	record.endID = p.event.EventID
	if b.sensitive {
		var cut bool
		record.output, record.hasOutput, cut = toolOutput(p)
		record.truncated = record.truncated || cut
		record.redacted = record.redacted || hasDLPMarker(p.fields)
	}
	record.status = status
}

// newToolEndRecord builds the item for an end event without any observed
// start; it stays unpaired so the missing start remains visible.
func (b *itemBuilder) newToolEndRecord(i int, p parsedEvent, name, id string) *toolRecord {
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
	return record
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
	if record.aliasPrimary && record.aliasName != "" {
		// The generic event never arrived for this call; the item is backed by
		// the alias observation alone.
		attrs["native_event_name"] = record.aliasName
	}
	eventIDs := make([]string, 0, len(record.alsoStartIDs)+len(record.alsoEndIDs)+2)
	eventIDs = append(eventIDs, record.startID)
	eventIDs = append(eventIDs, record.alsoStartIDs...)
	eventIDs = append(eventIDs, record.endID)
	eventIDs = append(eventIDs, record.alsoEndIDs...)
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
