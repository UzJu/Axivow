package app

import (
	"context"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/transport"
)

// shutdownSequence tears down a control-stream run in a fixed order:
//
//  1. cancel the daemon context (background loops, transport workers);
//  2. wait for the background loops (discovery, event tail, OS probes);
//  3. stop transport workers and wait for an in-flight command/upgrade
//     (kill and uninstall are not cancellable OS side effects);
//  4. only then run resource closers such as Close on the local spool.
//
// Reversing this order (Go's plain defer LIFO with cancel registered first)
// would close the spool while a goroutine may still Enqueue, and could return
// from Run while a command worker is still executing.
type shutdownSequence struct {
	cancel  context.CancelFunc
	loops   *sync.WaitGroup
	client  *transport.Client
	closers []func()
}

func (s *shutdownSequence) Close() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.loops != nil {
		s.loops.Wait()
	}
	if s.client != nil {
		s.client.Stop()
	}
	for _, closeFn := range s.closers {
		if closeFn != nil {
			closeFn()
		}
	}
}
