package egress

import (
	"fmt"
	"testing"
	"time"
)

// 缓存超过 resolverMaxEntries 时必须淘汰到上限。
func TestResolverCacheIsBounded(t *testing.T) {
	r := NewResolver(time.Hour)
	now := time.Now()
	r.now = func() time.Time { return now }
	for i := 0; i < 400; i++ {
		r.cache[fmt.Sprintf("host-%d", i)] = cacheEntry{expires: now.Add(time.Hour)}
	}
	r.PurgeExpired(now)
	if len(r.cache) > resolverMaxEntries {
		t.Fatalf("cache=%d 超过 %d", len(r.cache), resolverMaxEntries)
	}
}

// 过期条目必须被清除，未过期条目保留。
func TestResolverPurgeExpiredDropsStaleEntries(t *testing.T) {
	r := NewResolver(time.Hour)
	now := time.Now()
	r.cache["expired"] = cacheEntry{expires: now.Add(-time.Second)}
	r.cache["fresh"] = cacheEntry{expires: now.Add(time.Hour)}

	removed := r.PurgeExpired(now)
	if removed != 1 {
		t.Fatalf("removed=%d", removed)
	}
	if _, ok := r.cache["expired"]; ok {
		t.Fatal("过期条目未删除")
	}
	if _, ok := r.cache["fresh"]; !ok {
		t.Fatal("新鲜条目被误删")
	}
}

// Manager 维护入口必须清理其 resolver 缓存。
func TestManagerPurgeResolvedCache(t *testing.T) {
	m := NewManager(nil)
	now := time.Now()
	m.resolver.mu.Lock()
	m.resolver.cache["expired"] = cacheEntry{expires: now.Add(-time.Second)}
	m.resolver.cache["fresh"] = cacheEntry{expires: now.Add(time.Hour)}
	m.resolver.mu.Unlock()
	if removed := m.PurgeResolvedCache(now); removed != 1 {
		t.Fatalf("removed=%d", removed)
	}
	m.resolver.mu.Lock()
	defer m.resolver.mu.Unlock()
	if len(m.resolver.cache) != 1 {
		t.Fatalf("cache=%d", len(m.resolver.cache))
	}
	var nilManager *Manager
	if got := nilManager.PurgeResolvedCache(now); got != 0 {
		t.Fatalf("nil manager removed=%d", got)
	}
}
