package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/antigravity"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/adapter/cline"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	"github.com/UzJu/Axivow/agent/internal/adapter/cursor"
	"github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	"github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// MaxBodyBytes bounds a single hook payload (matches the Hook 1 MiB limit).
const MaxBodyBytes int64 = 1 << 20

// MaxBatchEvents bounds one observe-event batch.
const MaxBatchEvents = 100

// Options configures the per-user helper.
type Options struct {
	// Addr must be loopback. Empty means 127.0.0.1:0 (system-assigned port).
	Addr string
	// Capability authenticates the short-lived Hook process.
	Capability string
	// PolicyPath is the shared, verified policy cache written by the service.
	PolicyPath string
	// SpoolPath is this user's event file.
	SpoolPath string
	// Home resolves per-product instance IDs for this user.
	Home string
	// Adapter is the default product adapter when a request names none.
	Adapter integration.Adapter
	// Adapters routes requests by product ID (header or path).
	Adapters map[adapter.ProductID]integration.Adapter
	// FailClosed is integrations.<product>.fail_closed, used by the helper-side
	// failure matrix. A missing entry means false.
	FailClosed map[adapter.ProductID]bool
	// Offline mirrors backend.offline: no control plane means failures degrade to
	// observe with an explicit coverage gap.
	Offline bool
	// DeferPIDResolution keeps the process-table walk off the synchronous hook
	// path. nil means enabled (the default); explicit false keeps the legacy
	// behavior for rollback.
	DeferPIDResolution *bool
	// FallbackTrigger classifies a helper transport failure for the D1=C
	// matrix. Empty means helper_unavailable.
	FallbackTrigger FailureTrigger
	// RiskMaxSessions bounds how many sessions the per-user judgment risk file
	// keeps. Zero uses the default (512).
	RiskMaxSessions int
	// RiskTTL bounds how long a judgment risk entry is kept. Zero uses 24h.
	RiskTTL time.Duration
}

// defersPIDResolution reports whether session PID resolution runs in the
// background after the response. The default is enabled.
func (o Options) defersPIDResolution() bool {
	return o.DeferPIDResolution == nil || *o.DeferPIDResolution
}

// Server is a running helper IPC endpoint.
type Server struct {
	ln         net.Listener
	http       *http.Server
	url        string
	capability string
	stopWatch  chan struct{}
	closeOnce  sync.Once
	control    *controlQueue
}

// Start binds a loopback HTTP endpoint and serves hook decisions. Requests may
// name a product via the x-axivow-agent-product header or the
// /v1/hook/<product> path; /v1/hook falls back to Options.Adapter.
func Start(opts Options) (*Server, error) {
	if opts.Adapter == nil && len(opts.Adapters) == 0 {
		return nil, errors.New("helper: Adapter 不能为空")
	}
	if opts.Capability == "" {
		return nil, errors.New("helper: Capability 不能为空")
	}
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("helper 地址无效: %w", err)
	}
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return nil, fmt.Errorf("helper 只允许 loopback，拒绝 %q", host)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{
		ln:         ln,
		capability: opts.Capability,
		url:        "http://" + ln.Addr().String(),
		stopWatch:  make(chan struct{}),
		control:    newControlQueue(),
	}
	mux := http.NewServeMux()
	hook := func(w http.ResponseWriter, r *http.Request) {
		s.handleHook(w, r, opts)
	}
	mux.HandleFunc("/v1/hook", hook)
	mux.HandleFunc("/v1/hook/", hook)
	events := func(w http.ResponseWriter, r *http.Request) {
		s.handleEvents(w, r, opts)
	}
	mux.HandleFunc("/v1/events", events)
	mux.HandleFunc("/v1/events/", events)
	control := func(w http.ResponseWriter, r *http.Request) {
		s.handleControl(w, r, opts)
	}
	mux.HandleFunc("/v1/control", control)
	mux.HandleFunc("/v1/control/", control)
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       185 * time.Second,
		WriteTimeout:      185 * time.Second,
	}
	go func() { _ = s.http.Serve(ln) }()
	s.startExecutableWatch()
	checkPersistentBlockStateAtStartup(opts)
	return s, nil
}

func (s *Server) URL() string        { return s.url }
func (s *Server) Capability() string { return s.capability }

func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.stopWatch != nil {
			close(s.stopWatch)
		}
	})
	return s.http.Close()
}

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request, opts Options) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	// Kilo 双路径会把同一请求重投两次；带 request-id 的请求命中缓存时直接
	// 返回上次的决策，绝不重复调用授权/研判。
	requestID := strings.TrimSpace(r.Header.Get("x-axivow-request-id"))
	if requestID != "" {
		if cached, ok := hookRequestCache.get(requestID); ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cached)
			return
		}
	}
	budget := requestBudget(r.Header.Get("x-axivow-budget-ms"))
	ctx, cancel := context.WithTimeout(r.Context(), budget.WaitDuration()-storeReserveMS*time.Millisecond)
	defer cancel()
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	handler, ok := integration.HookHandlerFor(ad)
	if !ok {
		// 产品没有已验证的同步 Hook 能力：明确拒绝，不伪造决策。
		http.Error(w, "产品 "+string(ad.Descriptor().ID)+" 未提供同步 Hook 处理", http.StatusNotImplemented)
		return
	}
	// 产品的权威来源是请求头/路径；未显式指定时使用实际处理该请求的 adapter。
	envelope, raw := normalizePayload(body)
	if product == "" {
		product = ad.Descriptor().ID
	}
	if product == "" && envelope.Product != "" {
		product = adapter.ProductID(envelope.Product)
	}
	instanceID := ad.InstanceID(opts.Home)
	// Capture the real hook PID before the adapter rewrites the session record
	// with the helper's own process; background resolution must start there.
	hookPID := 0
	if envelope.SessionID != "" && opts.SpoolPath != "" && opts.defersPIDResolution() {
		if rec, err := runtime.LoadSessionPID(filepath.Dir(opts.SpoolPath), envelope.SessionID); err == nil &&
			rec.EffectivePIDKind() == runtime.PIDKindHook {
			hookPID = rec.PID
		}
	}
	// Snapshot the spool before the handler appends the current event so the
	// judgment request does not carry it twice.
	history := snapshotJudgeHistory(opts.SpoolPath)
	var out bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(body), &out, policy, opts.SpoolPath, instanceID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// 事件名缺失/信封不可解析时只记录一次覆盖缺口；后续 session risk 与同步
	// 研判会看到同一个 CoverageGap 并直接拒绝，不重复写入。
	recordEnvelopeCoverageGap(opts, string(product), instanceID, envelope)
	// decision 的 target_event_id 必须与 adapter 刚写入的 observation 一致，
	// 否则 Backend 无法把执行结果关联到运行时事件。
	targetEventID := currentEventID(opts.SpoolPath, history.EndOffset, envelope)
	if targetEventID == "" {
		targetEventID = hashPayload(body)
	}
	// Kill Switch 持久阻断优先于 session risk 与模型研判：被终止的会话必须在
	// Backend 离线时仍然被拒绝。状态不可读/损坏时按 D1=C 处理并记录缺口。
	blocked := false
	if deny := persistentBlockDecision(opts, product, envelope, instanceID, policy); len(deny) > 0 {
		recordDenyDecision(opts, DecisionAudit{
			Product:       product,
			EventName:     envelope.EventName,
			SessionID:     envelope.SessionID,
			InstanceID:    instanceID,
			Reason:        persistentBlockMarker,
			PolicyVersion: policy.Version,
			Trigger:       FailurePersistentBlock,
			TargetEventID: targetEventID,
		}, body)
		merged := mergeHookOutput(out.Bytes(), deny)
		if !bytes.Equal(merged, out.Bytes()) {
			out.Reset()
			_, _ = out.Write(merged)
		}
		blocked = true
	}
	// Backend-published session risk is a local fast path: it can block the
	// next synchronous action even when the synchronous model is disabled or
	// slow. The adapter's deterministic output is authoritative when it already
	// blocked.
	if !blocked {
		if deny, alertID := sessionRiskBlock(opts, product, body, policy, instanceID); len(deny) > 0 {
			merged := mergeHookOutput(out.Bytes(), deny)
			if !bytes.Equal(merged, out.Bytes()) {
				out.Reset()
				_, _ = out.Write(merged)
				blocked = true
				recordSessionRiskDecision(opts, product, body, policy, instanceID, alertID, targetEventID)
			}
		}
	}
	// ToolGrant authorization runs for every normalized tool control point
	// before contextual judgment. A deterministic block already denied the
	// action, so it is authoritative and authorization is skipped. An allow
	// decision leaves the AI judgment path unchanged.
	remaining := ctx.Err()
	if !blocked && !deterministicOutputHeld(out.Bytes()) {
		var deny []byte
		if remaining != nil {
			// 客户端已中止或预算已耗尽：按 D1=C 处理，不一律 deny。
			toolName, _ := extractToolCall(raw)
			failure := FailurePolicy{
				Observe:    PolicyObserve(policy),
				FailClosed: opts.FailClosed != nil && opts.FailClosed[product],
				Offline:    opts.Offline,
				SyncEvent:  runtime.IsSynchronousEvent(string(product), envelope.EventName),
			}
			deny = applyAuthorizationFailure(opts, product, envelope, instanceID, toolName,
				envelopeCoverage(envelope, toolDataClassResult{Coverage: "not_collected"}), targetEventID,
				FailureAuthorizeTimeout, failure)
		} else {
			deny = toolAuthorizeSyncBudget(ctx, opts, policy.Sensitive.DetectorSet(), product, envelope, raw, instanceID, budget, policy, targetEventID)
		}
		if len(deny) > 0 {
			merged := mergeHookOutput(out.Bytes(), deny)
			out.Reset()
			_, _ = out.Write(merged)
			blocked = true
		}
	}
	// Contextual judgment runs after the deterministic path for every eligible
	// synchronous control point, not just when self-protection stayed silent.
	// The deterministic result is authoritative when it actually blocked;
	// otherwise (allow/no opinion) the model may escalate to deny.
	if !blocked && remaining == nil && (product != "antigravity" || !deterministicOutputHeld(out.Bytes())) {
		if deny := judgeSyncWithBudget(ctx, opts, product, body, policy, instanceID, history, budget, targetEventID); len(deny) > 0 {
			merged := mergeHookOutput(out.Bytes(), deny)
			out.Reset()
			_, _ = out.Write(merged)
		}
	}
	decision := out.Bytes()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(decision)
	if requestID != "" {
		hookRequestCache.put(requestID, append([]byte(nil), decision...))
	}
	if envelope.SessionID != "" && opts.SpoolPath != "" && opts.defersPIDResolution() {
		resolveSessionPIDInBackground(opts.SpoolPath, envelope.SessionID, string(product), hookPID)
	}
}

// sessionRiskBlock applies the daemon-written Backend session risk cache before
// any model call. It does not depend on the synchronous model switch: an
// organization may enable continuous adjudication and a risk threshold without
// enabling synchronous model calls. A deterministic self-protection deny
// remains authoritative.
func sessionRiskBlock(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID string) ([]byte, string) {
	if policy.Runtime.Judgment == nil {
		return nil, ""
	}
	sync := policy.Runtime.Judgment.Sync
	if sync.Shadow || sync.RiskBlockThreshold <= 0 {
		return nil, ""
	}
	var event map[string]any
	if err := json.Unmarshal(payload, &event); err != nil {
		return nil, ""
	}
	envelope := NormalizeEnvelope(event)
	if envelope.CoverageGap != "" {
		// 入口已记录覆盖缺口；缺少事件名时不能把本次请求当成已知同步控制点。
		return nil, ""
	}
	if allowed, _ := judgeEventAllowed(product, sync.Events, envelope.EventName); !allowed {
		return nil, ""
	}
	eventName := envelope.EventName
	sessionID := envelope.SessionID
	score, alertID, checked := backendSessionRiskScore(opts.PolicyPath, sessionID)
	if !checked {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, sessionRiskGapReason,
			"后端会话风险缓存不可用、已过期或缺少会话 ID，本次未执行会话风险拦截")
	} else if score >= sync.RiskBlockThreshold {
		return judgeDenyFor(product, eventName, "session risk score exceeds threshold"), alertID
	}
	return nil, ""
}

// judgeSync asks the per-user helper's daemon bridge for a contextual verdict.
// The legacy signature keeps the helper-local budget so existing callers and
// tests are unchanged; the server passes the request-derived budget through
// judgeSyncWithBudget.
func judgeSync(ctx context.Context, opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID string, history judgeHistory) []byte {
	return judgeSyncWithBudget(ctx, opts, product, payload, policy, instanceID, history,
		Budget{ClientMS: MaxWaitMS, WaitMS: MaxWaitMS, AuthMS: minAuthorizeMS, JudgeMS: MaxWaitMS, ObserveMS: defaultObserveMS}, "")
}

// judgeBudgetFor clamps the policy-declared judgment timeout to the remaining
// request budget. clamped=true means the policy value did not fit.
func judgeBudgetFor(sync runtime.JudgmentSync, b Budget) (time.Duration, bool) {
	policyMS := sync.TimeoutMS
	if policyMS <= 0 {
		policyMS = 2000
	}
	if b.JudgeMS > 0 && policyMS > b.JudgeMS {
		return b.JudgeDuration(), true
	}
	return time.Duration(policyMS) * time.Millisecond, false
}

// judgeSyncWithBudget runs the contextual judgment inside the request budget.
func judgeSyncWithBudget(ctx context.Context, opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID string, history judgeHistory, budget Budget, targetEventID string) []byte {
	if policy.Runtime.Judgment == nil {
		return nil
	}
	sync := policy.Runtime.Judgment.Sync
	if !sync.Enabled {
		return nil
	}
	var event map[string]any
	if err := json.Unmarshal(payload, &event); err != nil {
		return nil
	}
	// 事件名按产品信封归一化（hook_event_name/event_name/event/hookName）。
	// 缺少事件名时入口已记录覆盖缺口，这里只拒绝，不猜测控制点。
	envelope := NormalizeEnvelope(event)
	if envelope.CoverageGap != "" {
		return nil
	}
	// Auto-enabling all hook events must not turn observe-only events into
	// synchronous model calls. Only product-verified synchronous control
	// points can run the sync fallback; others are still covered by the alert
	// path. 事件目录未知或事件未注册时显式拒绝并记录覆盖缺口，绝不默认放行。
	allowed, gapReason := judgeEventAllowed(product, sync.Events, envelope.EventName)
	if gapReason != "" {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, gapReason,
			"同步事件目录无法确认该事件为可拦截控制点，已跳过 AI 研判")
	}
	if !allowed {
		return nil
	}
	// 该产品尚未接入同步 AI 研判时明确记录缺口；不把“未研判”当作安全通过。
	if !syncJudgmentProductSupported(product) {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, syncJudgmentGapProductUnsupported,
			"该产品的同步控制点尚未接入 AI 研判，本次仅执行确定性规则")
		return nil
	}
	eventName := envelope.EventName
	sessionID := envelope.SessionID
	if sync.CanaryPercent > 0 && sync.CanaryPercent < 100 {
		digest := sha256.Sum256(payload)
		if int(digest[0])%100 >= sync.CanaryPercent {
			return nil
		}
	}
	if !sync.Shadow && sync.RiskBlockThreshold > 0 && sessionID != "" {
		judgmentRiskMu.Lock()
		risk := loadJudgmentRisk(opts.Home, time.Now().UTC(), riskLimits(opts))[sessionID]
		judgmentRiskMu.Unlock()
		if float64(risk) >= sync.RiskBlockThreshold {
			return judgeDenyFor(product, eventName, "session risk score exceeds threshold")
		}
	}
	// The current event may not have reached the Backend yet, so the request
	// must carry it explicitly along with the session's recent local events.
	// History is filtered to this product/session and bounded in count and
	// bytes; raw payloads are never included and only the already-scrubbed
	// normalized fields leave the endpoint.
	historyEvents, historyErr := recentSessionEvents(opts.SpoolPath, string(product), sessionID, history, defaultJudgeHistoryEvents, judgeHistoryBudgetBytes)
	if historyErr != nil {
		// A failed history read is a coverage gap, not a safe result and not a
		// block: judgment still runs on the current event alone.
		recordDegradedGap(opts, product, eventName, sessionID, instanceID, judgeHistoryGapReason, "本地会话历史读取失败，本次研判仅基于当前事件")
	}
	scrubbed := runtime.ScrubFieldsWith(policy.Sensitive.DetectorSet(), event)
	statePath := judgebridge.StatePath(opts.Home)
	timeout, clamped := judgeBudgetFor(sync, budget)
	if clamped {
		recordDegradedGap(opts, product, eventName, sessionID, instanceID, "judge_budget_clamped",
			"policy 声明的研判超时超出本次请求预算，已截断到剩余预算")
	}
	requestID := hashPayload(payload)
	current := judgebridge.Event{
		EventID:         requestID,
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		NativeEventName: eventName,
		NativeSessionID: sessionID,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		Normalized:      scrubbed.Fields,
		ObservedAt:      time.Now().UTC(),
	}
	events := make([]judgebridge.Event, 0, len(historyEvents)+1)
	events = append(events, historyEvents...)
	events = append(events, current)
	req := judgebridge.Request{
		RequestID:      requestID,
		PolicyVersion:  policy.Version,
		ControlPoint:   eventName,
		CurrentEventID: requestID,
		DeadlineMS:     int(timeout / time.Millisecond),
		Events:         events,
	}
	transportTimeout := timeout + 500*time.Millisecond
	if budget.WaitMS > 0 && transportTimeout > budget.WaitDuration() {
		transportTimeout = budget.WaitDuration()
	}
	resp, err := judgebridge.Judge(ctx, statePath, req, transportTimeout)
	if err != nil {
		if sync.FailureMode == runtime.FailureModeClosed {
			return applyJudgeFailure(opts, product, payload, policy, instanceID, eventName, targetEventID, FailureJudgeFailClosed)
		}
		return applyJudgeFailure(opts, product, payload, policy, instanceID, eventName, targetEventID, FailureJudgeFailOpen)
	}
	if resp.Verdict == "undetermined" && sync.FailureMode == runtime.FailureModeClosed {
		return applyJudgeFailure(opts, product, payload, policy, instanceID, eventName, targetEventID, FailureJudgeFailClosed)
	}
	if !resp.Shadow && sessionID != "" && resp.RiskScore > 0 {
		judgmentRiskMu.Lock()
		now := time.Now().UTC()
		limits := riskLimits(opts)
		scores := loadJudgmentRisk(opts.Home, now, limits)
		if resp.RiskScore > scores[sessionID] {
			// 只在分数上升时落盘；持平/下降的事件不刷新文件。
			scores[sessionID] = resp.RiskScore
			saveJudgmentRisk(opts.Home, now, limits, scores)
		}
		judgmentRiskMu.Unlock()
	}
	if resp.SemanticsVersion != "" {
		// Backend-authoritative execution view. A model recommendation cannot
		// downgrade a malicious verdict, and a shadow judgment never blocks.
		if resp.Shadow || !resp.Enforceable || resp.EffectiveAction != "block" {
			return nil
		}
	} else {
		// Legacy backend without effective_action: preserve the old behavior
		// but keep the organization shadow switch authoritative.
		if sync.Shadow {
			return nil
		}
		if resp.Verdict != "malicious" || resp.Confidence < syncMinConfidence(sync.MinConfidence) {
			return nil
		}
	}
	reason := resp.Rationale
	if reason == "" {
		reason = "contextual judgment classified this action as malicious"
	}
	recordContextualDecision(opts, product, payload, policy, instanceID,
		resp.AlertID, resp.JudgmentID, resp.EffectiveAction, resp.SemanticsVersion, resp.Shadow, reason, targetEventID)
	return judgeDenyFor(product, eventName, "contextual risk: "+reason)
}

const (
	// defaultJudgeHistoryEvents bounds how many recent session events accompany
	// the current action in one synchronous judgment request.
	defaultJudgeHistoryEvents = 40
	// judgeHistoryReadBytes bounds how much of the spool tail is read.
	judgeHistoryReadBytes = 256 << 10
	// judgeHistoryBudgetBytes bounds the serialized history part of a request.
	// The current event is always included; it is already bounded by
	// MaxBodyBytes.
	judgeHistoryBudgetBytes = 192 << 10
	// judgeHistoryGapReason marks a judgment that ran without the session's
	// local history, so "history not read" is never reported as "checked".
	judgeHistoryGapReason = "judge_history_unreadable"
)

// judgeHistory is a bounded snapshot of the user's local spool taken before the
// deterministic handler appended the current event.
type judgeHistory struct {
	EndOffset int64
	Err       error
}

// snapshotJudgeHistory records the spool size before the handler runs. A
// missing spool means "nothing local yet", not an error.
func snapshotJudgeHistory(spoolPath string) judgeHistory {
	if spoolPath == "" {
		return judgeHistory{}
	}
	info, err := os.Stat(spoolPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return judgeHistory{}
		}
		return judgeHistory{Err: err}
	}
	return judgeHistory{EndOffset: info.Size()}
}

// recentSessionEvents returns up to maxEvents scrubbed events belonging to
// (product, sessionID), oldest first. Only records written before the current
// event are considered and the read is bounded to the tail of the file. Other
// sessions' content is never returned.
func recentSessionEvents(spoolPath, product, sessionID string, history judgeHistory, maxEvents, maxBytes int) ([]judgebridge.Event, error) {
	if history.Err != nil {
		return nil, history.Err
	}
	if spoolPath == "" || sessionID == "" || history.EndOffset <= 0 {
		return nil, nil
	}
	f, err := os.Open(spoolPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	start := history.EndOffset - judgeHistoryReadBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, history.EndOffset-start))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		// The window starts mid-record; drop through the first newline.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			data = nil
		}
	}
	selected := make([]judgebridge.Event, 0, maxEvents)
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace(data[:i])
		data = data[i+1:]
		if len(line) == 0 {
			continue
		}
		var rec runtime.EventRecord
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.NativeSessionID != sessionID {
			continue
		}
		if product != "" && rec.AgentProduct != "" && rec.AgentProduct != product {
			continue
		}
		selected = append(selected, judgeEventFromRecord(rec))
	}
	if len(selected) > maxEvents {
		selected = selected[len(selected)-maxEvents:]
	}
	// Keep the newest history within the byte budget; drop the oldest first.
	// The newest event is always kept even if it alone exceeds the budget.
	startIdx := len(selected)
	total := 0
	for i := len(selected) - 1; i >= 0; i-- {
		size := len(marshalJudgeEvent(selected[i]))
		if i < len(selected)-1 && total+size > maxBytes {
			break
		}
		total += size
		startIdx = i
	}
	return selected[startIdx:], nil
}

// judgeEventFromRecord converts a stored scrubbed record into the wire event.
// Raw payloads are deliberately not copied.
func judgeEventFromRecord(rec runtime.EventRecord) judgebridge.Event {
	id := rec.EventID
	if id == "" {
		id = hashPayload([]byte(fmt.Sprintf("%s|%s|%s|%d", rec.AgentProduct, rec.NativeEventName, rec.NativeSessionID, rec.ObservedAt.UnixNano())))
	}
	return judgebridge.Event{
		EventID:             id,
		AgentProduct:        rec.AgentProduct,
		ProductVersion:      rec.ProductVersion,
		AdapterVersion:      rec.AdapterVersion,
		Surface:             rec.Surface,
		NativeEventName:     rec.NativeEventName,
		NativeSchemaVersion: rec.NativeSchemaVersion,
		NativeSessionID:     rec.NativeSessionID,
		NativeAgentID:       rec.NativeAgentID,
		NativeToolID:        rec.NativeToolID,
		OSUserID:            rec.OSUserID,
		AgentInstanceID:     rec.AgentInstanceID,
		Normalized:          rec.Fields,
		ObservedAt:          rec.ObservedAt,
	}
}

func marshalJudgeEvent(event judgebridge.Event) []byte {
	data, err := json.Marshal(event)
	if err != nil {
		return nil
	}
	return data
}

// mergeHookOutput applies the contextual judgment to the deterministic output.
// A deterministic deny always wins; otherwise a model deny replaces an empty
// or no-op deterministic output. A nil/empty model decision leaves the
// deterministic output untouched.
func mergeHookOutput(deterministicOutput, judgeDeny []byte) []byte {
	if len(judgeDeny) == 0 || deterministicOutputHeld(deterministicOutput) {
		return deterministicOutput
	}
	return judgeDeny
}

// deterministicOutputHeld reports whether the adapter's stdout is an actual
// block/deny. Such output is authoritative and the contextual model must never
// override it. Empty output and "{}" (WorkBuddy's explicit no-op) are not held.
// Unknown output is kept because it cannot be proven safe to replace.
func deterministicOutputHeld(output []byte) bool {
	trimmed := bytes.TrimSpace(output)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return true
	}
	if len(obj) == 0 {
		return false
	}
	switch strings.ToLower(stringValue(obj["decision"])) {
	case "block", "deny", "redact", "modify":
		return true
	}
	switch strings.ToLower(stringValue(obj["permission"])) {
	case "deny":
		return true
	case "allow":
		if _, ok := obj["updated_input"]; ok {
			return true
		}
	}
	switch strings.ToLower(stringValue(obj["action"])) {
	case "block", "modify":
		return true
	}
	if strings.ToLower(stringValue(obj["outcome"])) == "block" {
		return true
	}
	if cancel, ok := obj["cancel"].(bool); ok && cancel {
		return true
	}
	if block, ok := obj["block"].(bool); ok && block {
		return true
	}
	if cont, ok := obj["continue"].(bool); ok && !cont {
		return true
	}
	if _, ok := obj["updated_input"]; ok {
		return true
	}
	// OpenClaw's redact returns the complete replacement params object.
	if _, ok := obj["params"]; ok {
		return true
	}
	if hso, ok := obj["hookSpecificOutput"].(map[string]any); ok {
		switch strings.ToLower(stringValue(hso["permissionDecision"])) {
		case "deny":
			return true
		case "allow":
			if raw, ok := hso["updatedInput"]; ok && raw != nil {
				return true
			}
		}
		if decision, ok := hso["decision"].(map[string]any); ok {
			if strings.ToLower(stringValue(decision["behavior"])) == "deny" {
				return true
			}
		}
	}
	return false
}

// judgmentRiskMu serializes the per-user session risk file.
var judgmentRiskMu sync.Mutex

// judgmentRiskMaxFileBytes caps the on-disk risk file so a user with many
// sessions cannot grow it without bound.
const judgmentRiskMaxFileBytes int64 = 256 << 10

const (
	judgmentRiskDefaultMaxSessions = 512
	judgmentRiskDefaultTTL         = 24 * time.Hour
)

// judgmentRiskEntry carries the score and when it was last raised. It is
// stored as an object; the legacy bare-integer format is accepted on read.
type judgmentRiskEntry struct {
	Score     int       `json:"score"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UnmarshalJSON 兼容历史格式 {"scores":{"sid":90}}；无时间戳条目按「现在」
// 解释，随 TTL 自然过期。
func (e *judgmentRiskEntry) UnmarshalJSON(b []byte) error {
	var score int
	if err := json.Unmarshal(b, &score); err == nil {
		e.Score = score
		e.UpdatedAt = time.Now().UTC()
		return nil
	}
	type plain judgmentRiskEntry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = judgmentRiskEntry(p)
	return nil
}

type judgmentRiskState struct {
	Scores map[string]judgmentRiskEntry `json:"scores"`
}

// judgmentRiskLimits is passed through helper.Options; zero fields fall back
// to the documented defaults.
type judgmentRiskLimits struct {
	MaxSessions int
	TTL         time.Duration
}

func (l judgmentRiskLimits) normalized() judgmentRiskLimits {
	if l.MaxSessions <= 0 {
		l.MaxSessions = judgmentRiskDefaultMaxSessions
	}
	if l.TTL <= 0 {
		l.TTL = judgmentRiskDefaultTTL
	}
	return l
}

// riskLimits maps helper.Options onto the risk storage limits.
func riskLimits(opts Options) judgmentRiskLimits {
	return judgmentRiskLimits{MaxSessions: opts.RiskMaxSessions, TTL: opts.RiskTTL}
}

func judgmentRiskPath(home string) string {
	return filepath.Join(home, ".axivow", "judgment-risk.json")
}

// loadJudgmentRisk returns the live scores, dropping entries older than
// limits.TTL. A missing or unreadable file yields an empty map.
func loadJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits) map[string]int {
	limits = limits.normalized()
	data, err := os.ReadFile(judgmentRiskPath(home))
	if err != nil {
		return map[string]int{}
	}
	var state judgmentRiskState
	if json.Unmarshal(data, &state) != nil || state.Scores == nil {
		return map[string]int{}
	}
	out := make(map[string]int, len(state.Scores))
	for id, entry := range state.Scores {
		if entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		out[id] = entry.Score
	}
	return out
}

// saveJudgmentRisk atomically rewrites the risk file, pruning expired and
// lowest-scoring sessions down to limits.MaxSessions and the file-size cap.
// Unchanged scores keep their original UpdatedAt so an old session can expire
// instead of being refreshed by every unrelated judgment.
func saveJudgmentRisk(home string, now time.Time, limits judgmentRiskLimits, scores map[string]int) {
	limits = limits.normalized()
	path := judgmentRiskPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	previous := map[string]judgmentRiskEntry{}
	if data, err := os.ReadFile(path); err == nil {
		var state judgmentRiskState
		if json.Unmarshal(data, &state) == nil {
			previous = state.Scores
		}
	}
	type ranked struct {
		id    string
		entry judgmentRiskEntry
	}
	rankedScores := make([]ranked, 0, len(scores))
	for id, score := range scores {
		entry := judgmentRiskEntry{Score: score, UpdatedAt: now}
		if old, ok := previous[id]; ok && old.Score == score {
			entry.UpdatedAt = old.UpdatedAt
		}
		if entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > limits.TTL {
			continue
		}
		rankedScores = append(rankedScores, ranked{id: id, entry: entry})
	}
	sort.Slice(rankedScores, func(i, j int) bool {
		if rankedScores[i].entry.Score != rankedScores[j].entry.Score {
			return rankedScores[i].entry.Score > rankedScores[j].entry.Score
		}
		return rankedScores[i].entry.UpdatedAt.After(rankedScores[j].entry.UpdatedAt)
	})
	state := judgmentRiskState{Scores: map[string]judgmentRiskEntry{}}
	var size int64
	for _, it := range rankedScores {
		if len(state.Scores) >= limits.MaxSessions {
			break
		}
		state.Scores[it.id] = it.entry
		b, _ := json.Marshal(it.entry)
		size += int64(len(it.id)) + int64(len(b)) + 8
		if size > judgmentRiskMaxFileBytes {
			delete(state.Scores, it.id)
			break
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".judgment-risk-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	if tmp.Chmod(0o600) != nil || writeAll(tmp, data) != nil || tmp.Close() != nil {
		return
	}
	_ = os.Rename(name, path)
}

func writeAll(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

// sessionRiskGapReason marks a sync control point whose Backend session risk
// could not be consulted. It is reported as a coverage gap, never as "safe".
const sessionRiskGapReason = "session_risk_unavailable"

// sessionRiskMaxAge bounds how old the daemon-written cache may be. The daemon
// refreshes it every 5 seconds; an older file means the signal is not current
// and must not be used to block or to claim the session was checked.
const sessionRiskMaxAge = 30 * time.Second

type helperSessionRiskEntry struct {
	RiskScore int    `json:"risk_score"`
	AlertID   string `json:"alert_id,omitempty"`
}

type helperSessionRiskCache struct {
	UpdatedAt string                            `json:"updated_at"`
	Sessions  map[string]helperSessionRiskEntry `json:"sessions"`
}

// backendSessionRiskScore resolves the current native session's risk from the
// daemon-written cache. checked is false when the cache is missing, corrupt,
// stale or there is no native session id; callers must record a coverage gap.
// A fresh cache without an entry is a valid "no elevated risk" answer.
func backendSessionRiskScore(policyPath, sessionID string) (float64, string, bool) {
	if policyPath == "" || sessionID == "" {
		return 0, "", false
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(policyPath), "session-risk.json"))
	if err != nil {
		return 0, "", false
	}
	var cache helperSessionRiskCache
	if json.Unmarshal(data, &cache) != nil || cache.Sessions == nil {
		return 0, "", false
	}
	updated, err := time.Parse(time.RFC3339, cache.UpdatedAt)
	if err != nil || time.Since(updated) > sessionRiskMaxAge {
		return 0, "", false
	}
	entry := cache.Sessions[sessionID]
	return float64(entry.RiskScore), entry.AlertID, true
}

// sessionIDFor 返回归一化后的原生会话 ID（顶层与桥接嵌套字段）。
func sessionIDFor(event map[string]any) string {
	return NormalizeEnvelope(event).SessionID
}

// NativeDeny is the exported product-native deny builder. The Hook CLI uses it
// for policy-driven denies outside the helper (for example oversize input).
func NativeDeny(product adapter.ProductID, eventName, reason string) []byte {
	return judgeDenyFor(product, eventName, reason)
}

// recordJudgeDeny writes the deny decision for a fail-closed judgment failure.
func recordJudgeDeny(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, eventName, reason string, trigger FailureTrigger, targetEventID string) {
	envelope, _ := normalizePayload(payload)
	recordDenyDecision(opts, DecisionAudit{
		Product:       product,
		EventName:     eventName,
		SessionID:     envelope.SessionID,
		InstanceID:    instanceID,
		Reason:        reason,
		PolicyVersion: policy.Version,
		Trigger:       trigger,
		TargetEventID: targetEventID,
	}, payload)
}

// applyJudgeFailure applies D1=C to a judge failure. Observe (including shadow)
// and offline never deny; only enforce + explicit fail_closed + failure_mode=
// closed denies.
func applyJudgeFailure(opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID, eventName, targetEventID string, trigger FailureTrigger) []byte {
	envelope, _ := normalizePayload(payload)
	shadow := policy.Runtime.Judgment != nil && policy.Runtime.Judgment.Sync.Shadow
	outcome := DecideFailure(trigger, FailurePolicy{
		Observe:    PolicyObserve(policy) || shadow,
		FailClosed: opts.FailClosed != nil && opts.FailClosed[product],
		Offline:    opts.Offline,
		SyncEvent:  true,
	})
	if outcome.Deny {
		recordJudgeDeny(opts, product, payload, policy, instanceID, eventName, outcome.Reason, trigger, targetEventID)
		return judgeDenyFor(product, eventName, outcome.Reason)
	}
	if outcome.GapReason != "" {
		recordDegradedGap(opts, product, eventName, envelope.SessionID, instanceID, outcome.GapReason, outcome.Detail)
	}
	return nil
}

// resolvingSessions single-flights background PID resolution per product and
// session so a burst of hook events cannot enumerate the process table N times.
var resolvingSessions sync.Map

// resolveSessionPIDInBackground resolves the owning AI client after the hook
// response was written. hookPID is the CLI process captured before the adapter
// handler ran; 0 falls back to the current session record. Failures only affect
// the Kill Switch's precision and never change the decision.
func resolveSessionPIDInBackground(spoolPath, sessionID, product string, hookPID int) {
	key := product + "|" + sessionID
	if _, loaded := resolvingSessions.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	go func() {
		defer resolvingSessions.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = runtime.ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, hookPID)
	}()
}

func judgeDenyFor(product adapter.ProductID, eventName, reason string) []byte {
	switch product {
	case "antigravity":
		return antigravity.JudgeDeny(eventName, reason)
	case "claude-code":
		return claudecode.JudgeDeny(eventName, reason)
	case "codex":
		return codex.JudgeDeny(eventName, reason)
	case "cursor":
		return cursor.JudgeDeny(eventName, reason)
	case "kilocode":
		return kilocode.JudgeDeny(reason)
	case "qoder", "qoder-cn":
		return qoder.JudgeDeny(eventName, reason)
	case "workbuddy":
		return workbuddy.JudgeDeny(eventName, reason)
	case "hermes":
		return hermes.JudgeDeny(eventName, reason)
	case "cline":
		return cline.JudgeDeny(eventName, reason)
	case "openclaw":
		return openclaw.JudgeDeny(eventName, reason)
	case "deepseek-harness":
		// DeepSeek Harness 只接受两个同步控制点的类型化决策；输出形状与
		// adapter/deepseekharness 的 hookResponse 一致（该 adapter 未导出
		// JudgeDeny）。非同步事件不输出决策。
		switch eventName {
		case "agent/pre-step", "tools/pre-execute":
			data, err := json.Marshal(map[string]string{"action": "deny", "reason": reason})
			if err != nil {
				return nil
			}
			return append(data, '\n')
		default:
			return nil
		}
	default:
		return nil
	}
}

func syncMinConfidence(value float64) float64 {
	if value <= 0 || value > 1 {
		return 0.8
	}
	return value
}

const (
	// syncJudgmentGapUnknownProduct 表示信封/路由给出的产品没有事件目录。
	syncJudgmentGapUnknownProduct = "sync_catalog_unknown_product"
	// syncJudgmentGapUnknownEvent 表示事件名不在该产品已注册的事件目录中。
	syncJudgmentGapUnknownEvent = "sync_catalog_unknown_event"
	// syncJudgmentGapProductUnsupported 表示事件是已验证的同步控制点，但该
	// 产品尚未接入同步 AI 研判。
	syncJudgmentGapProductUnsupported = "sync_judgment_product_unsupported"
)

// judgeEventAllowed 判断 (product, eventName) 是否允许执行同步 AI 研判。
// 返回第二个值非空表示目录无法确认该事件，调用方应记录覆盖缺口。
//
// 未配置 sync.Events 时不再使用 Claude 事件名白名单，而是按产品查询 runtime
// 的同步事件目录：只有已验证的同步控制点才允许调用模型。已注册但只观察的
// 事件不产生缺口，因为它们本来就不应进入同步研判。
func judgeEventAllowed(product adapter.ProductID, configured []string, eventName string) (bool, string) {
	if eventName == "" {
		return false, coverageGapEventNameMissing
	}
	registered := runtime.RegisteredEventsFor(string(product))
	if registered == nil {
		return false, syncJudgmentGapUnknownProduct
	}
	known := false
	for _, name := range registered {
		if name == eventName {
			known = true
			break
		}
	}
	if !known {
		return false, syncJudgmentGapUnknownEvent
	}
	if !runtime.IsSynchronousEvent(string(product), eventName) {
		return false, ""
	}
	for _, allowed := range configured {
		if allowed == eventName {
			return true, ""
		}
	}
	return len(configured) == 0, ""
}

// syncJudgmentProductSupported 列出已接入同步 AI 研判的产品。事件目录存在
// 不代表该产品的 helper 同步链路已验证；能力仍由各 adapter 的 capabilities
// 报告（DeepSeek Harness 保持 pending_review，不声称已实机阻断）。
func syncJudgmentProductSupported(product adapter.ProductID) bool {
	switch product {
	case "claude-code", "codex", "cursor", "kilocode", "qoder", "qoder-cn", "workbuddy", "hermes", "cline", "openclaw", "deepseek-harness", "antigravity":
		return true
	default:
		return false
	}
}

func hashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:16])
}

// currentEventID returns the EventID of the observation the adapter wrote for
// this request, so policy decisions can carry the same target_event_id. It only
// scans records appended after the pre-handler spool offset.
func currentEventID(spoolPath string, offset int64, envelope Envelope) string {
	if spoolPath == "" {
		return ""
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, offset)
	if err != nil {
		return ""
	}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		switch rec.NativeEventName {
		case "AxivowPolicyDecision", runtime.CoverageGapEventName:
			continue
		}
		if envelope.SessionID != "" && rec.NativeSessionID != "" && rec.NativeSessionID != envelope.SessionID {
			continue
		}
		if envelope.EventName != "" && rec.NativeEventName != envelope.EventName {
			continue
		}
		if rec.EventID != "" {
			return rec.EventID
		}
	}
	return ""
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// resolveAdapter routes one request to a product adapter. The product may be
// carried by the x-axivow-agent-product header or the /v1/hook/<product> path.
func resolveAdapter(r *http.Request, opts Options) (adapter.ProductID, integration.Adapter) {
	product := adapter.ProductID(strings.TrimSpace(r.Header.Get("x-axivow-agent-product")))
	if product == "" {
		for _, prefix := range []string{"/v1/hook/", "/v1/events/"} {
			if rest := strings.TrimPrefix(r.URL.Path, prefix); rest != r.URL.Path {
				product = adapter.ProductID(strings.Trim(strings.TrimSpace(rest), "/"))
				break
			}
		}
	}
	if product == "" {
		return "", opts.Adapter
	}
	if ad, ok := opts.Adapters[product]; ok {
		return product, ad
	}
	if opts.Adapter != nil && opts.Adapter.Descriptor().ID == product {
		return product, opts.Adapter
	}
	return product, nil
}

// BatchRequest is the observe-event batch envelope: the plugin forwards the
// same bridge envelope it would send per event. The hook process reuses it to
// POST one observation event at a time.
type BatchRequest struct {
	Schema      string               `json:"schema"`
	Events      []json.RawMessage    `json:"events"`
	LaunchImage *runtime.LaunchImage `json:"launch_image,omitempty"`
}

// BatchRejection reports one event the helper rejected inside an accepted batch.
type BatchRejection struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// BatchResponse summarizes an accepted observation batch.
type BatchResponse struct {
	Accepted int              `json:"accepted"`
	Rejected []BatchRejection `json:"rejected,omitempty"`
}

// handleEvents accepts a bounded batch of observation envelopes and feeds each
// through the product's HookHandler. One malformed event does not discard the
// rest; rejected entries are reported by index.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, opts Options) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	handler, ok := integration.HookHandlerFor(ad)
	if !ok {
		http.Error(w, "产品 "+string(ad.Descriptor().ID)+" 未提供同步 Hook 处理", http.StatusNotImplemented)
		return
	}
	var batch BatchRequest
	if err := json.Unmarshal(body, &batch); err != nil {
		http.Error(w, "批量事件格式无效", http.StatusBadRequest)
		return
	}
	if len(batch.Events) > MaxBatchEvents {
		http.Error(w, "批量事件数量超限", http.StatusBadRequest)
		return
	}
	budget := requestBudget(r.Header.Get("x-axivow-budget-ms"))
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(budget.ObserveMS)*time.Millisecond)
	defer cancel()
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	instanceID := ad.InstanceID(opts.Home)
	resp := BatchResponse{}
	for i, raw := range batch.Events {
		if err := ctx.Err(); err != nil {
			// 观察事件不得无限占用客户端预算；剩余事件显式拒绝。
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: "观察预算已用尽"})
			continue
		}
		var out bytes.Buffer
		var err error
		if _, ok := ad.(*integration.ClaudeCode); ok {
			var launch *runtime.LaunchImage
			if len(batch.Events) == 1 {
				launch = batch.LaunchImage
			}
			err = claudecode.HandleHookWithImage(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID, launch)
		} else {
			err = handler.HandleHook(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID)
		}
		if err != nil {
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: err.Error()})
			continue
		}
		resp.Accepted++
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// requestDecisionCache keeps the decision bytes for one x-axivow-request-id so a
// duplicated request (Kilo retry or double path) is handled exactly once.
const (
	hookRequestCacheTTL = 5 * time.Minute
	hookRequestCacheMax = 1024
)

type requestDecisionEntry struct {
	at       time.Time
	decision []byte
}

type requestDecisionCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]requestDecisionEntry
}

var hookRequestCache = newRequestDecisionCache(hookRequestCacheTTL, hookRequestCacheMax)

func newRequestDecisionCache(ttl time.Duration, max int) *requestDecisionCache {
	return &requestDecisionCache{ttl: ttl, max: max, entries: map[string]requestDecisionEntry{}}
}

func (c *requestDecisionCache) get(id string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok {
		return nil, false
	}
	if time.Since(entry.at) > c.ttl {
		delete(c.entries, id)
		return nil, false
	}
	return entry.decision, true
}

func (c *requestDecisionCache) put(id string, decision []byte) {
	if id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.max {
		for k := range c.entries {
			delete(c.entries, k)
			break
		}
	}
	c.entries[id] = requestDecisionEntry{at: time.Now(), decision: decision}
}

func (s *Server) authorised(r *http.Request) bool {
	got := r.Header.Get("x-axivow-capability")
	if got == "" {
		const prefix = "Bearer "
		if auth := r.Header.Get("Authorization"); len(auth) > len(prefix) && auth[:len(prefix)] == prefix {
			got = auth[len(prefix):]
		}
	}
	if len(got) != len(s.capability) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.capability)) == 1
}
