package spool

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentAppendAckPending(t *testing.T) {
	s, err := OpenFileSpoolWithOptions(t.TempDir(), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var published atomic.Uint64
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ev, err := s.AppendFunc(func(uint64) []byte { return []byte("e") })
				if err != nil {
					t.Errorf("append: %v", err)
					return
				}
				for {
					cur := published.Load()
					if ev.Sequence <= cur || published.CompareAndSwap(cur, ev.Sequence) {
						break
					}
				}
			}
		}()
	}
	wg.Add(1)
	go func() { // 只 ACK 已成功入队的最高序号
		defer wg.Done()
		for i := 0; i < 200; i++ {
			if p := published.Load(); p > 0 {
				if err := s.Ack(p); err != nil && !errors.Is(err, ErrAckOutOfRange) {
					t.Errorf("ack: %v", err)
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Add(2)
	for r := 0; r < 2; r++ {
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if _, err := s.Pending(0, 32); err != nil {
					t.Errorf("pending: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
