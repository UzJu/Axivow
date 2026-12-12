package helper

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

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
		Budget{ClientMS: MaxWaitMS, WaitMS: MaxWaitMS, JudgeMS: MaxWaitMS, ObserveMS: defaultObserveMS}, "")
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
	payloadHash := hashPayload(payload)
	// Canary bucketing must stay stable for the whole session: the old payload
	// hash moved a session between arms on every event, so its judgments were
	// not comparable. Prefer the native session, then the product
	// install/endpoint, then the observation event, then the payload hash.
	canaryID := canaryIdentity(sessionID, instanceID, targetEventID, payloadHash)
	if !canaryAllows(sync.CanaryPercent, canaryID) {
		return nil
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
	requestID := payloadHash
	// 当前事件的研判 ID 必须与 adapter 写入 spool 的 observation 一致，否则
	// 后端按 current_event_id 关联告警证据时会引用一个不存在的事件。载荷哈希
	// 只作为幂等 request_id，在没有 observation 时兜底。
	currentID := strings.TrimSpace(targetEventID)
	if currentID == "" {
		currentID = requestID
	}
	current := judgebridge.Event{
		EventID:         currentID,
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
		CurrentEventID: currentID,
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
	// A shadow judgment and a deliberate risk-gate skip are not detection
	// failures: failure_mode=closed only denies when detection actually failed.
	if resp.Verdict == "undetermined" && sync.FailureMode == runtime.FailureModeClosed &&
		!resp.Shadow && resp.ErrorCode != "risk_gate_skipped" {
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
