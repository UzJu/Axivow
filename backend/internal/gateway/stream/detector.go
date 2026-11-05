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
	// 复用 hold 的容量，避免每个 delta 都重新分配缓冲区。
	d.hold = append(d.hold, text...)
	if len(d.hold) <= d.h {
		return ""
	}
	buf := d.hold
	// 每个 delta 只做一次全量扫描：同一份 hits 同时用于确定安全切点和前缀脱敏。
	hits := d.c.ScanText(string(buf), "response")
	cut := len(buf) - d.h
	// 任何跨越 cut 的命中都把 cut 左移到命中起点；cut 左移后可能使更早的
	// 命中跨越新 cut，因此迭代到稳定。
	for {
		moved := false
		for _, hit := range hits {
			if hit.Start < cut && hit.End > cut {
				cut = hit.Start
				moved = true
			}
		}
		if !moved {
			break
		}
	}
	if cut <= 0 {
		return ""
	}
	// 命中已按 Start 升序排序；Start >= cut 的命中完全落在 hold 区，稍后处理。
	prefixHits := hits
	for i, hit := range hits {
		if hit.Start >= cut {
			prefixHits = hits[:i]
			break
		}
	}
	out := d.c.Redact(string(buf[:cut]), prefixHits)
	// 把尾部搬到缓冲区头部并复用容量。
	d.hold = append(d.hold[:0], buf[cut:]...)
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
