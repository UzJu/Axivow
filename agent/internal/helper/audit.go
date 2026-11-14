package helper

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 统一审计：阻断/拒绝写 AxivowPolicyDecision；允许但未检查/降级写
// AxivowCoverageGap。两类记录都去重，并带风暴上限，避免每个请求都落一条。
//
// 去重键包含 spool 路径，避免不同用户/测试实例之间互相抑制。

// auditNow 供测试注入时间。
var auditNow = time.Now

// auditDeduper 按 TTL 抑制重复记录；窗口结束后的第一条记录带上抑制数量。
type auditDeduper struct {
	mu         sync.Mutex
	ttl        time.Duration
	max        int
	seen       map[string]auditEntry
	suppressed map[string]int
}

type auditEntry struct {
	first time.Time
}

func newAuditDeduper(ttl time.Duration, max int) *auditDeduper {
	return &auditDeduper{ttl: ttl, max: max, seen: map[string]auditEntry{}, suppressed: map[string]int{}}
}

// allow 报告该 key 现在是否可以写入；窗口结束时会返回上一窗口被抑制的数量。
func (d *auditDeduper) allow(key string, now time.Time) (bool, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if entry, ok := d.seen[key]; ok {
		if now.Sub(entry.first) < d.ttl {
			d.suppressed[key]++
			return false, 0
		}
		suppressed := d.suppressed[key]
		delete(d.suppressed, key)
		d.seen[key] = auditEntry{first: now}
		return true, suppressed
	}
	if len(d.seen) >= d.max {
		for k := range d.seen {
			delete(d.seen, k)
			delete(d.suppressed, k)
			break
		}
	}
	d.seen[key] = auditEntry{first: now}
	return true, 0
}

// 包级去重器：decision 5 分钟 / 8192 条（覆盖 Kilo 双路径重复处理）；
// gap 10 秒窗口 / 4096 条。
var (
	decisionDeduper = newAuditDeduper(5*time.Minute, 8192)
	gapDeduper      = newAuditDeduper(10*time.Second, 4096)
)

// DecisionAudit 描述一次 Axivow 实际产生处置的决策。
type DecisionAudit struct {
	Product             adapter.ProductID
	EventName           string
	SessionID           string
	InstanceID          string
	Reason              string
	RuleID              string
	AlertID             string
	PolicyVersion       string
	Trigger             FailureTrigger
	DataClassesCoverage string
	// TargetEventID 必须与本次请求写入的 observation 事件 ID 一致，供 Backend
	// 把决策关联到运行时事件。空值回退到载荷摘要。
	TargetEventID string
	// Action/ExecutionStatus 由 runtime.DecisionLabelsFor 派生，不手工填写。
	Action          string
	ExecutionStatus string
}

// RecordDecisionAudit 是 CLI 侧写决策记录的入口。targetID 用于去重（同一
// 目标/原因 5 分钟内只写一条）。
func RecordDecisionAudit(opts Options, audit DecisionAudit, targetID string) {
	recordDenyDecision(opts, audit, []byte(targetID))
}

// recordDenyDecision 写入一次已执行的 deny 决策，并按 target_event_id|action|reason
// 去重。
func recordDenyDecision(opts Options, audit DecisionAudit, payload []byte) {
	if opts.SpoolPath == "" {
		return
	}
	audit.Action, audit.ExecutionStatus = runtime.DecisionLabelsFor(string(audit.Product), runtime.Decision{Action: runtime.ActionDeny})
	key := decisionKey(opts, audit, payload)
	if ok, _ := decisionDeduper.allow(key, auditNow()); !ok {
		return
	}
	writePolicyDecision(opts, audit, payload)
}

func decisionKey(opts Options, audit DecisionAudit, payload []byte) string {
	target := audit.TargetEventID
	if target == "" {
		target = hashPayload(payload)
	}
	return opts.SpoolPath + "|" + target + "|" + audit.Action + "|" + audit.Reason
}

// writePolicyDecision 写出与 Backend runtime.go 摄取字段兼容的决策事件。
func writePolicyDecision(opts Options, audit DecisionAudit, payload []byte) {
	envelope, _ := normalizePayload(payload)
	eventName := audit.EventName
	if eventName == "" {
		eventName = envelope.EventName
	}
	sessionID := audit.SessionID
	if sessionID == "" {
		sessionID = envelope.SessionID
	}
	sessionSource := envelope.SessionSource
	targetEventID := audit.TargetEventID
	if targetEventID == "" {
		targetEventID = hashPayload(payload)
	}
	now := time.Now().UTC()
	fields := map[string]any{
		"action":           audit.Action,
		"rule_id":          audit.RuleID,
		"alert_id":         audit.AlertID,
		"policy_version":   audit.PolicyVersion,
		"control_point":    eventName,
		"reason":           audit.Reason,
		"execution_status": audit.ExecutionStatus,
		"target_event_id":  targetEventID,
	}
	if audit.Trigger != "" {
		fields["failure_trigger"] = string(audit.Trigger)
	}
	if audit.DataClassesCoverage != "" {
		fields["data_classes_coverage"] = audit.DataClassesCoverage
	}
	_ = runtime.AppendEventRecord(opts.SpoolPath, runtime.EventRecord{
		EventID:         hashPayload(append(append([]byte(nil), payload...), []byte(now.Format(time.RFC3339Nano))...)),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    string(audit.Product),
		Surface:         runtime.DetectSurfaceFor(string(audit.Product)),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: audit.InstanceID,
		Fields:          fields,
		ObservedAt:      now,
	})
}

// RecordGapAudit 是 CLI 侧写覆盖缺口的入口。
func RecordGapAudit(opts Options, product adapter.ProductID, eventName, sessionID, instanceID, reason, detail string) {
	recordDegradedGap(opts, product, eventName, sessionID, instanceID, reason, detail)
}

// recordDegradedGap 写入一次「未检查/降级/放行」缺口，并按
// product|session|event|reason 在 10 秒窗口内聚合。
func recordDegradedGap(opts Options, product adapter.ProductID, eventName, sessionID, instanceID, reason, detail string) {
	if opts.SpoolPath == "" || reason == "" {
		return
	}
	key := opts.SpoolPath + "|" + string(product) + "|" + sessionID + "|" + eventName + "|" + reason
	ok, suppressed := gapDeduper.allow(key, auditNow())
	if !ok {
		return
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	fields := map[string]any{
		"reason": reason,
		"detail": detail,
	}
	if suppressed > 0 {
		fields["suppressed_count"] = suppressed
	}
	rec := runtime.EventRecord{
		EventID:         hex.EncodeToString(id),
		NativeEventName: runtime.CoverageGapEventName,
		AgentProduct:    string(product),
		Surface:         runtime.DetectSurfaceFor(string(product)),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: instanceID,
		NativeSessionID: sessionID,
		Fields:          fields,
		Coverage: []runtime.FieldCoverage{{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	}
	_ = runtime.AppendEventRecord(opts.SpoolPath, rec)
}
