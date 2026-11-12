package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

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

// OpenAISSERewriter redacts delta.content while preserving every other field.
// When the compiled rules cannot modify responses (nil, alert, or observe-only)
// the stream is not rewritten: with an observer it is framed and reported,
// without one it is passed through untouched.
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
			println("SSE READERR", err.Error())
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
	var delta map[string]json.RawMessage
	if err := json.Unmarshal(choices[0]["delta"], &delta); err != nil {
		s.writeRaw(ev)
		return
	}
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
			changed := false
			for i := range tcs {
				if tcs[i].Function.Arguments == "" {
					continue
				}
				args := tcs[i].Function.Arguments
				out := s.c.Redact(args, s.c.ScanText(args, "response"))
				if out != args {
					tcs[i].Function.Arguments = out
					changed = true
				}
			}
			if !changed {
				// Nothing matched: forward the upstream bytes untouched.
				s.writeRaw(ev)
				return
			}
			if b, err := json.Marshal(tcs); err == nil {
				delta["tool_calls"] = b
				if d, err := json.Marshal(delta); err == nil {
					choices[0]["delta"] = d
					if cc, err := json.Marshal(choices); err == nil {
						top["choices"] = cc
						if data, err := json.Marshal(top); err == nil {
							s.buf.WriteString("data: ")
							s.buf.Write(data)
							s.buf.WriteString("\n\n")
							return
						}
					}
				}
			}
		}
	}
	rawContent, ok := delta["content"]
	if !ok {
		s.writeRaw(ev)
		return
	}
	var content string
	if err := json.Unmarshal(rawContent, &content); err != nil {
		s.writeRaw(ev)
		return
	}
	out := s.det.Feed(content)
	if out == content {
		// No redaction and no held-back tail: keep the original event bytes so
		// newlines, key order and spacing stay exactly as upstream sent them.
		s.writeRaw(ev)
		return
	}
	delta["content"] = json.RawMessage(quote(out))
	d, err := json.Marshal(delta)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	choices[0]["delta"] = d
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
	chunk := map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": rest}}}}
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
