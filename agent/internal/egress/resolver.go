package egress

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

// resolverMaxEntries bounds the in-memory DNS cache. Model hosts are few; the
// cap only protects against repeated random hostnames growing the map forever.
const resolverMaxEntries = 256

type cacheEntry struct {
	addrs   []netip.Addr
	expires time.Time
}

// Resolver resolves model hosts without going through the hosts file that this
// package is about to rewrite. On Unix it dials the upstream nameserver read
// from /etc/resolv.conf directly; on Windows it falls back to the system
// resolver, which means a previously written hosts block can poison refreshes.
type Resolver struct {
	mu       sync.Mutex
	cache    map[string]cacheEntry
	upstream string
	ttl      time.Duration
	now      func() time.Time
}

// NewResolver builds a resolver with a bounded cache.
func NewResolver(ttl time.Duration) *Resolver {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &Resolver{
		cache:    map[string]cacheEntry{},
		upstream: upstreamDNS(),
		ttl:      ttl,
		now:      time.Now,
	}
}

// Resolve returns cached addresses when fresh, otherwise resolves and caches.
func (r *Resolver) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	host = NormalizeHost(host)
	if host == "" {
		return nil, nil
	}
	now := r.now()
	r.mu.Lock()
	if entry, ok := r.cache[host]; ok {
		if now.Before(entry.expires) {
			addrs := append([]netip.Addr(nil), entry.addrs...)
			r.mu.Unlock()
			return addrs, nil
		}
		// 过期条目在重新解析前删除，避免缓存里长期堆积失效主机。
		delete(r.cache, host)
	}
	r.mu.Unlock()

	addrs, err := r.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.cache[host] = cacheEntry{addrs: addrs, expires: r.now().Add(r.ttl)}
	r.mu.Unlock()
	r.PurgeExpired(r.now())
	return append([]netip.Addr(nil), addrs...), nil
}

// PurgeExpired drops expired entries and enforces resolverMaxEntries. When the
// cache is still over the cap after expiry, the entries closest to expiry are
// evicted first. It returns how many entries were removed.
func (r *Resolver) PurgeExpired(now time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for host, entry := range r.cache {
		if !now.Before(entry.expires) {
			delete(r.cache, host)
			removed++
		}
	}
	if len(r.cache) <= resolverMaxEntries {
		return removed
	}
	type ranked struct {
		host    string
		expires time.Time
	}
	items := make([]ranked, 0, len(r.cache))
	for host, entry := range r.cache {
		items = append(items, ranked{host: host, expires: entry.expires})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].expires.Equal(items[j].expires) {
			return items[i].host < items[j].host
		}
		return items[i].expires.Before(items[j].expires)
	})
	for _, it := range items[:len(items)-resolverMaxEntries] {
		delete(r.cache, it.host)
		removed++
	}
	return removed
}

// PurgeResolvedCache runs the DNS cache expiry sweep for a Manager's resolver.
// It lives here so the maintenance loop can bound the cache without exposing
// the resolver itself.
func (m *Manager) PurgeResolvedCache(now time.Time) int {
	if m == nil || m.resolver == nil {
		return 0
	}
	return m.resolver.PurgeExpired(now)
}

func (r *Resolver) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	resolver := net.DefaultResolver
	if r.upstream != "" {
		upstream := r.upstream
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				dialer := net.Dialer{Timeout: 3 * time.Second}
				return dialer.DialContext(ctx, "udp", upstream)
			},
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(ips))
	seen := map[netip.Addr]bool{}
	for _, ip := range ips {
		if ip.IsUnspecified() || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	return out, nil
}
