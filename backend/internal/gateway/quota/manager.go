package quota

import (
	"context"
	"sync"
	"time"
)

// Manager enforces per-key RPM and TPM with token buckets. Quotas are per
// gateway instance; multi-replica deployments split the allowance per process.
type Manager struct {
	mu      sync.Mutex
	rpm     int
	tpm     int
	buckets map[string]*bucket
}

type bucket struct {
	reqTokens float64
	reqLast   time.Time
	tokTokens float64
	tokLast   time.Time
}

func NewManager(rpm, tpm int) *Manager {
	if rpm <= 0 {
		rpm = 60
	}
	if tpm <= 0 {
		tpm = rpm * 1000
	}
	return &Manager{rpm: rpm, tpm: tpm, buckets: map[string]*bucket{}}
}

// Reserve charges one request and its estimated tokens. It returns false when
// either the request or token bucket is exhausted.
func (m *Manager) Reserve(keyID string, tokens int, now time.Time) bool {
	if tokens < 1 {
		tokens = 1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.bucket(keyID, now)
	refillReq(b, now, float64(m.rpm), float64(m.rpm))
	refillTok(b, now, float64(m.tpm), float64(m.tpm))
	if b.reqTokens < 1 || b.tokTokens < float64(tokens) {
		return false
	}
	b.reqTokens--
	b.tokTokens -= float64(tokens)
	return true
}

// Settle reconciles a reservation with actual usage. actual <= 0 keeps the
// reservation as charged (usage unknown); a lower actual refunds the
// difference, a higher one charges the extra.
func (m *Manager) Settle(keyID string, reserved, actual int) {
	if actual <= 0 || actual == reserved {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.buckets[keyID]
	if !ok {
		return
	}
	b.tokTokens += float64(reserved - actual)
	if b.tokTokens > float64(m.tpm) {
		b.tokTokens = float64(m.tpm)
	}
}

func (m *Manager) bucket(key string, now time.Time) *bucket {
	b, ok := m.buckets[key]
	if !ok {
		b = &bucket{reqTokens: float64(m.rpm), reqLast: now, tokTokens: float64(m.tpm), tokLast: now}
		m.buckets[key] = b
	}
	return b
}

func refillReq(b *bucket, now time.Time, ratePerSecond, cap float64) {
	b.reqTokens += now.Sub(b.reqLast).Seconds() * ratePerSecond / 60
	if b.reqTokens > cap {
		b.reqTokens = cap
	}
	b.reqLast = now
}

func refillTok(b *bucket, now time.Time, ratePerSecond, cap float64) {
	b.tokTokens += now.Sub(b.tokLast).Seconds() * ratePerSecond / 60
	if b.tokTokens > cap {
		b.tokTokens = cap
	}
	b.tokLast = now
}

// Limiter is the interface the auth middleware depends on.
type Limiter interface {
	Reserve(keyID string, tokens int, now time.Time) bool
	Settle(keyID string, reserved, actual int)
}

// Reservation carries the charge applied to a key so the pipeline can settle
// it against actual token usage after the response.
type Reservation struct {
	KeyID  string
	Tokens int
	settle func(keyID string, reserved, actual int)
}

func NewReservation(keyID string, tokens int, l Limiter) *Reservation {
	return &Reservation{KeyID: keyID, Tokens: tokens, settle: l.Settle}
}

// Settle reconciles usage. actual <= 0 leaves the reservation unchanged.
func (r *Reservation) Settle(actual int) {
	if r == nil || r.settle == nil {
		return
	}
	r.settle(r.KeyID, r.Tokens, actual)
}

type ctxKey struct{}

func WithReservation(ctx context.Context, r *Reservation) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

func ReservationFromContext(ctx context.Context) (*Reservation, bool) {
	r, ok := ctx.Value(ctxKey{}).(*Reservation)
	return r, ok
}
