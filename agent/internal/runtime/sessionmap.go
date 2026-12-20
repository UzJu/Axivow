package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/probefactory"
)

// 产品标识与 session PID 记录一起保存；旧记录缺省按 claude-code 解释。
const (
	ProductClaudeCode = "claude-code"
	ProductCodex      = "codex"
	ProductCursor     = "cursor"
	ProductQoder      = "qoder"
	ProductQoderCN    = "qoder-cn"
	ProductHermes     = "hermes"
)

const DefaultSessionProduct = ProductClaudeCode

// PIDKind 描述记录指向的进程类型。
const (
	PIDKindHook   = "hook"
	PIDKindClient = "client"
)

// SessionPID maps a session to its producing processes. PID/PIDKind/ObservedAt
// are the legacy Kill Switch target (fresh client, else hook); HookPID and
// ClientPID are kept separate so hook writes preserve client/negative caches.
type SessionPID struct {
	SessionID                string     `json:"session_id"`
	Product                  string     `json:"product,omitempty"`
	PID                      int        `json:"pid"`
	PIDKind                  string     `json:"pid_kind,omitempty"`
	ObservedAt               time.Time  `json:"observed_at"`
	LastResolveFailedAt      *time.Time `json:"last_resolve_failed_at,omitempty"`
	LastResolveFailedHookPID int        `json:"last_resolve_failed_hook_pid,omitempty"`
	HookPID                  int        `json:"hook_pid,omitempty"`
	ClientPID                int        `json:"client_pid,omitempty"`
	ClientStartTime          *time.Time `json:"client_start_time,omitempty"`
}

func (r SessionPID) EffectiveProduct() string {
	if product := strings.TrimSpace(r.Product); product != "" {
		return product
	}
	return ProductClaudeCode
}

func (r SessionPID) EffectivePIDKind() string {
	if kind := strings.TrimSpace(r.PIDKind); kind != "" {
		return kind
	}
	return PIDKindHook
}

// HookProcessPID includes legacy hook-kind records that predate HookPID.
func (r SessionPID) HookProcessPID() int {
	if r.HookPID > 0 {
		return r.HookPID
	}
	if r.EffectivePIDKind() == PIDKindHook {
		return r.PID
	}
	return 0
}

func (r SessionPID) freshClient(now time.Time) (int, bool) {
	pid := r.ClientPID
	if pid <= 0 && r.EffectivePIDKind() == PIDKindClient && r.PID > 0 {
		pid = r.PID
	}
	if pid <= 0 || r.ObservedAt.IsZero() || now.Sub(r.ObservedAt) > SessionPIDMaxAge {
		return 0, false
	}
	return pid, true
}

func (r SessionPID) freshResolveFailure(now time.Time) bool {
	return r.LastResolveFailedAt != nil && !r.LastResolveFailedAt.IsZero() &&
		now.Sub(*r.LastResolveFailedAt) <= SessionPIDMaxAge
}

// freshResolveFailureFor binds a negative cache entry to the hook process whose
// resolution failed. A new hook PID must be allowed to try again.
func (r SessionPID) freshResolveFailureFor(now time.Time, hookPID int) bool {
	if !r.freshResolveFailure(now) {
		return false
	}
	if hookPID <= 0 {
		return true
	}
	return r.LastResolveFailedHookPID == hookPID
}

// reusableFreshClient limits how long a resolved client can suppress
// re-resolution for new hook PIDs. The full Kill Switch record still treats a
// client as fresh for SessionPIDMaxAge; only background resolution revalidates.
func (r SessionPID) reusableFreshClient(now time.Time) bool {
	if _, ok := r.freshClient(now); !ok {
		return false
	}
	return now.Sub(r.ObservedAt) <= SessionPIDFreshClientReuse
}

func (r *SessionPID) setResolveFailure(now time.Time, hookPID int) {
	failedAt := now
	r.LastResolveFailedAt = &failedAt
	if hookPID > 0 {
		r.LastResolveFailedHookPID = hookPID
	} else {
		r.LastResolveFailedHookPID = 0
	}
}

func (r *SessionPID) clearResolveFailure() {
	r.LastResolveFailedAt = nil
	r.LastResolveFailedHookPID = 0
}

const (
	SessionPIDMaxAge   = 10 * time.Minute
	SessionPIDMaxDepth = 8
	// SessionPIDFreshClientReuse bounds background re-resolution cache reuse so
	// a new client instance for the same session is picked up promptly while
	// bursts of hook events still enumerate only once.
	SessionPIDFreshClientReuse = 30 * time.Second
)

// enumerateSessionProcesses is replaced in tests with a synthetic process table.
var enumerateSessionProcesses = func() ([]platform.Process, error) {
	probe := probefactory.New()
	if probe == nil {
		return nil, platform.ErrUnsupported
	}
	return probe.EnumerateProcesses(context.Background())
}

// SetSessionProcessEnumeratorForTest replaces enumeration for tests.
func SetSessionProcessEnumeratorForTest(fn func() ([]platform.Process, error)) func() {
	prev := enumerateSessionProcesses
	enumerateSessionProcesses = fn
	return func() { enumerateSessionProcesses = prev }
}

var deferredAdapterPID atomic.Int32

// DeferAdapterSessionPIDResolution marks helper-run adapter handlers.
func DeferAdapterSessionPIDResolution() func() {
	deferredAdapterPID.Add(1)
	var once sync.Once
	return func() { once.Do(func() { deferredAdapterPID.Add(-1) }) }
}

// RecordAdapterSessionPID records the hook process only when the adapter runs
// in the hook process itself (local fallback). Inside the helper it is a no-op.
func RecordAdapterSessionPID(spoolPath, sessionID, product string, pid int) error {
	if deferredAdapterPID.Load() > 0 {
		return nil
	}
	return RecordSessionPID(spoolPath, sessionID, product, pid, PIDKindHook)
}

func normalizeSessionProduct(product string) string {
	if strings.TrimSpace(product) != "" {
		return product
	}
	return DefaultSessionProduct
}

// finalizeSessionPID derives legacy effective fields from separated state.
func finalizeSessionPID(rec *SessionPID, now time.Time) {
	rec.Product = normalizeSessionProduct(rec.Product)
	if pid, ok := rec.freshClient(now); ok {
		rec.PID, rec.PIDKind = pid, PIDKindClient
		return
	}
	if rec.HookPID > 0 {
		rec.PID, rec.PIDKind, rec.ObservedAt = rec.HookPID, PIDKindHook, now
	}
}

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// RecordSessionPID atomically records one session PID (0600). Hook-kind writes
// resolve synchronously unless a same-product fresh client/negative cache exists.
func RecordSessionPID(spoolPath, sessionID, product string, pid int, kind string) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	now := time.Now().UTC()
	product = normalizeSessionProduct(product)
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = PIDKindHook
	}
	// Adapter handlers running inside the helper process must never record the
	// helper's own PID (or walk the process table synchronously); the hook
	// process already wrote its real PID and the helper resolves it after the
	// response.
	if kind == PIDKindHook && deferredAdapterPID.Load() > 0 {
		return nil
	}
	existing, existingErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
	sameProduct := existingErr == nil && existing.EffectiveProduct() == product
	if kind == PIDKindClient {
		rec := SessionPID{
			SessionID: sessionID, Product: product, PID: pid, PIDKind: PIDKindClient,
			ObservedAt: now, ClientPID: pid,
		}
		if sameProduct && existing.HookProcessPID() > 0 {
			rec.HookPID = existing.HookProcessPID()
		}
		return writeSessionPID(spoolPath, rec)
	}
	if sameProduct {
		if existing.reusableFreshClient(now) {
			return nil
		}
		if existing.freshResolveFailureFor(now, pid) {
			return nil
		}
	}
	rec := SessionPID{
		SessionID: sessionID, Product: product, PID: pid, PIDKind: PIDKindHook,
		ObservedAt: now, HookPID: pid,
	}
	if procs, err := enumerateSessionProcesses(); err == nil {
		if client, ok := ResolveProductProcess(procs, pid, product, SessionPIDMaxDepth); ok && client.PID > 0 {
			rec.PID, rec.PIDKind, rec.ClientPID = client.PID, PIDKindClient, client.PID
			if client.StartTime != nil {
				st := client.StartTime.UTC()
				rec.ClientStartTime = &st
			}
			rec.clearResolveFailure()
			return writeSessionPID(spoolPath, rec)
		}
		// Definite "no client ancestor" only: an enumeration error must not
		// create a 10-minute negative cache.
		rec.setResolveFailure(now, pid)
	}
	return writeSessionPID(spoolPath, rec)
}

// RecordHookSessionPID records a hook process O(1), preserving fresh client or
// negative cache for the same product; a product switch starts clean.
func RecordHookSessionPID(spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	// Inside helper-run adapter handlers this is the helper PID, not the hook
	// PID; keep the hook-written record untouched for background resolution.
	if deferredAdapterPID.Load() > 0 {
		return nil
	}
	now := time.Now().UTC()
	product = normalizeSessionProduct(product)
	rec := SessionPID{SessionID: sessionID, Product: product, HookPID: pid, ObservedAt: now}
	if existing, err := LoadSessionPID(filepath.Dir(spoolPath), sessionID); err == nil &&
		existing.EffectiveProduct() == product {
		if cp, ok := existing.freshClient(now); ok {
			rec.ClientPID, rec.ObservedAt = cp, existing.ObservedAt
			rec.ClientStartTime = existing.ClientStartTime
			rec.clearResolveFailure()
		} else if existing.freshResolveFailureFor(now, pid) {
			rec.LastResolveFailedAt = existing.LastResolveFailedAt
			rec.LastResolveFailedHookPID = existing.LastResolveFailedHookPID
		}
	}
	finalizeSessionPID(&rec, now)
	return writeSessionPID(spoolPath, rec)
}

func ResolveSessionClientPID(spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContext(context.Background(), spoolPath, sessionID, product)
}

func ResolveSessionClientPIDContext(ctx context.Context, spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, 0)
}

// ResolveSessionClientPIDContextFrom resolves a client once from an explicit or
// recorded hook PID, reusing a fresh same-product client/negative cache.
func ResolveSessionClientPIDContextFrom(ctx context.Context, spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().UTC()
	product = normalizeSessionProduct(product)
	existing, loadErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
	sameProduct := loadErr == nil && existing.EffectiveProduct() == product
	existingHookPID := 0
	if sameProduct {
		existingHookPID = existing.HookProcessPID()
	}
	requestHookPID := pid
	if requestHookPID <= 0 {
		requestHookPID = existingHookPID
	}
	if sameProduct {
		freshClient := existing.reusableFreshClient(now)
		// The fresh client cache is bound to the hook PID recorded with it. An
		// explicit different hook PID means the caller did not go through the
		// hook pre-record for this event, so revalidate instead of trusting an
		// old client record forever.
		if freshClient && pid > 0 && existingHookPID != pid {
			freshClient = false
		}
		if freshClient {
			return nil
		}
		if existing.freshResolveFailureFor(now, requestHookPID) {
			return nil
		}
	}
	rec := SessionPID{SessionID: sessionID, Product: product}
	startPID, startHook := 0, true
	switch {
	case pid > 0:
		startPID, rec.HookPID = pid, pid
	case sameProduct && existingHookPID > 0:
		startPID, rec.HookPID = existingHookPID, existingHookPID
	case sameProduct && existing.PID > 0:
		// Stale client without a hook PID: verify only that exact process, never
		// walk ancestors of an unrelated reused PID.
		startPID, startHook = existing.PID, false
		rec.HookPID, rec.ClientPID = existing.HookPID, existing.ClientPID
		rec.ClientStartTime = existing.ClientStartTime
		rec.PID, rec.PIDKind, rec.ObservedAt = existing.PID, existing.PIDKind, existing.ObservedAt
	default:
		return nil
	}
	procs, enumErr := enumerateSessionProcesses()
	if err := ctx.Err(); err != nil {
		return err
	}
	if enumErr == nil {
		maxDepth := SessionPIDMaxDepth
		if !startHook {
			maxDepth = 0
		}
		if client, ok := ResolveProductProcess(procs, startPID, product, maxDepth); ok && client.PID > 0 {
			// A stale client PID whose start time changed was reused: reject it.
			reused := !startHook && existing.ClientPID == client.PID && existing.ClientStartTime != nil &&
				(client.StartTime == nil || client.StartTime.Sub(*existing.ClientStartTime).Abs() > 2*time.Second)
			if !reused {
				rec.PID, rec.PIDKind, rec.ClientPID, rec.ObservedAt = client.PID, PIDKindClient, client.PID, now
				if client.StartTime != nil {
					st := client.StartTime.UTC()
					rec.ClientStartTime = &st
				}
				rec.clearResolveFailure()
				return writeSessionPID(spoolPath, rec)
			}
		}
		rec.setResolveFailure(now, requestHookPID)
		if startHook {
			rec.ClientPID, rec.ClientStartTime = 0, nil
			finalizeSessionPID(&rec, now)
		}
		return writeSessionPID(spoolPath, rec)
	}
	// Enumeration failed transiently: never persist a 10-minute "no client"
	// negative cache. Preserve an existing fresh client when possible; the next
	// hook event will try again.
	if sameProduct {
		if cp, ok := existing.freshClient(now); ok {
			rec.ClientPID, rec.ClientStartTime = cp, existing.ClientStartTime
			rec.PID, rec.PIDKind, rec.ObservedAt = existing.PID, existing.PIDKind, existing.ObservedAt
			if startHook {
				finalizeSessionPID(&rec, now)
			}
		} else if startHook {
			finalizeSessionPID(&rec, now)
		}
	} else if startHook {
		finalizeSessionPID(&rec, now)
	}
	return writeSessionPID(spoolPath, rec)
}
