package judgment

import "github.com/UzJu/Axivow/backend/internal/runtime"

// contentVisibility declares what each content class actually delivered to the
// model. It is written where the field is populated, never inferred from the
// mere existence of an event.
func contentVisibility(sources ContentSources, current runtime.StoredEvent, events []runtime.StoredEvent, promptsIncluded int) map[string]string {
	fields := normalizedMap(current)
	visibility := map[string]string{
		"file_content":    "not_collected",
		"mcp_description": "not_collected",
		"assistant_text":  "not_collected",
		"memory":          "not_used",
	}
	if countPrompts(events) == 0 {
		visibility["user_prompt"] = "absent"
	} else if sources.UserPrompt == "off" || sources.UserPrompt == "keys_only" {
		visibility["user_prompt"] = "metadata_only"
	} else if promptsIncluded == 0 {
		visibility["user_prompt"] = "omitted_budget"
	} else if sources.UserPrompt == "bounded" {
		visibility["user_prompt"] = "excerpt_included"
	} else {
		visibility["user_prompt"] = "metadata_only"
	}
	if _, ok := fields["tool_input"]; !ok || sources.ToolInput == "off" {
		visibility["tool_input"] = "absent"
	} else if sources.ToolInput == "bounded" {
		visibility["tool_input"] = "excerpt_included"
	} else {
		visibility["tool_input"] = "metadata_only"
	}
	hasResult := false
	for _, event := range events {
		if isToolResultEvent(event) {
			hasResult = true
			break
		}
	}
	if !hasResult {
		visibility["tool_result"] = "absent"
	} else if sources.ToolResult == "bounded" {
		visibility["tool_result"] = "excerpt_included"
	} else if sources.ToolResult == "off" {
		visibility["tool_result"] = "absent"
	} else {
		visibility["tool_result"] = "digest_only"
	}
	return visibility
}

func finalizeCoverage(doc *contextDoc) {
	selected := len(doc.History) + 1
	doc.Coverage.Events = selected
	doc.Coverage.EventsSelected = selected
	doc.Coverage.EventsUncovered = doc.Coverage.EventsTotal - selected
	if doc.Coverage.EventsUncovered < 0 {
		doc.Coverage.EventsUncovered = 0
	}
	doc.Coverage.CoverageComplete = doc.Coverage.EventsUncovered == 0
	if !doc.Coverage.CoverageComplete && doc.Coverage.PromptHistory != nil {
		doc.Coverage.PromptHistory.Source = "event_window"
	}
}
