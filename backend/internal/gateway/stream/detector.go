package stream

import (
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
)

// Detector holds back the tail of a stream so matches spanning chunks are
// never emitted partially. H = MaxLen - 1.
type Detector struct {
	c    *inspect.Compiled
	hold []byte
	h    int
}

func NewStreamDetector(c *inspect.Compiled) *Detector {
	h := 0
	if c != nil {
		if n := c.MaxLen(); n > 1 {
			h = n - 1
		}
	}
	return &Detector{c: c, h: h}
}

// Feed appends text and returns the prefix that is safe to forward, redacted.
func (d *Detector) Feed(text string) string {
	if d.c == nil {
		return text
	}
	buf := append(d.hold, text...)
	if len(buf) <= d.h {
		d.hold = append([]byte(nil), buf...)
		return ""
	}
	cut := len(buf) - d.h
	for {
		hits := d.c.ScanText(string(buf), "response")
		moved := false
		for _, hit := range hits {
			if hit.Start < cut && hit.End > cut {
				cut = hit.Start
				moved = true
				break
			}
		}
		if !moved {
			break
		}
	}
	prefix := string(buf[:cut])
	out := d.c.Redact(prefix, d.c.ScanText(prefix, "response"))
	d.hold = append([]byte(nil), buf[cut:]...)
	return out
}

// Flush returns the remaining tail, redacted.
func (d *Detector) Flush() string {
	if d.c == nil {
		return string(d.hold)
	}
	out := d.c.Redact(string(d.hold), d.c.ScanText(string(d.hold), "response"))
	d.hold = nil
	return out
}

// Reset clears buffered state between streams.
func (d *Detector) Reset() { d.hold = nil }
