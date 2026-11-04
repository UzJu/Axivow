// Package conversation projects stored runtime events into a product-neutral
// conversation replay: user messages, assistant messages, tool calls, policy
// decisions and system events. It is a read-only derivation of runtime_events;
// it is not a second source of truth and stores nothing.
package conversation

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Conversation item kinds. Frontends branch on these instead of product events.
const (
	KindUserMessage      = "user_message"
	KindAssistantMessage = "assistant_message"
	KindToolCall         = "tool_call"
	KindPolicy           = "policy"
	KindSystemEvent      = "system_event"
)

// Item actors.
const (
	ActorUser      = "user"
	ActorAssistant = "assistant"
	ActorTool      = "tool"
	ActorPolicy    = "policy"
	ActorSystem    = "system"
)

// Text states express why a body is missing instead of rendering a blank.
const (
	TextObserved         = "observed"
	TextRedacted         = "redacted"
	TextPermissionDenied = "permission_denied"
	TextNotObserved      = "not_observed"
	TextTruncated        = "truncated"
)

// Body sources.
const (
	SourceNormalized    = "normalized"
	SourceNativePayload = "native_payload"
)

// Tool call statuses.
const (
	ToolOK       = "ok"
	ToolError    = "error"
	ToolUnpaired = "unpaired"
	ToolInferred = "inferred"
)

// Coverage states reported per content type.
const (
	CoverageObserved         = "observed"
	CoveragePartial          = "partial"
	CoverageNotObserved      = "not_observed"
	CoveragePermissionDenied = "permission_denied"
)

// Projection bounds. A turn page never splits a turn; the event window and byte
// budgets are safety limits that surface as truncated instead of silent loss.
const (
	DefaultTurnLimit = 20
	MaxTurnLimit     = 50
	MaxWindowEvents  = 2000
	MaxItemBytes     = 8 * 1024
	MaxPageBytes     = 256 * 1024
)

// Item is one renderable conversation entry.
type Item struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	TurnID     string         `json:"turn_id"`
	Actor      string         `json:"actor"`
	ObservedAt time.Time      `json:"observed_at"`
	Text       string         `json:"text"`
	TextState  string         `json:"text_state"`
	Source     string         `json:"source"`
	EventIDs   []string       `json:"event_ids"`
	Tool       *ToolInfo      `json:"tool,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
}

// ToolInfo carries the bounded tool call projection. Input/output are empty
// when the caller lacks runtime:read_sensitive.
type ToolInfo struct {
	Name          string `json:"name"`
	InputSummary  string `json:"input_summary"`
	OutputSummary string `json:"output_summary"`
	Status        string `json:"status"`
}

// Coverage reports how much of each content type was actually observed.
type Coverage struct {
	Prompt        string `json:"prompt"`
	AssistantText string `json:"assistant_text"`
	ToolIO        string `json:"tool_io"`
}

// Result is one conversation page.
type Result struct {
	SessionID string `json:"session_id"`
	// SessionIDs lists every internal session fragment merged into this page.
	// The requested session stays in SessionID for compatibility; a Hook and a
	// Mods fragment of one native session appear here together.
	SessionIDs []string `json:"session_ids"`
	// MergedFragments is len(SessionIDs)-1: how many sibling fragments were
	// merged beyond the requested session.
	MergedFragments int      `json:"merged_fragments"`
	Items           []Item   `json:"items"`
	NextCursor      string   `json:"next_cursor"`
	Coverage        Coverage `json:"coverage"`
	// Truncated marks event-window or byte-budget truncation; the page is not a
	// complete view of the requested turn range.
	Truncated bool `json:"truncated,omitempty"`
}

// Options is the projection input for one page.
type Options struct {
	SessionID string
	// Product selects the TraceProfile used to map native events to message roles.
	Product string
	// Events is the ascending event window starting at the requested cursor.
	Events []runtime.StoredEvent
	// Sensitive gates native_payload reads and body projection.
	Sensitive bool
	// TurnLimit is the maximum number of user turns in this page (1..50).
	TurnLimit int
	// WindowFull reports that the event window hit MaxWindowEvents, so more
	// events may exist even when no turn cut was reached.
	WindowFull bool
}
