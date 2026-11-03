// Package quota provides a per-instance token-bucket limiter.
package quota

import (
	"sync"
	"time"
)

type Limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func New(rpm int) *Limiter {
	if rpm <= 0 {
		rpm = 60
	}
	rate := float64(rpm) / 60.0
	return &Limiter{rate: rate, burst: float64(rpm), tokens: float64(rpm), last: time.Now()}
}

// Allow consumes one token. It refills at rate tokens/second up to burst.
func (l *Limiter) Allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() {
		l.last = now
	}
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}
