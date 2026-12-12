package trace

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MaxResponseScanBytes bounds the model output text a Recorder accumulates for
// the end-of-request response scan. Streaming deltas beyond it are dropped and
// the scan is marked truncated instead of being presented as complete.
const MaxResponseScanBytes = 1 << 20

const (
	// ToolArgumentsGapRuleID marks a stream whose tool-call arguments were not
	// inspected inline. Anthropic streams tool arguments as input_json_delta
	// JSON fragments; rewriting them piecewise would corrupt the JSON, so the
	// Gateway records this coverage gap instead of claiming they were checked.
	ToolArgumentsGapRuleID = "gateway.stream_tool_args_unscanned"
	// ToolArgumentsGapAction is deliberately outside allow/alert/redact/block:
	// a coverage gap is not a detection and must not be read as one.
	ToolArgumentsGapAction = "unscanned"
	// ToolArgumentsGapCategory surfaces the gap in response-direction events.
	ToolArgumentsGapCategory = "gateway.coverage_gap"
	// ToolArgumentsFieldPath labels the unscanned streamed tool arguments.
	ToolArgumentsFieldPath = "$response.tool_calls.arguments"
)

// Recorder accumulates per-request telemetry (model, token usage, TTFT and
// stage spans) while the response streams. The pipeline stores it in the
// request context; the proxy and SSE rewriters feed it without buffering the
// response.
type Recorder struct {
	mu          sync.Mutex
	start       time.Time
	model       string
	inTokens    int
	outTokens   int
	ttftMS      int
	firstOutput bool
	streaming   bool
	sessionID   string
	spans       []Span
	findings    []Finding
	capture     bool
	decision    string
	request     []byte
	response    []byte
	// Response scanning is enabled by the pipeline whenever response rules
	// exist. Text is accumulated from stream deltas and scanned once after the
	// request finishes; redaction still happens per event in the rewriter, so
	// these findings never claim a streamed field was modified.
	responseScan      bool
	responseScanned   bool
	responseText      []byte
	responseTruncated bool
	responseFindings  []Finding
	// toolArgsGap dedupes the coverage-gap finding to one per trace.
	toolArgsGap bool
	// responseRulesActive is the response-rule snapshot the pipeline records for
	// the proxy; the proxy cannot query the inspector from its ModifyResponse
	// closure (see coverage.go).
	responseRulesActive bool
	// contentTypeGap and responsesStreamGap dedupe response coverage findings
	// to one per trace.
	contentTypeGap     bool
	responsesStreamGap bool
}

type recorderKey struct{}

func NewRecorder(start time.Time) *Recorder { return &Recorder{start: start} }

func WithRecorder(ctx context.Context, r *Recorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, r)
}

func RecorderFromContext(ctx context.Context) (*Recorder, bool) {
	r, ok := ctx.Value(recorderKey{}).(*Recorder)
	return r, ok
}

func (r *Recorder) SetModel(model string) {
	if model == "" {
		return
	}
	r.mu.Lock()
	r.model = model
	r.mu.Unlock()
}

// Tokens returns input+output tokens; 0 means usage was never reported.
func (r *Recorder) Tokens() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inTokens + r.outTokens
}

// TTFT returns time-to-first-output in milliseconds (0 when not observed).
func (r *Recorder) TTFT() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ttftMS
}

// Streaming reports whether the response was event-streamed.
func (r *Recorder) Streaming() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.streaming
}

// SetSession records the client-provided session id (Anthropic metadata.user_id
// or OpenAI user).
func (r *Recorder) SetSession(id string) {
	if id == "" {
		return
	}
	r.mu.Lock()
	r.sessionID = id
	r.mu.Unlock()
}

// SetFindings records the detection summary for this trace.
func (r *Recorder) SetFindings(f []Finding) {
	r.mu.Lock()
	r.findings = f
	r.mu.Unlock()
}

// SetResponseScan enables accumulation of model output text for a single
// end-of-request response scan. It is set by the pipeline whenever response
// rules exist, including redact/block rules handled per event by the rewriter.
func (r *Recorder) SetResponseScan(v bool) {
	r.mu.Lock()
	r.responseScan = v
	r.mu.Unlock()
}

// ResponseScanEnabled reports whether response text is being accumulated.
func (r *Recorder) ResponseScanEnabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.responseScan
}

// MarkResponseScanned records that the response scan ran. It returns true only
// for the first call so concurrent or repeated record paths cannot scan twice.
func (r *Recorder) MarkResponseScanned() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.responseScanned {
		return false
	}
	r.responseScanned = true
	return true
}

// AddResponseFindings appends response-direction findings without overwriting
// the request-direction findings stored by SetFindings.
func (r *Recorder) AddResponseFindings(f []Finding) {
	if len(f) == 0 {
		return
	}
	r.mu.Lock()
	r.responseFindings = append(r.responseFindings, f...)
	r.mu.Unlock()
}

// markToolArgumentsGap records once per trace that streamed tool arguments were
// forwarded without inline inspection. It is a coverage marker, not a
// detection, and never claims the arguments were scanned.
func (r *Recorder) markToolArgumentsGap() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.toolArgsGap {
		return
	}
	r.toolArgsGap = true
	r.responseFindings = append(r.responseFindings, Finding{
		RuleID:    ToolArgumentsGapRuleID,
		Detector:  ToolArgumentsGapCategory,
		Action:    ToolArgumentsGapAction,
		FieldPath: ToolArgumentsFieldPath,
		Count:     1,
	})
}

// ResponseFindings returns a copy of the accumulated response findings.
func (r *Recorder) ResponseFindings() []Finding {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Finding(nil), r.responseFindings...)
}

// ResponseText returns the accumulated model output text and whether it was
// truncated at MaxResponseScanBytes. Text-delta, thinking-delta and streamed
// tool-argument fragments are all accumulated so the end-of-request scan can
// see content the stream rewriters leave untouched.
func (r *Recorder) ResponseText() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.responseText), r.responseTruncated
}

// appendResponseText accumulates model output. It is a no-op unless response
// scanning is enabled, so disabled paths pay only a boolean check.
func (r *Recorder) appendResponseText(s string) {
	if s == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.responseScan || r.responseTruncated {
		return
	}
	remaining := MaxResponseScanBytes - len(r.responseText)
	if len(s) > remaining {
		r.responseText = append(r.responseText, s[:runeBoundary(s, remaining)]...)
		r.responseTruncated = true
		return
	}
	r.responseText = append(r.responseText, s...)
}

// runeBoundary clamps n to a UTF-8 rune boundary so a truncated buffer never
// ends mid-rune.
func runeBoundary(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// SetCapture marks this trace for body capture.
func (r *Recorder) SetCapture(v bool) {
	r.mu.Lock()
	r.capture = v
	r.mu.Unlock()
}

// SetDecision stores the policy decision used to gate response capture.
func (r *Recorder) SetDecision(d string) {
	r.mu.Lock()
	r.decision = d
	r.mu.Unlock()
}

// SetRequestContent stores the redacted request body when capture is enabled.
func (r *Recorder) SetRequestContent(b []byte) {
	r.mu.Lock()
	if r.capture {
		r.request = append([]byte(nil), b...)
	}
	r.mu.Unlock()
}

// SetResponseContent stores the redacted response body when capture is enabled.
func (r *Recorder) SetResponseContent(b []byte) {
	r.mu.Lock()
	if r.capture && (r.decision == "redact" || r.decision == "block") {
		r.response = append([]byte(nil), b...)
	}
	r.mu.Unlock()
}

// CaptureEnabled reports whether bodies should be captured.
func (r *Recorder) CaptureEnabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.capture
}

func (r *Recorder) Model() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.model
}

// MarkOutput records the first model output token for TTFT.
func (r *Recorder) MarkOutput() {
	r.mu.Lock()
	if !r.firstOutput {
		r.firstOutput = true
		r.ttftMS = int(time.Since(r.start).Milliseconds())
	}
	r.mu.Unlock()
}

// SetUsage updates token counts; zero values are ignored so partial reports
// (Anthropic sends input and output in different events) merge.
func (r *Recorder) SetUsage(in, out int) {
	r.mu.Lock()
	if in > 0 {
		r.inTokens = in
	}
	if out > 0 {
		r.outTokens = out
	}
	r.mu.Unlock()
}

func (r *Recorder) AddSpan(name string, duration time.Duration, status string) {
	r.mu.Lock()
	r.spans = append(r.spans, Span{
		Name:       name,
		StartMS:    int(time.Since(r.start).Milliseconds() - duration.Milliseconds()),
		DurationMS: int(duration.Milliseconds()),
		Status:     status,
	})
	r.mu.Unlock()
}

// Trace assembles the stored record. end is when the request finished.
func (r *Recorder) Trace(id, appID, status string, end time.Time) Trace {
	r.mu.Lock()
	defer r.mu.Unlock()
	findings := make([]Finding, 0, len(r.findings)+len(r.responseFindings))
	findings = append(findings, r.findings...)
	findings = append(findings, r.responseFindings...)
	return Trace{
		ID:           id,
		SessionID:    r.sessionID,
		AppID:        appID,
		Model:        r.model,
		Status:       status,
		StartedAt:    r.start,
		LatencyMS:    int(end.Sub(r.start).Milliseconds()),
		TTFTMS:       r.ttftMS,
		InputTokens:  r.inTokens,
		OutputTokens: r.outTokens,
		Spans:        append([]Span(nil), r.spans...),
		Findings:     findings,
		Content:      r.content(),
	}
}

func (r *Recorder) content() *CapturedContent {
	if !r.capture || (len(r.request) == 0 && len(r.response) == 0) {
		return nil
	}
	return &CapturedContent{Request: r.request, Response: r.response}
}

// ObserveOpenAIEvent consumes one OpenAI SSE data payload for telemetry and,
// when response scanning is enabled, the deferred end-of-request scan.
func (r *Recorder) ObserveOpenAIEvent(data []byte) {
	r.mu.Lock()
	r.streaming = true
	r.mu.Unlock()
	var ev struct {
		// Type is only present on OpenAI Responses events (for example
		// "response.output_text.delta"); chat/completions events have no
		// top-level type. It is the fallback marker for Responses streams that
		// arrive on a path the inbound-path check does not recognise.
		Type    string `json:"type"`
		Model   string `json:"model"`
		Choices []struct {
			// Text carries legacy /v1/completions stream deltas; chat streams
			// use Delta.Content instead and never send both.
			Text  string `json:"text"`
			Delta struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Function struct {
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	// Fallback for Responses streams on non-standard paths: the event type is
	// authoritative even when the inbound path did not match the Responses
	// protocol. Marking is protocol-level and unconditional, matching the
	// inbound-path marker in the proxy.
	if strings.HasPrefix(ev.Type, "response.") {
		r.MarkResponsesStreamGap()
	}
	r.SetModel(ev.Model)
	if len(ev.Choices) > 0 {
		choice := ev.Choices[0]
		if content := choice.Delta.Content; content != "" {
			r.MarkOutput()
			r.appendResponseText(content)
		}
		// Legacy /v1/completions streams carry choices[].text; accumulate it
		// for the same deferred end-of-request response scan.
		if text := choice.Text; text != "" {
			r.MarkOutput()
			r.appendResponseText(text)
		}
		// Tool arguments are redacted per fragment by the stream rewriter; the
		// accumulated fragments let the deferred response scan report alert
		// hits instead of silently dropping them.
		for _, tc := range choice.Delta.ToolCalls {
			r.appendResponseText(tc.Function.Arguments)
		}
	}
	if ev.Usage.PromptTokens > 0 || ev.Usage.CompletionTokens > 0 {
		r.SetUsage(ev.Usage.PromptTokens, ev.Usage.CompletionTokens)
	}
}

// ObserveJSON consumes a non-streaming response body for model/usage metadata.
func (r *Recorder) ObserveJSON(data []byte) {
	var ev struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	r.SetModel(ev.Model)
	r.SetUsage(ev.Usage.InputTokens+ev.Usage.PromptTokens, ev.Usage.OutputTokens+ev.Usage.CompletionTokens)
}

// ObserveAnthropicEvent consumes one Anthropic SSE data payload.
func (r *Recorder) ObserveAnthropicEvent(data []byte) {
	r.mu.Lock()
	r.streaming = true
	r.mu.Unlock()
	var ev struct {
		Type    string `json:"type"`
		Message struct {
			Model string `json:"model"`
			Usage struct {
				InputTokens int `json:"input_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		Usage struct {
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	switch ev.Type {
	case "message_start":
		r.SetModel(ev.Message.Model)
		r.SetUsage(ev.Message.Usage.InputTokens, 0)
	case "content_block_delta":
		switch ev.Delta.Type {
		case "", "text_delta":
			// An empty delta type is treated as text for compatibility with
			// older streams that omitted it.
			if ev.Delta.Text != "" {
				r.MarkOutput()
				r.appendResponseText(ev.Delta.Text)
			}
		case "thinking_delta":
			// Thinking is model output that the stream rewriter also scans; it
			// is accumulated here so deferred response scanning sees it too.
			r.appendResponseText(ev.Delta.Thinking)
		case "input_json_delta":
			// Tool arguments are JSON fragments: the rewriter forwards them
			// untouched, so the trace must state that they were not inspected.
			// When a deferred scan is enabled the fragments are still
			// accumulated for a post-hoc detection pass that changes nothing
			// already sent to the client.
			r.markToolArgumentsGap()
			r.appendResponseText(ev.Delta.PartialJSON)
		}
	case "message_delta":
		r.SetUsage(0, ev.Usage.OutputTokens)
	}
}
