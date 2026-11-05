package stream

import "testing"

func TestToolBuffer(t *testing.T) {
	b := NewToolBuffer()
	b.Add(0, `{"city":`)
	b.Add(0, `"SF"}`)
	got, ok := b.Complete(0)
	if !ok || got != `{"city":"SF"}` {
		t.Fatalf("%q %v", got, ok)
	}
}
