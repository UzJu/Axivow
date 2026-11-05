// Package metrics exposes a minimal Prometheus text endpoint without
// third-party dependencies.
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var latencyBuckets = []float64{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000}

// Queue names reported by SetQueueDropped.
const (
	QueueCapture = "capture"
	QueueTrace   = "trace"
	QueueEvents  = "events"
	QueueAudit   = "audit"
)

// queueNames always appears in the exposition so a queue that has not dropped
// anything still reports 0.
var queueNames = []string{QueueCapture, QueueTrace, QueueEvents, QueueAudit}

type histogram struct {
	counts []uint64
	sum    float64
	total  uint64
}

type Registry struct {
	mu       sync.Mutex
	counters map[string]uint64
	hists    map[string]*histogram
	queues   map[string]uint64
}

func New() *Registry {
	return &Registry{
		counters: map[string]uint64{},
		hists:    map[string]*histogram{},
		queues:   map[string]uint64{},
	}
}

func (r *Registry) IncRequest(route string, status int) {
	r.inc(fmt.Sprintf("gateway_requests_total{route=%q,status=%q}", route, strconv.Itoa(status)))
}

func (r *Registry) IncDetect(rule, action string) {
	r.inc(fmt.Sprintf("gateway_detections_total{rule=%q,action=%q}", rule, action))
}

func (r *Registry) IncAuditDropped() { r.inc("gateway_audit_dropped_total") }

// SetQueueDropped stores the cumulative number of items dropped by one async
// queue. Sinks own the counter; the registry only samples it, so the value is
// exposed as a gauge even though the underlying count is monotonic.
func (r *Registry) SetQueueDropped(queue string, value uint64) {
	r.mu.Lock()
	r.queues[queue] = value
	r.mu.Unlock()
}

func (r *Registry) inc(key string) {
	r.mu.Lock()
	r.counters[key]++
	r.mu.Unlock()
}

func (r *Registry) ObserveLatency(route string, d time.Duration) {
	ms := float64(d) / float64(time.Millisecond)
	key := fmt.Sprintf("gateway_latency_ms{route=%q}", route)
	r.mu.Lock()
	h := r.hists[key]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(latencyBuckets))}
		r.hists[key] = h
	}
	h.total++
	h.sum += ms
	for i, b := range latencyBuckets {
		if ms <= b {
			h.counts[i]++
		}
	}
	r.mu.Unlock()
}

func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		var b strings.Builder
		r.mu.Lock()
		keys := make([]string, 0, len(r.counters))
		for k := range r.counters {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s %d\n", k, r.counters[k])
		}
		hkeys := make([]string, 0, len(r.hists))
		for k := range r.hists {
			hkeys = append(hkeys, k)
		}
		sort.Strings(hkeys)
		for _, k := range hkeys {
			h := r.hists[k]
			name, labels := splitKey(k)
			for i, bucket := range latencyBuckets {
				le := strconv.FormatFloat(bucket, 'f', -1, 64)
				if labels == "" {
					fmt.Fprintf(&b, "%s_bucket{le=%q} %d\n", name, le, h.counts[i])
				} else {
					fmt.Fprintf(&b, "%s_bucket{%s,le=%q} %d\n", name, labels, le, h.counts[i])
				}
			}
			if labels == "" {
				fmt.Fprintf(&b, "%s_count %d\n%s_sum %g\n", name, h.total, name, h.sum)
			} else {
				fmt.Fprintf(&b, "%s_count{%s} %d\n%s_sum{%s} %g\n", name, labels, h.total, name, labels, h.sum)
			}
		}
		fmt.Fprint(&b, "# HELP gateway_queue_dropped_total Cumulative items dropped by each gateway async queue, sampled from the sink's Dropped() counter; exposed as a gauge because the registry only mirrors it.\n")
		fmt.Fprint(&b, "# TYPE gateway_queue_dropped_total gauge\n")
		qnames := make([]string, 0, len(queueNames)+len(r.queues))
		seen := make(map[string]struct{}, len(queueNames)+len(r.queues))
		for _, name := range queueNames {
			qnames = append(qnames, name)
			seen[name] = struct{}{}
		}
		for name := range r.queues {
			if _, ok := seen[name]; !ok {
				qnames = append(qnames, name)
			}
		}
		sort.Strings(qnames)
		for _, name := range qnames {
			fmt.Fprintf(&b, "gateway_queue_dropped_total{queue=%q} %d\n", name, r.queues[name])
		}
		r.mu.Unlock()
		_, _ = w.Write([]byte(b.String()))
	})
}

func splitKey(k string) (name, labels string) {
	i := strings.IndexByte(k, '{')
	if i < 0 {
		return k, ""
	}
	return k[:i], strings.TrimSuffix(k[i+1:], "}")
}
