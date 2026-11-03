package conversation

import "github.com/UzJu/Axivow/backend/internal/runtime"

// droppedDuplicateUsers removes duplicate user-message events produced by two
// event families for the same turn (for example Claude Settings Hooks plus the
// Mods bridge). The dominant interval profile wins; without one, the first
// event in the cluster is kept.
func droppedDuplicateUsers(parsed []parsedEvent, profiles []runtime.TraceProfile, events []runtime.StoredEvent) map[int]bool {
	dropped := map[int]bool{}
	if len(parsed) == 0 {
		return dropped
	}
	dominant := runtime.IntervalProfileID(profiles, events)
	var cluster []int
	boundary := false
	flush := func() {
		if len(cluster) == 0 {
			return
		}
		chosen := -1
		if dominant != "" {
			for _, index := range cluster {
				if parsed[index].profileID == dominant {
					chosen = index
					break
				}
			}
		}
		if chosen < 0 {
			chosen = cluster[0]
		}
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

func isConversationBoundary(p parsedEvent) bool {
	switch p.messageRole {
	case runtime.MessageRoleAssistantDelta, runtime.MessageRoleAssistantFinal:
		return true
	}
	return p.role == runtime.RoleToolStart || p.role == runtime.RoleToolEnd
}

// assignTurns maps every event to a turn and returns the cut index of the first
// event that belongs to the next page. Duplicate prompt ids (retries) reuse the
// turn of their first occurrence instead of opening a new one.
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
