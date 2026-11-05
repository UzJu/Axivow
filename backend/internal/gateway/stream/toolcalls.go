package stream

import "strings"

// ToolBuffer accumulates streamed tool-call arguments by index.
type ToolBuffer struct {
	items map[int]*strings.Builder
}

func NewToolBuffer() *ToolBuffer { return &ToolBuffer{items: map[int]*strings.Builder{}} }

func (b *ToolBuffer) Add(index int, fragment string) {
	if b.items[index] == nil {
		b.items[index] = &strings.Builder{}
	}
	b.items[index].WriteString(fragment)
}

func (b *ToolBuffer) Complete(index int) (string, bool) {
	sb, ok := b.items[index]
	if !ok {
		return "", false
	}
	delete(b.items, index)
	return sb.String(), true
}

func (b *ToolBuffer) FlushAll() map[int]string {
	out := make(map[int]string, len(b.items))
	for i, sb := range b.items {
		out[i] = sb.String()
	}
	b.items = map[int]*strings.Builder{}
	return out
}
