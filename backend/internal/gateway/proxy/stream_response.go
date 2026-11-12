package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/stream"
)

// Options customizes response handling.
type Options struct {
	// SSEWrap wraps a text/event-stream body for the matched route. Return
	// nil to pass through.
	SSEWrap func(ctx context.Context, route routing.Route, r io.Reader) io.ReadCloser
	// Credential resolves the upstream credential for a provider. An empty
	// header/value means no injection. An error fails the request closed
	// instead of falling back to the client's own provider key.
	Credential func(ctx context.Context, providerID string) (header, value string, err error)
	// InspectJSON rewrites a non-streaming JSON response. blocked fails the
	// response closed (403) instead of forwarding model output unchecked.
	InspectJSON func(ctx context.Context, body []byte) (out []byte, blocked bool, err error)
	// Strict buffers and rewrites the whole response for strict routes.
	// blocked fails the response closed (403) before any response byte is
	// written; the returned body is ignored in that case.
	Strict    func([]byte) (out []byte, blocked bool, err error)
	StrictMax int64
	// StrictSem bounds concurrent strict buffering (limits.maxConcurrentStrict).
	// A full channel fails the response closed with 503
	// strict_capacity_exceeded before any response byte is written. nil disables
	// the limit.
	StrictSem chan struct{}
	// JSONMax bounds non-streaming JSON response inspection
	// (limits.maxResponseBufferBytes). It does not affect StrictMax, which
	// remains the strict-route buffering limit. <=0 means 4MiB.
	JSONMax int64
	// ResponsePolicy enables fail-closed response inspection. When true, a
	// response that cannot be inspected (any Content-Encoding, oversized JSON,
	// compressed SSE) fails with 502 response_not_inspectable instead of being
	// replayed unchecked. When false the response is passed through as-is and no
	// inspection is claimed.
	ResponsePolicy bool
}

// OpenAISSERewriter redacts chat `choices[].delta.content` and legacy
// `/v1/completions` `choices[].text` while preserving every other field. Both
// shapes share one streaming detector holdback; an OpenAI response stream is
// one shape, not both. When the compiled rules cannot modify responses (nil,
// alert, or observe-only) the stream is not rewritten: with an observer it is
// framed and reported, without one it is passed through untouched.
func OpenAISSERewriter(r io.Reader, c *inspect.Compiled, maxEvent int, observe ...func([]byte)) io.ReadCloser {
	var obs func([]byte)
	if len(observe) > 0 {
		obs = observe[0]
	}
	if !c.HasRedaction("response") {
		if obs == nil {
			return io.NopCloser(r)
		}
		return &observeReader{fr: stream.NewFramer(r, maxEvent), observe: obs}
	}
	return &sseRewriter{fr: stream.NewFramer(r, maxEvent), det: stream.NewStreamDetector(c), c: c, observe: obs}
}

type sseRewriter struct {
	fr      *stream.Framer
	det     *stream.Detector
	c       *inspect.Compiled
	observe func([]byte)
	buf     bytes.Buffer
	done    bool
	// legacy marks a `/v1/completions` stream that carries choices[].text
	// instead of chat delta.content. The held-back tail must be flushed in the
	// same shape, and legacyIndex keeps the upstream choice index for it.
	legacy      bool
	legacyIndex int
}

// observeReader forwards SSE bytes untouched while reporting each event, for
// routes with no active redaction rules.
type observeReader struct {
	fr      *stream.Framer
	observe func([]byte)
	buf     bytes.Buffer
	done    bool
}

func (o *observeReader) Read(p []byte) (int, error) {
	for o.buf.Len() == 0 {
		ev, err := o.fr.Next()
		if err != nil {
			if err == io.EOF {
				return 0, io.EOF
			}
			return 0, err
		}
		if string(bytes.TrimSpace(ev.Data)) != "[DONE]" {
			o.observe(ev.Data)
		}
		if len(ev.Raw) > 0 {
			o.buf.Write(ev.Raw)
		} else {
			o.buf.WriteString("data: ")
			o.buf.Write(ev.Data)
			o.buf.WriteString("\n\n")
		}
	}
	return o.buf.Read(p)
}

func (o *observeReader) Close() error { return nil }

func (s *sseRewriter) Read(p []byte) (int, error) {
	for s.buf.Len() == 0 {
		ev, err := s.fr.Next()
		if err != nil {
			if err == io.EOF {
				if !s.done {
					s.done = true
					s.emitFlush()
					continue
				}
				return 0, io.EOF
			}
			slog.Warn("gateway SSE read error", "error", err)
			return 0, err
		}
		s.handle(ev)
	}
	return s.buf.Read(p)
}

func (s *sseRewriter) Close() error { return nil }

func (s *sseRewriter) handle(ev stream.Event) {
	if s.observe != nil && string(bytes.TrimSpace(ev.Data)) != "[DONE]" {
		s.observe(ev.Data)
	}
	if string(bytes.TrimSpace(ev.Data)) == "[DONE]" {
		// Flush before the sentinel: SDKs stop reading at [DONE], so a tail
		// emitted afterwards would be lost.
		s.emitFlush()
		s.buf.WriteString("data: [DONE]\n\n")
		return
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(ev.Data, &top); err != nil {
		s.writeRaw(ev)
		return
	}
	var choices []map[string]json.RawMessage
	if err := json.Unmarshal(top["choices"], &choices); err != nil || len(choices) == 0 {
		s.writeRaw(ev)
		return
	}
	choice := choices[0]
	if _, ok := choice["delta"]; ok {
		s.handleChat(ev, top, choices, choice)
		return
	}
	s.handleLegacyText(ev, top, choices, choice)
}

// handleChat rewrites chat-completions events: tool-call arguments are scanned
// per fragment, delta.content goes through the streaming holdback detector,
// and any legacy text field carried by the same (malformed) event is statelessly
// redacted as a safety net. Every field is processed before deciding whether to
// reserialize the event, so a changed event is rebuilt once.
func (s *sseRewriter) handleChat(ev stream.Event, top map[string]json.RawMessage, choices []map[string]json.RawMessage, choice map[string]json.RawMessage) {
	var delta map[string]json.RawMessage
	if err := json.Unmarshal(choice["delta"], &delta); err != nil {
		s.writeRaw(ev)
		return
	}
	changed := false
	if rawTC, ok := delta["tool_calls"]; ok {
		var tcs []struct {
			Index    int    `json:"index"`
			ID       string `json:"id,omitempty"`
			Type     string `json:"type,omitempty"`
			Function struct {
				Name      string `json:"name,omitempty"`
				Arguments string `json:"arguments,omitempty"`
			} `json:"function"`
		}
		if json.Unmarshal(rawTC, &tcs) == nil && len(tcs) > 0 {
			tcChanged := false
			for i := range tcs {
				if tcs[i].Function.Arguments == "" {
					continue
				}
				args := tcs[i].Function.Arguments
				out := s.c.Redact(args, s.c.ScanText(args, "response"))
				if out != args {
					tcs[i].Function.Arguments = out
					tcChanged = true
				}
			}
			if tcChanged {
				if b, err := json.Marshal(tcs); err == nil {
					delta["tool_calls"] = b
					changed = true
				}
			}
		}
	}
	if rawContent, ok := delta["content"]; ok {
		var content string
		if err := json.Unmarshal(rawContent, &content); err == nil {
			out := s.det.Feed(content)
			if out != content {
				delta["content"] = json.RawMessage(quote(out))
				changed = true
			}
		}
	}
	// A stream never mixes chat deltas with legacy text, so text here can only
	// come from a malformed event. Redact it statelessly (no holdback) rather
	// than mixing it into the content holdback buffer.
	if rawText, ok := choice["text"]; ok {
		var text string
		if err := json.Unmarshal(rawText, &text); err == nil {
			if out := s.c.Redact(text, s.c.ScanText(text, "response")); out != text {
				choice["text"] = json.RawMessage(quote(out))
				changed = true
			}
		}
	}
	if !changed {
		// No redaction and no held-back tail: keep the original event bytes so
		// newlines, key order and spacing stay exactly as upstream sent them.
		s.writeRaw(ev)
		return
	}
	d, err := json.Marshal(delta)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	choice["delta"] = d
	choices[0] = choice
	c, err := json.Marshal(choices)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	top["choices"] = c
	data, err := json.Marshal(top)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	s.buf.WriteString("data: ")
	s.buf.Write(data)
	s.buf.WriteString("\n\n")
}

// handleLegacyText rewrites legacy /v1/completions events, which stream model
// output as choices[0].text with no delta. It uses the same detector holdback
// as chat delta.content, so a sensitive value split across events is still
// recognized. Only choices[0] is scanned, matching the chat path.
func (s *sseRewriter) handleLegacyText(ev stream.Event, top map[string]json.RawMessage, choices []map[string]json.RawMessage, choice map[string]json.RawMessage) {
	rawText, ok := choice["text"]
	if !ok {
		s.writeRaw(ev)
		return
	}
	var text string
	if err := json.Unmarshal(rawText, &text); err != nil {
		s.writeRaw(ev)
		return
	}
	s.legacy = true
	if rawIndex, ok := choice["index"]; ok {
		var idx int
		if json.Unmarshal(rawIndex, &idx) == nil {
			s.legacyIndex = idx
		}
	}
	out := s.det.Feed(text)
	if out == text {
		// No redaction and no held-back tail: forward the upstream bytes
		// untouched.
		s.writeRaw(ev)
		return
	}
	choice["text"] = json.RawMessage(quote(out))
	choices[0] = choice
	c, err := json.Marshal(choices)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	top["choices"] = c
	data, err := json.Marshal(top)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	s.buf.WriteString("data: ")
	s.buf.Write(data)
	s.buf.WriteString("\n\n")
}

func (s *sseRewriter) emitFlush() {
	rest := s.det.Flush()
	if rest == "" {
		return
	}
	// Legacy completions clients read choices[].text; a chat-shaped delta flush
	// would be dropped by those SDKs, so the tail is emitted in stream shape.
	var chunk any
	if s.legacy {
		chunk = map[string]any{"choices": []any{map[string]any{"index": s.legacyIndex, "text": rest, "finish_reason": nil}}}
	} else {
		chunk = map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": rest}}}}
	}
	data, _ := json.Marshal(chunk)
	s.buf.WriteString("data: ")
	s.buf.Write(data)
	s.buf.WriteString("\n\n")
}

func (s *sseRewriter) writeRaw(ev stream.Event) {
	if len(ev.Raw) > 0 {
		s.buf.Write(ev.Raw)
		return
	}
	s.buf.WriteString("data: ")
	s.buf.Write(ev.Data)
	s.buf.WriteString("\n\n")
}

func quote(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return string(bytes.TrimRight(buf.Bytes(), "\n"))
}
