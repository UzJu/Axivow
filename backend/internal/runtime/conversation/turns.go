package conversation

import "github.com/UzJu/Axivow/backend/internal/runtime"

// droppedDuplicateUsers removes duplicate user-message events produced by two
// event families for the same turn (for example Claude Settings Hooks plus the
// Mods bridge). The dominant interval profile wins; without one, the first
// event in the cluster is kept.
//
// A cluster only spans events between two observed turn boundaries. Distinct
// prompt ids always represent distinct user turns, so consecutive real prompts
// that arrive without a boundary event are never collapsed into one another.
func droppedDuplicateUsers(parsed []parsedEvent, profiles []runtime.TraceProfile, events []runtime.StoredEvent) map[int]bool {
	dropped := map[int]bool{}
	if len(parsed) == 0 {
		return dropped
	}
	dominant := runtime.IntervalProfileID(profiles, events)
	choose := func(indices []int) int {
		if dominant != "" {
			for _, index := range indices {
				if parsed[index].profileID == dominant {
					return index
				}
			}
		}
		return indices[0]
	}
	var cluster []int
	boundary := false
	flush := func() {
		if len(cluster) == 0 {
			return
		}
		grouped := map[string][]int{}
		var order []string
		var noPrompt []int
		for _, index := range cluster {
			promptID := stringField(parsed[index].fields, "prompt_id")
			if promptID == "" {
				noPrompt = append(noPrompt, index)
				continue
			}
			if _, seen := grouped[promptID]; !seen {
				order = append(order, promptID)
			}
			grouped[promptID] = append(grouped[promptID], index)
		}
		if len(order) > 1 {
			// Distinct prompt ids are distinct user turns even without an
			// observed boundary event; keep one event per turn.
			for _, promptID := range order {
				group := grouped[promptID]
				chosen := choose(group)
				for _, index := range group {
					if index != chosen {
						dropped[index] = true
					}
				}
			}
			if len(noPrompt) > 0 {
				// Events without a prompt id cannot be attributed to a specific
				// turn. When a dominant-family prompt exists they duplicate it;
				// otherwise keep the first as the only observed user message.
				hasDominant := false
				if dominant != "" {
					for _, promptID := range order {
						for _, index := range grouped[promptID] {
							if parsed[index].profileID == dominant {
								hasDominant = true
								break
							}
						}
					}
				}
				keep := -1
				if !hasDominant {
					keep = noPrompt[0]
				}
				for _, index := range noPrompt {
					if index != keep {
						dropped[index] = true
					}
				}
			}
			cluster = nil
			return
		}
		chosen := choose(cluster)
		for _, index := range cluster {
			if index != chosen {
				dropped[index] = true
			}
		}
		cluster = nil
	}
	for i := range parsed {
		if parsed[i].messageRole == runtime.MessageRoleUser {
			if len(cluster) > 0 && boundary {
				flush()
			}
			cluster = append(cluster, i)
			boundary = false
			continue
		}
		if isConversationBoundary(parsed[i]) {
			boundary = true
			flush()
		}
	}
	flush()
	return dropped
}

// modsBoundaryEvents are Mods events that close the current user-turn cluster.
// They mean the turn produced output, so the next user message is a new turn
// even when the Hook family emitted no assistant event between them.
var modsBoundaryEvents = map[string]bool{
	modsTurnStart:     true,
	modsTurnStep:      true,
	modsTurnComplete:  true,
	modsToolCall:      true,
	modsToolCheck:     true,
	modsToolDescribe:  true,
	modsSessionAppend: true,
	"session.compact": true,
	"session.measure": true,
	"agent.spawn":     true,
}

func isConversationBoundary(p parsedEvent) bool {
	switch p.messageRole {
	case runtime.MessageRoleAssistantDelta, runtime.MessageRoleAssistantFinal:
		return true
	}
	if modsBoundaryEvents[p.event.NativeEventName] {
		return true
	}
	switch p.role {
	case runtime.RoleToolStart, runtime.RoleToolEnd, runtime.RoleTurnStart, runtime.RoleTurnEnd:
		return true
	}
	return false
}

// assignTurns maps every event to a turn and returns the cut index of the first
// event that belongs to the next page. Duplicate prompt ids (retries) reuse the
// turn of their first occurrence instead of opening a new one. Mods
// session.append user messages attach to the turn in progress because they
// replay history rather than start a new prompt turn.
func assignTurns(parsed []parsedEvent, dropped map[int]bool, limit int) (turns []string, skip []bool, cut int) {
	turns = make([]string, len(parsed))
	skip = make([]bool, len(parsed))
	seenPrompts := map[string]string{}
	current := ""
	pageTurns := 0
	cut = -1
	for i := range parsed {
		if cut >= 0 {
			break
		}
		p := parsed[i]
		if p.messageRole != runtime.MessageRoleUser {
			turns[i] = current
			continue
		}
		if dropped[i] {
			turns[i] = current
			skip[i] = true
			continue
		}
		if p.modsAppend {
			turns[i] = current
			continue
		}
		promptID := stringField(p.fields, "prompt_id")
		if promptID != "" {
			if existing, ok := seenPrompts[promptID]; ok {
				turns[i] = existing
				skip[i] = true
				continue
			}
		}
		if pageTurns >= limit {
			cut = i
			break
		}
		pageTurns++
		turnID := "turn:" + p.event.EventID
		if promptID != "" {
			turnID = "prompt:" + promptID
			seenPrompts[promptID] = turnID
		}
		current = turnID
		turns[i] = turnID
	}
	return turns, skip, cut
}
