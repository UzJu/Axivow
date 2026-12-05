package conversation

import (
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// OpenClawUserPromptSourceLLMInput marks user messages derived from llm_input
// when the gateway never emitted before_agent_run. It is surfaced as an item
// attribute so the console can show that the prompt came from a fallback path
// instead of the primary turn event.
const OpenClawUserPromptSourceLLMInput = "llm_input_fallback"

// applyOpenClawUserFallback synthesizes a user-turn anchor from llm_input when
// the run carries no before_agent_run. OpenClaw 2026.4.x (also reachable by
// downgrading a newer install) has no before_agent_run hook, so the trace
// profile's only user-message mapping never fires and the conversation would
// show neither prompts nor assistant replies.
//
// The fallback is intentionally narrow:
//   - only for OpenClaw windows with no user-role event at all, so sessions
//     with before_agent_run keep their original projection;
//   - only for a complete window: on a partial page the first llm_input may be
//     the tail of a turn whose user event lives on an earlier page.
//
// One user message can produce many model calls (tool loops, retries) and every
// call repeats the same llm_input prompt under a new run id, so identical
// prompt text collapses into one turn. A different prompt opens a new turn; two
// separate user messages carry different metadata wrappers even when the human
// text is the same, so their full prompt strings differ.
func applyOpenClawUserFallback(parsed []parsedEvent, product string, windowFull bool) {
	if product != "openclaw" || windowFull {
		return
	}
	for i := range parsed {
		if parsed[i].messageRole == runtime.MessageRoleUser {
			return
		}
	}
	seen := map[string]bool{}
	for i := range parsed {
		p := &parsed[i]
		if p.event.NativeEventName != "llm_input" || p.profileID != "openclaw-hook" {
			continue
		}
		prompt := stringField(p.fields, "prompt")
		if strings.TrimSpace(prompt) == "" || seen[prompt] {
			continue
		}
		seen[prompt] = true
		p.messageRole = runtime.MessageRoleUser
		p.fields["prompt_id"] = "derived-llm-input:" + strconv.Itoa(len(seen))
		p.fields["user_prompt_source"] = OpenClawUserPromptSourceLLMInput
	}
}
