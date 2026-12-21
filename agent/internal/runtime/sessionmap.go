package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	HookParentPID            int        `json:"hook_parent_pid,omitempty"`
	ClientPID                int        `json:"client_pid,omitempty"`
	ClientStartTime          *time.Time `json:"client_start_time,omitempty"`
	// ClientHookParentPID 记录解析出 ClientPID 时该 hook 进程的父进程 PID。
	// 同一会话的新客户端实例会有不同的父进程（客户端进程本身，或其启动的
	// 新包装进程），因此缓存复用必须绑定该值，不能只看 30 秒窗口。
	ClientHookParentPID int `json:"client_hook_parent_pid,omitempty"`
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

// clientCacheMatchesHookParent binds a cached client to the hook parent PID
// observed when it was resolved. Legacy records without the binding must
// revalidate once instead of suppressing resolution for a new client instance.
func (r SessionPID) clientCacheMatchesHookParent(parent int) bool {
	return parent > 0 && r.ClientHookParentPID > 0 && r.ClientHookParentPID == parent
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

// adapterHelperProcess is an immutable process-role flag set once when the
// per-user helper server starts. Helper and hook run in separate OS processes
// in production; adapter handlers invoked by the helper must never record the
// helper's own PID or walk the process table. Using a process role instead of a
// per-request counter avoids cross-request interference when handlers overlap.
var adapterHelperProcess atomic.Bool

// MarkAdapterHelperProcess marks this process as the per-user helper server.
func MarkAdapterHelperProcess() {
	adapterHelperProcess.Store(true)
}

// SetAdapterHelperProcessForTest sets the helper process role for tests.
func SetAdapterHelperProcessForTest(enabled bool) func() {
	prev := adapterHelperProcess.Swap(enabled)
	return func() { adapterHelperProcess.Store(prev) }
}

// RecordAdapterSessionPID records the hook process and resolves the client
// synchronously only when the adapter runs in the hook process itself (local
// fallback). Inside the helper process it is a no-op: the hook process already
// recorded its real PID and the helper resolves it after the response.
func RecordAdapterSessionPID(spoolPath, sessionID, product string, pid int) error {
	if adapterHelperProcess.Load() {
		return nil
	}
	return RecordSessionPID(spoolPath, sessionID, product, pid, PIDKindHook)
}

// RecordAdapterHookSessionPID records the hook process in O(1) only when the
// adapter runs in the hook process itself. Inside the helper it is a no-op.
func RecordAdapterHookSessionPID(spoolPath, sessionID, product string, pid int) error {
	if adapterHelperProcess.Load() {
		return nil
	}
	return RecordHookSessionPID(spoolPath, sessionID, product, pid)
}

// currentHookParentPID returns the parent PID of the hook process for cache
// binding. It is replaceable in tests to simulate a new client instance.
var currentHookParentPID = os.Getppid

// SetHookParentPIDForTest replaces the hook parent PID source for tests.
func SetHookParentPIDForTest(fn func() int) func() {
	prev := currentHookParentPID
	if fn == nil {
		currentHookParentPID = os.Getppid
	} else {
		currentHookParentPID = fn
	}
	return func() { currentHookParentPID = prev }
}

func hookParentPID() int {
	if currentHookParentPID == nil {
		return 0
	}
	pid := currentHookParentPID()
	if pid <= 0 {
		return 0
	}
	return pid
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

// RecordSessionPID atomically records one session PID (0600). Hook-kind writes
// resolve synchronously unless a same-product fresh client/negative cache exists.
// The read-modify-write transaction is serialized per session across processes,
// but process-table enumeration runs outside the lock so a slow walk never
// blocks the hook process from recording its own PID.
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
	if kind == PIDKindClient {
		return withSessionPIDLock(spoolPath, sessionID, func() error {
			existing, err := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
			rec := SessionPID{
				SessionID: sessionID, Product: product, PID: pid, PIDKind: PIDKindClient,
				ObservedAt: now, ClientPID: pid,
			}
			if err == nil && existing.EffectiveProduct() == product && existing.HookProcessPID() > 0 {
				rec.HookPID = existing.HookProcessPID()
			}
			return writeSessionPID(spoolPath, rec)
		})
	}
	parent := hookParentPID()
	existing, existingErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
	sameProduct := existingErr == nil && existing.EffectiveProduct() == product
	if sameProduct {
		if existing.reusableFreshClient(now) && existing.clientCacheMatchesHookParent(parent) {
			return nil
		}
		if existing.freshResolveFailureFor(now, pid) {
			return nil
		}
	}
	procs, enumErr := enumerateSessionProcesses()
	return withSessionPIDLock(spoolPath, sessionID, func() error {
		latest, loadErr := LoadSessionPID(filepath.Dir(spoolPath), sessionID)
		latestSame := loadErr == nil && latest.EffectiveProduct() == product
		if latestSame {
			if latest.reusableFreshClient(now) && latest.clientCacheMatchesHookParent(parent) {
				return nil
			}
			if latest.freshResolveFailureFor(now, pid) {
				return nil
			}
			// Another hook record from a different client context won the race;
			// do not clobber it with an older process's resolution.
			if latest.HookParentPID > 0 && latest.HookParentPID != parent {
				return nil
			}
		}
		rec := SessionPID{
			SessionID: sessionID, Product: product, PID: pid, PIDKind: PIDKindHook,
			ObservedAt: now, HookPID: pid, HookParentPID: parent,
		}
		if enumErr == nil {
			if client, ok := ResolveProductProcess(procs, pid, product, SessionPIDMaxDepth); ok && client.PID > 0 {
				rec.PID, rec.PIDKind, rec.ClientPID = client.PID, PIDKindClient, client.PID
				if client.StartTime != nil {
					st := client.StartTime.UTC()
					rec.ClientStartTime = &st
				}
				if parent > 0 {
					rec.ClientHookParentPID = parent
				}
				rec.clearResolveFailure()
				return writeSessionPID(spoolPath, rec)
			}
			// Definite "no client ancestor" only: an enumeration error must not
			// create a 10-minute negative cache.
			rec.setResolveFailure(now, pid)
		}
		return writeSessionPID(spoolPath, rec)
	})
}

// RecordHookSessionPID records a hook process O(1), preserving fresh client or
// negative cache for the same product; a product switch starts clean.
func RecordHookSessionPID(spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	return withSessionPIDLock(spoolPath, sessionID, func() error {
		return recordHookSessionPIDLocked(spoolPath, sessionID, product, pid)
	})
}

func recordHookSessionPIDLocked(spoolPath, sessionID, product string, pid int) error {
	now := time.Now().UTC()
	product = normalizeSessionProduct(product)
	parent := hookParentPID()
	rec := SessionPID{
		SessionID: sessionID, Product: product, HookPID: pid, HookParentPID: parent,
		ObservedAt: now,
	}
	if existing, err := LoadSessionPID(filepath.Dir(spoolPath), sessionID); err == nil &&
		existing.EffectiveProduct() == product {
		if cp, ok := existing.freshClient(now); ok && existing.clientCacheMatchesHookParent(parent) {
			rec.ClientPID, rec.ObservedAt = cp, existing.ObservedAt
			rec.ClientStartTime = existing.ClientStartTime
			rec.ClientHookParentPID = existing.ClientHookParentPID
			rec.clearResolveFailure()
		} else if existing.freshResolveFailureFor(now, pid) {
			rec.LastResolveFailedAt = existing.LastResolveFailedAt
			rec.LastResolveFailedHookPID = existing.LastResolveFailedHookPID
		}
	}
	finalizeSessionPID(&rec, now)
	return writeSessionPID(spoolPath, rec)
}
