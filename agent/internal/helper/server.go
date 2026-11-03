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
	var out bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(body), &out, policy, opts.SpoolPath, instanceID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Contextual judgment is an escalation after the deterministic path: it
	// never overrides a rule deny and only runs when no rule wrote a decision.
	// WorkBuddy uses "{}" as its explicit no-op, so treat that as empty too.
	noDecision := out.Len() == 0 || strings.TrimSpace(out.String()) == "{}"
	if noDecision {
		if deny := judgeSync(r.Context(), opts, product, body, policy, instanceID); len(deny) > 0 {
			out.Reset()
			out.Write(deny)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Bytes())
}

// judgeSync asks the per-user helper's daemon bridge for a contextual verdict.
// Only Claude Code's verified action-before control points are eligible in the
// first rollout; other products remain async-only until their E2E matrix
// proves the output contract.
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

func judgeSync(ctx context.Context, opts Options, product adapter.ProductID, payload []byte, policy runtime.PolicyBundle, instanceID string) []byte {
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
	if sync.CanaryPercent > 0 && sync.CanaryPercent < 100 {
		digest := sha256.Sum256(payload)
		if int(digest[0])%100 >= sync.CanaryPercent {
			return nil
		}
	}
	sessionID := sessionIDFor(product, event)
	if !sync.Shadow && sync.RiskBlockThreshold > 0 && sessionID != "" {
		judgmentRiskMu.Lock()
		risk := loadJudgmentRisk(opts.Home)[sessionID]
		judgmentRiskMu.Unlock()
		if float64(risk) >= sync.RiskBlockThreshold {
			return judgeDenyFor(product, eventName, "session risk score exceeds threshold")
		}
	}
	scrubbed := runtime.ScrubFieldsWith(policy.Sensitive.DetectorSet(), event)
	statePath := judgebridge.StatePath(opts.Home)
	timeout := time.Duration(sync.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	requestID := hashPayload(payload)
	req := judgebridge.Request{
		RequestID:      requestID,
		PolicyVersion:  policy.Version,
		ControlPoint:   eventName,
		CurrentEventID: requestID,
		DeadlineMS:     int(timeout / time.Millisecond),
		Events: []judgebridge.Event{{
			EventID:         requestID,
			AgentProduct:    string(product),
			Surface:         runtime.DetectSurfaceFor(string(product)),
			NativeEventName: eventName,
			NativeSessionID: sessionID,
			OSUserID:        runtime.OSUserID(),
			AgentInstanceID: instanceID,
			Normalized:      scrubbed.Fields,
			ObservedAt:      time.Now().UTC(),
		}},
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
	if sessionID != "" && resp.RiskScore > 0 {
		judgmentRiskMu.Lock()
		scores := loadJudgmentRisk(opts.Home)
		if resp.RiskScore > scores[sessionID] {
			scores[sessionID] = resp.RiskScore
		}
		saveJudgmentRisk(opts.Home, scores)
		judgmentRiskMu.Unlock()
	}
	if sync.Shadow {
		return nil
	}
	if resp.Verdict != "malicious" || resp.Confidence < syncMinConfidence(sync.MinConfidence) {
		return nil
	}
	reason := resp.Rationale
	if reason == "" {
		reason = "contextual judgment classified this action as malicious"
	}
	return judgeDenyFor(product, eventName, "contextual risk: "+reason)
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
