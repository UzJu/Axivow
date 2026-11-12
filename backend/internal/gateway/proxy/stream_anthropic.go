package proxy

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/stream"
)

// AnthropicSSERewriter redacts content_block_delta payloads for text_delta
// ("text") and thinking_delta ("thinking"). Tool arguments arrive as
// input_json_delta JSON fragments and are forwarded untouched: rewriting a
// fragment would corrupt the JSON, so the recorder marks that coverage gap
// instead. When the compiled rules cannot modify responses (nil, alert, or
// observe-only) the stream is not rewritten: with an observer it is framed and
// reported, without one it is passed through untouched.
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
	return &anthropicRewriter{
		fr:       stream.NewFramer(r, maxEvent),
		det:      stream.NewStreamDetector(c),
		thinkDet: stream.NewStreamDetector(c),
		observe:  obs,
	}
}

type anthropicRewriter struct {
	fr       *stream.Framer
	det      *stream.Detector
	thinkDet *stream.Detector
	observe  func([]byte)
	buf      bytes.Buffer
	done     bool
	// textIndex/thinkIndex remember the last content block index each delta
	// type was seen for, so flushed tails land in the right block.
	textIndex  int
	thinkIndex int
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
	switch dt {
	case "text_delta":
		s.textIndex = deltaIndex(top)
		s.rewriteDelta(ev, top, delta, "text", s.det)
	case "thinking_delta":
		s.thinkIndex = deltaIndex(top)
		s.rewriteDelta(ev, top, delta, "thinking", s.thinkDet)
	default:
		// input_json_delta (tool arguments) is a JSON fragment stream: replacing
		// text inside a fragment would produce invalid JSON, so it is forwarded
		// untouched and reported as a coverage gap by the recorder.
		s.writeRaw(ev)
	}
}

// deltaIndex returns the content block index of an event, defaulting to 0 so a
// missing index keeps the historical flush shape.
func deltaIndex(top map[string]json.RawMessage) int {
	var idx int
	if err := json.Unmarshal(top["index"], &idx); err != nil {
		return 0
	}
	return idx
}

// rewriteDelta feeds one delta field through the stream detector. When nothing
// was rewritten and no tail is held back, the upstream bytes are forwarded
// exactly as framed.
func (s *anthropicRewriter) rewriteDelta(ev stream.Event, top, delta map[string]json.RawMessage, field string, det *stream.Detector) {
	var text string
	if err := json.Unmarshal(delta[field], &text); err != nil {
		s.writeRaw(ev)
		return
	}
	out := det.Feed(text)
	if out == text {
		s.writeRaw(ev)
		return
	}
	delta[field] = json.RawMessage(quote(out))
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
	if rest := s.det.Flush(); rest != "" {
		s.writeSyntheticDelta("text_delta", "text", s.textIndex, rest)
	}
	if rest := s.thinkDet.Flush(); rest != "" {
		s.writeSyntheticDelta("thinking_delta", "thinking", s.thinkIndex, rest)
	}
}

// writeSyntheticDelta emits a held-back tail before the terminating event; SDKs
// stop at content_block_stop/message_stop, so the tail would otherwise be lost.
func (s *anthropicRewriter) writeSyntheticDelta(deltaType, field string, index int, value string) {
	data, _ := json.Marshal(map[string]any{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]any{"type": deltaType, field: value},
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
