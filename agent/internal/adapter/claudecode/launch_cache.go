package claudecode

import (
	"context"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// defaultLaunchCacheEntries bounds the number of verified launch images kept by
// a long-lived helper. Entries are keyed by the full validated process instance
// and file identity, so a bounded table only affects reuse, never correctness.
const defaultLaunchCacheEntries = 64

// launchCacheKey covers the verified process instance (boot, uid, pid, start
// time), the selected release layout, and the complete file identity observed
// through the kernel. Any change in these fields must miss the cache.
type launchCacheKey struct {
	boot    string
	uid     int
	pid     int
	started int64
	release string
	path    string

	dev       uint64
	ino       uint64
	size      int64
	mtimeSec  int64
	mtimeNsec int64
	ctimeSec  int64
	ctimeNsec int64
	mode      uint32
}

type launchCacheEntry struct {
	image runtime.LaunchImage
}

type launchComputeCall struct {
	done  chan struct{}
	image *runtime.LaunchImage
}

// LaunchImageCache reuses verifiably unchanged executable digests across hook
// invocations and coalesces concurrent computations for the same identity.
// Callers must re-run process/file/ancestry validation before and after reading
// an entry; this cache only deduplicates the expensive full-file hash.
type LaunchImageCache struct {
	mu       sync.Mutex
	entries  map[launchCacheKey]launchCacheEntry
	inflight map[launchCacheKey]*launchComputeCall
	max      int
}

// NewLaunchImageCache returns an empty cache safe for concurrent use.
func NewLaunchImageCache() *LaunchImageCache {
	return &LaunchImageCache{
		entries:  make(map[launchCacheKey]launchCacheEntry),
		inflight: make(map[launchCacheKey]*launchComputeCall),
		max:      defaultLaunchCacheEntries,
	}
}

// compute returns a cached image for key, waits for an in-flight computation of
// the same key, or executes fn once. Failed computations (nil) are never
// cached so a transient verification failure cannot poison later requests.
func (c *LaunchImageCache) compute(ctx context.Context, key launchCacheKey, deadline time.Time, fn func() *runtime.LaunchImage) *runtime.LaunchImage {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil
	}
	if c == nil {
		result := fn()
		if ctx.Err() != nil {
			return nil
		}
		return result
	}
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		image := entry.image
		c.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		return &image
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		return waitLaunchCall(ctx, call, deadline)
	}
	call := &launchComputeCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	image := fn()
	if ctx.Err() != nil {
		image = nil
	}

	c.mu.Lock()
	delete(c.inflight, key)
	if image != nil {
		c.storeLocked(key, *image)
	}
	call.image = image
	close(call.done)
	c.mu.Unlock()
	return image
}

func waitLaunchCall(ctx context.Context, call *launchComputeCall, deadline time.Time) *runtime.LaunchImage {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(0)
	timer.Stop()
	var timeout <-chan time.Time
	if !deadline.IsZero() {
		if remaining := time.Until(deadline); remaining > 0 {
			timer = time.NewTimer(remaining)
			defer timer.Stop()
			timeout = timer.C
		} else {
			select {
			case <-call.done:
			default:
				return nil
			}
		}
	}
	select {
	case <-call.done:
	case <-ctx.Done():
		return nil
	case <-timeout:
		return nil
	}
	if call.image == nil {
		return nil
	}
	image := *call.image
	return &image
}

func (c *LaunchImageCache) storeLocked(key launchCacheKey, image runtime.LaunchImage) {
	if c.max <= 0 {
		c.max = defaultLaunchCacheEntries
	}
	// A reused PID necessarily has a different start time; drop the stale
	// instance so it cannot occupy the bounded table.
	for existing := range c.entries {
		if existing.boot == key.boot && existing.uid == key.uid && existing.pid == key.pid && existing.started != key.started {
			delete(c.entries, existing)
		}
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= c.max {
		for evict := range c.entries {
			delete(c.entries, evict)
			break
		}
	}
	c.entries[key] = launchCacheEntry{image: image}
}

func (c *LaunchImageCache) invalidate(key launchCacheKey) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}
