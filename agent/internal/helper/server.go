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
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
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
	instanceID := ad.InstanceID(opts.Home)
	// Snapshot the spool before the handler appends the current event so the
	// judgment request does not carry it twice.
	history := snapshotJudgeHistory(opts.SpoolPath)
	var out bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(body), &out, policy, opts.SpoolPath, instanceID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Backend-published session risk is a local fast path: it can block the
	// next synchronous action even when the synchronous model is disabled or
	// slow. Rule deny/redact still wins through mergeHookOutput.
	blocked := false
	if deny, alertID := sessionRiskBlock(opts, product, body, policy, instanceID); len(deny) > 0 {
		merged := mergeHookOutput(out.Bytes(), deny)
		if !bytes.Equal(merged, out.Bytes()) {
			out.Reset()
			_, _ = out.Write(merged)
			blocked = true
			recordSessionRiskDecision(opts, product, body, policy, instanceID, alertID)
		}
	}
	// Contextual judgment runs after the deterministic path for every eligible
	// synchronous control point, not just when rules stayed silent. The rule
	// result is authoritative when it actually blocked or rewrote the action;
	// otherwise (allow/observe/would_block/no opinion) the model may escalate
	// to deny.
	if !blocked {
		if deny := judgeSync(r.Context(), opts, product, body, policy, instanceID, history); len(deny) > 0 {
			merged := mergeHookOutput(out.Bytes(), deny)
			out.Reset()
			_, _ = out.Write(merged)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Bytes())
}

// sessionRiskBlock applies the daemon-written Backend session risk cache before
// any model call. It does not depend on the synchronous model switch: an
// organization may enable continuous adjudication and a risk threshold without
// enabling synchronous model calls. Rule deny/redact remains authoritative.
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
	eventName, _ := event["hook_event_name"].(string)
	if !runtime.IsSynchronousEvent(string(product), eventName) {
		return nil, ""
	}
	if len(sync.Events) > 0 && !judgeEventAllowed(sync.Events, eventName) {
		return nil, ""
	}
	sessionID := sessionIDFor(product, event)
	score, alertID, checked := backendSessionRiskScore(opts.PolicyPath, sessionID)
	if !checked {
		_ = runtime.RecordCoverageGap(opts.SpoolPath, string(product), "", instanceID, sessionRiskGapReason,
			"后端会话风险缓存不可用、已过期或缺少会话 ID，本次未执行会话风险拦截")
	} else if score >= sync.RiskBlockThreshold {
		return judgeDenyFor(product, eventName, "session risk score exceeds threshold"), alertID
	}
	return nil, ""
}

// judgeSync asks the per-user helper's daemon bridge for a contextual verdict.
// It runs for every eligible synchronous control point after the deterministic
// rules produced their output: a rule deny/redact is never overridden, but a
// rule allow/observe/would_block/no-op can be escalated to deny by the model.
// The request carries the current (not yet persisted) event plus the session's
// recent scrubbed local events so the model sees the action in context.
func judgeSync(ctx context.Context, opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID string, history judgeHistory) []byte {
	switch product {
	case "claude-code", "codex", "cursor", "kilocode", "qoder", "qoder-cn", "workbuddy", "hermes", "cline", "openclaw":
	default:
		return nil
	}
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
	eventName, _ := event["hook_event_name"].(string)
	if !judgeEventAllowed(sync.Events, eventName) {
		return nil
	}
	// Auto-enabling all hook events must not turn observe-only events into
	// synchronous model calls. Only product-verified synchronous control
	// points can run the sync fallback; others are still covered by the alert
	// path.
	if !runtime.IsSynchronousEvent(string(product), eventName) {
		return nil
	}
	sessionID := sessionIDFor(product, event)
	if sync.CanaryPercent > 0 && sync.CanaryPercent < 100 {
		digest := sha256.Sum256(payload)
		if int(digest[0])%100 >= sync.CanaryPercent {
			return nil
		}
	}
	if !sync.Shadow && sync.RiskBlockThreshold > 0 && sessionID != "" {
		judgmentRiskMu.Lock()
		risk := loadJudgmentRisk(opts.Home)[sessionID]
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
		_ = runtime.RecordCoverageGap(opts.SpoolPath, string(product), "", instanceID, judgeHistoryGapReason, "本地会话历史读取失败，本次研判仅基于当前事件")
	}
	scrubbed := runtime.ScrubFieldsWith(policy.Sensitive.DetectorSet(), event)
	statePath := judgebridge.StatePath(opts.Home)
	timeout := time.Duration(sync.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 2 * time.Second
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
	resp, err := judgebridge.Judge(ctx, statePath, req, timeout+500*time.Millisecond)
	if err != nil {
		if sync.FailureMode == runtime.FailureModeClosed {
			return judgeDenyFor(product, eventName, "contextual judgment unavailable (fail closed)")
		}
		return nil
	}
	if resp.Verdict == "undetermined" && sync.FailureMode == runtime.FailureModeClosed {
		return judgeDenyFor(product, eventName, "contextual judgment undetermined (fail closed)")
	}
	if !resp.Shadow && sessionID != "" && resp.RiskScore > 0 {
		judgmentRiskMu.Lock()
		scores := loadJudgmentRisk(opts.Home)
		if resp.RiskScore > scores[sessionID] {
			scores[sessionID] = resp.RiskScore
		}
		saveJudgmentRisk(opts.Home, scores)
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
		resp.AlertID, resp.JudgmentID, resp.EffectiveAction, resp.SemanticsVersion, resp.Shadow, reason)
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
// A rule deny/redact always wins; otherwise a model deny replaces the rule
// allow/observe/no-op. A nil/empty model decision leaves the rule output
// untouched.
func mergeHookOutput(ruleOutput, judgeDeny []byte) []byte {
	if len(judgeDeny) == 0 || ruleOutputHeld(ruleOutput) {
		return ruleOutput
	}
	return judgeDeny
}

// ruleOutputHeld reports whether the deterministic handler's stdout is an
// actual block/deny or an input rewrite (redact/modify). Such output is the
// authoritative rule result and the contextual model must never override it.
// Empty output and "{}" (WorkBuddy's explicit no-op) are not held. Unknown
// output is kept because it cannot be proven safe to replace.
func ruleOutputHeld(output []byte) bool {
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

type judgmentRiskState struct {
	Scores map[string]int `json:"scores"`
}

func judgmentRiskPath(home string) string {
	return filepath.Join(home, ".axivow", "judgment-risk.json")
}

func loadJudgmentRisk(home string) map[string]int {
	data, err := os.ReadFile(judgmentRiskPath(home))
	if err != nil {
		return map[string]int{}
	}
	var state judgmentRiskState
	if json.Unmarshal(data, &state) != nil || state.Scores == nil {
		return map[string]int{}
	}
	return state.Scores
}

func saveJudgmentRisk(home string, scores map[string]int) {
	path := judgmentRiskPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(judgmentRiskState{Scores: scores})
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

func sessionIDFor(product adapter.ProductID, event map[string]any) string {
	if value := stringValue(event["session_id"]); value != "" {
		return value
	}
	switch product {
	case "cline":
		return stringValue(event["taskId"])
	case "cursor":
		return stringValue(event["conversation_id"])
	case "openclaw":
		if value := stringValue(event["session_id"]); value != "" {
			return value
		}
		return stringValue(event["run_id"])
	default:
		return ""
	}
}

func judgeDenyFor(product adapter.ProductID, eventName, reason string) []byte {
	switch product {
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

func judgeEventAllowed(events []string, eventName string) bool {
	if eventName == "" {
		return false
	}
	if len(events) == 0 {
		switch eventName {
		case "PreToolUse", "PermissionRequest", "UserPromptSubmit":
			return true
		default:
			return false
		}
	}
	for _, allowed := range events {
		if allowed == eventName {
			return true
		}
	}
	return false
}

func hashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:16])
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
	Schema string            `json:"schema"`
	Events []json.RawMessage `json:"events"`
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
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	instanceID := ad.InstanceID(opts.Home)
	resp := BatchResponse{}
	for i, raw := range batch.Events {
		var out bytes.Buffer
		if err := handler.HandleHook(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID); err != nil {
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: err.Error()})
			continue
		}
		resp.Accepted++
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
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
