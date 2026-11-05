package proxy

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/stream"
)

// AnthropicSSERewriter redacts content_block_delta.text_delta events. When the
// compiled rules cannot modify responses (nil, alert, or observe-only) the
// stream is not rewritten: with an observer it is framed and reported, without
// one it is passed through untouched.
func AnthropicSSERewriter(r io.Reader, c *inspect.Compiled, maxEvent int, observe ...func([]byte)) io.ReadCloser {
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
	return &anthropicRewriter{fr: stream.NewFramer(r, maxEvent), det: stream.NewStreamDetector(c), observe: obs}
}

type anthropicRewriter struct {
	fr      *stream.Framer
	det     *stream.Detector
	observe func([]byte)
	buf     bytes.Buffer
	done    bool
}

func (s *anthropicRewriter) Read(p []byte) (int, error) {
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
			return 0, err
		}
		s.handle(ev)
	}
	return s.buf.Read(p)
}

func (s *anthropicRewriter) Close() error { return nil }

func (s *anthropicRewriter) handle(ev stream.Event) {
	if s.observe != nil {
		s.observe(ev.Data)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(ev.Data, &top); err != nil {
		s.writeRaw(ev)
		return
	}
	var typ string
	_ = json.Unmarshal(top["type"], &typ)
	if typ == "content_block_stop" || typ == "message_stop" {
		// Deliver the held tail inside the block; SDKs stop at these events.
		s.emitFlush()
	}
	if typ != "content_block_delta" {
		s.writeRaw(ev)
		return
	}
	var delta map[string]json.RawMessage
	if err := json.Unmarshal(top["delta"], &delta); err != nil {
		s.writeRaw(ev)
		return
	}
	var dt string
	_ = json.Unmarshal(delta["type"], &dt)
	if dt != "text_delta" {
		s.writeRaw(ev)
		return
	}
	var text string
	if err := json.Unmarshal(delta["text"], &text); err != nil {
		s.writeRaw(ev)
		return
	}
	out := s.det.Feed(text)
	if out == text {
		// Nothing redacted and no held-back tail: forward the original event
		// bytes so framing, key order and spacing stay unchanged.
		s.writeRaw(ev)
		return
	}
	delta["text"] = json.RawMessage(quote(out))
	d, err := json.Marshal(delta)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	top["delta"] = d
	data, err := json.Marshal(top)
	if err != nil {
		s.writeRaw(ev)
		return
	}
	s.writeEvent(ev.Type, data)
}

func (s *anthropicRewriter) emitFlush() {
	rest := s.det.Flush()
	if rest == "" {
		return
	}
	data, _ := json.Marshal(map[string]any{
		"type":  "content_block_delta",
		"index": 0,
		"delta": map[string]any{"type": "text_delta", "text": rest},
	})
	s.writeEvent("content_block_delta", data)
}

func (s *anthropicRewriter) writeEvent(typ string, data []byte) {
	if typ != "" {
		s.buf.WriteString("event: ")
		s.buf.WriteString(typ)
		s.buf.WriteString("\n")
	}
	s.buf.WriteString("data: ")
	s.buf.Write(data)
	s.buf.WriteString("\n\n")
}

func (s *anthropicRewriter) writeRaw(ev stream.Event) {
	if len(ev.Raw) > 0 {
		s.buf.Write(ev.Raw)
		return
	}
	s.writeEvent(ev.Type, ev.Data)
}
