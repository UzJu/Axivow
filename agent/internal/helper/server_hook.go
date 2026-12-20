package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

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
	// 返回上次的决策，绝不重复调用授权/研判。缓存键必须绑定载荷内容：
	// request-id 由客户端生成，复用同一 id 发送不同 body 时不得沿用旧决策。
	requestID := strings.TrimSpace(r.Header.Get("x-axivow-request-id"))
	requestKey := ""
	if requestID != "" {
		requestKey = hookRequestCacheKey(requestID, body)
		if cached, ok := hookRequestCache.get(requestKey); ok {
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
	envelope, rawEvent := normalizePayload(body)
	if product == "" {
		product = ad.Descriptor().ID
	}
	if product == "" && envelope.Product != "" {
		product = adapter.ProductID(envelope.Product)
	}
	if rawEvent != nil && product != "" {
		envelope = NormalizeEnvelopeForProduct(rawEvent, string(product))
	}
	instanceID := ad.InstanceID(opts.Home)
	// Capture the real hook PID before the adapter runs. The adapter must not
	// record the helper's own PID as the hook process.
	hookPID := 0
	if envelope.SessionID != "" && opts.SpoolPath != "" {
		if rec, err := runtime.LoadSessionPID(filepath.Dir(opts.SpoolPath), envelope.SessionID); err == nil &&
			strings.EqualFold(rec.EffectiveProduct(), string(product)) {
			hookPID = rec.HookProcessPID()
		}
	}
	// Snapshot the spool before the handler appends the current event so the
	// judgment request does not carry it twice.
	history := snapshotJudgeHistory(opts.SpoolPath)
	var out bytes.Buffer
	err = func() error {
		restore := runtime.DeferAdapterSessionPIDResolution()
		defer restore()
		return handler.HandleHook(bytes.NewReader(body), &out, policy, opts.SpoolPath, instanceID)
	}()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Rollback mode (DeferPIDResolution=false) keeps synchronous resolution
	// before the response without recording the helper PID.
	if envelope.SessionID != "" && opts.SpoolPath != "" && !opts.defersPIDResolution() {
		resolveSessionPIDNow(opts.SpoolPath, envelope.SessionID, string(product), hookPID)
	}
	// 事件名缺失/信封不可解析时只记录一次覆盖缺口；后续 session risk 与同步
	// 研判会看到同一个 CoverageGap 并直接拒绝，不重复写入。
	recordEnvelopeCoverageGap(opts, string(product), instanceID, envelope)
	// 策略缺失/过期/损坏时决策按 observe 降级；端点必须留下缺口，不能把
	// “没有可执行策略”表现为已检查通过。
	if reason := policyStatusGap(policy); reason != "" {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			reason, "本地策略不可执行，本次按 observe 路径处理")
	}
	// decision 的 target_event_id 必须与 adapter 刚写入的 observation 一致，
	// 否则 Backend 无法把执行结果关联到运行时事件。
	targetEventID := currentEventID(opts.SpoolPath, history.EndOffset, envelope)
	if targetEventID == "" {
		targetEventID = hashPayload(body)
	}
	blocked := false
	// 上游插件发送了紧凑/截断信封时，本次分析没有完整输入。记录缺口；在显式
	// fail_closed 且策略为 enforce 的同步控制点上按输入未检查拒绝，绝不在缺少
	// 工具参数的情况下给出“安全”结论。
	if deny := truncatedInputDecision(opts, product, envelope, instanceID, policy, targetEventID, body); len(deny) > 0 {
		merged := mergeHookOutput(out.Bytes(), deny)
		if !bytes.Equal(merged, out.Bytes()) {
			out.Reset()
			_, _ = out.Write(merged)
		}
		blocked = true
	}
	// Kill Switch 持久阻断优先于 session risk 与模型研判：被终止的会话必须在
	// Backend 离线时仍然被拒绝。状态不可读/损坏时按 D1=C 处理并记录缺口。
	if !blocked {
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
	// 工具与数据授权已从产品移除：工具调用不再经过人工审批或授权注册表，
	// 只由确定性策略与会话研判决定是否阻断。
	remaining := ctx.Err()
	// Contextual judgment runs after the deterministic path for every eligible
	// synchronous control point, not just when self-protection stayed silent.
	// A deterministic block/modify result is authoritative: the model cannot
	// override it, so a judgment would only spend budget and record a decision
	// the client never sees. Observe/allow output still goes through judgment.
	deterministicHeld := deterministicOutputHeld(out.Bytes())
	if !blocked && remaining == nil && !deterministicHeld {
		if deny := judgeSyncWithBudget(ctx, opts, product, body, policy, instanceID, history, budget, targetEventID); len(deny) > 0 {
			merged := mergeHookOutput(out.Bytes(), deny)
			out.Reset()
			_, _ = out.Write(merged)
		}
	} else if remaining != nil && !blocked && !deterministicHeld {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			"hook_judgment_budget_expired", "同步研判预算在决策前耗尽，本次未研判")
	}
	decision := out.Bytes()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(decision)
	if requestKey != "" {
		hookRequestCache.put(requestKey, append([]byte(nil), decision...))
	}
	if envelope.SessionID != "" && opts.SpoolPath != "" && opts.defersPIDResolution() {
		resolveSessionPIDInBackground(opts.SpoolPath, envelope.SessionID, string(product), hookPID)
	}
}

// truncatedInputDecision handles an upstream-compacted envelope. The adapter
// could not see the removed payload fields, so this event must never be judged
// as checked. It always records a coverage gap; only an enforce policy with
// explicit fail_closed on a verified synchronous control point denies.
func truncatedInputDecision(opts Options, product adapter.ProductID, envelope Envelope, instanceID string, policy runtime.PolicyBundle, targetEventID string, payload []byte) []byte {
	if !envelope.Truncated {
		return nil
	}
	recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
		"hook_input_truncated", "上游插件发送了紧凑/截断信封，本次未分析完整输入")
	outcome := DecideFailure(FailureInputUnchecked, FailurePolicy{
		Observe:    PolicyObserve(policy),
		FailClosed: explicitFailClosed(opts, product),
		Offline:    opts.Offline,
		SyncEvent:  runtime.IsSynchronousEvent(string(product), envelope.EventName),
	})
	if !outcome.Deny {
		return nil
	}
	deny := judgeDenyFor(product, envelope.EventName, outcome.Reason)
	if len(deny) == 0 {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			"fail_closed_deny_shape_unavailable", "该控制点没有可用的原生拒绝形状，未输出阻断决策")
		return nil
	}
	recordDenyDecision(opts, DecisionAudit{
		Product:       product,
		EventName:     envelope.EventName,
		SessionID:     envelope.SessionID,
		InstanceID:    instanceID,
		Reason:        outcome.Reason,
		PolicyVersion: policy.Version,
		Trigger:       FailureInputUnchecked,
		TargetEventID: targetEventID,
	}, payload)
	return deny
}

// policyStatusGap reports a policy snapshot that cannot enforce. Active/mode
// observe is a normal configuration and yields no gap.
func policyStatusGap(policy runtime.PolicyBundle) string {
	switch policy.Runtime.Status {
	case runtime.PolicyStatusExpiredFailOpen:
		return "policy_expired_fail_open"
	case runtime.PolicyStatusInvalid:
		return "policy_invalid"
	case runtime.PolicyStatusMissing:
		return "policy_missing"
	default:
		return ""
	}
}

// hookRequestCacheKey binds a client request id to the exact payload bytes so a
// replayed id with different content never reuses an older decision.
func hookRequestCacheKey(requestID string, body []byte) string {
	sum := sha256.Sum256(body)
	return requestID + ":" + hex.EncodeToString(sum[:])
}
