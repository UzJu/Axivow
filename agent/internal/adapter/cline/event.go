// Cline Hook 的 spool 记录：把已脱敏的观察事件、策略决定和覆盖缺口追加到本地
// 事件文件，供 Agent daemon 上报。契约见 docs/architecture/cline-adapter-hooks.md。
//
// 记录必须反映实际输出：只有三个同步控制点的 deny 会写出 cancel，其余 deny 只是
// would_block；Cline 文件式 hook 不能改写入参，redact 永远只能是 would_redact。
// 记录顺序固定为：DLP 脱敏 → 写 spool；原始载荷脱敏失败时置空并声明覆盖缺口。

package cline

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// Axivow 自有事件名与字段标记，不冒充 Cline 原生字段。
const (
	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"

	dlpMetadataField = "_axivow_dlp"
	rawPayloadField  = "native_payload"

	gapReasonOversize    = "oversize_hook_input"
	gapReasonUnparseable = "unparseable_hook_input"

	// gapDetailMaxRunes 限制 coverage gap 的 detail 长度（字符数）。
	gapDetailMaxRunes = 200
)

// recordHookEvents 把一个观测事件和（命中规则时的）策略决定写入 spool。传入
// 字段必须是 DLP 脱敏后的结果；原始载荷只以脱敏形式记录。findings 是内置规则
// 的命中（已按同步点重算），ruleCoverage 是规则评估新增的覆盖缺口。Cline 不回执
// hook 决策是否生效，也不调用 runtime.RecordSessionPID：hook 进程是短生命周期
// 进程，记录的 PID 无法用于按会话终止。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, d runtime.Decision, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, agentInstanceID string) {
	if agentInstanceID == "" {
		agentInstanceID = clineInstanceID()
	}
	emitted := emittedDecision(e, d)
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+1)
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	// Cline 文件式 hook 不能改写 payload，applied 恒为 false；这里只声明事件
	// 落盘前做过不可逆脱敏，不声称已执行策略改写。
	if metadata := dlp.Metadata(false); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	coverage = ruleexec.AppendCoverage(coverage, ruleCoverage)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)
	if !ok {
		// 无法解析的原始载荷整条丢弃，避免未检查内容或凭证落盘。
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{
			Path: rawPayloadField, State: runtime.CoverageNotCollected,
			Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: nativeEventName(e.HookName),
		AgentProduct:    productID,
		ProductVersion:  e.ClineVersion,
		AdapterVersion:  adapterVersion,
		Surface:         string(surfaceFor(e.HookName)),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if d.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, emitted)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          d.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.HookName,
		"reason":           emitted.Reason,
		"execution_status": execStatus,
		"target_event_id":  obs.EventID,
		"detected":         categoriesOf(dlp),
	}
	if field := ruleexec.FindingsField(findings); len(field) > 0 {
		decisionFields["findings"] = field
	}
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: policyDecisionEventName,
		AgentProduct:    productID,
		ProductVersion:  e.ClineVersion,
		AdapterVersion:  adapterVersion,
		Surface:         string(surfaceFor(e.HookName)),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// emittedDecision 返回 writeDecision 实际会输出的决策，供事件记录使用。
//
// runtime.Decide 依据 normalize 后的事件名判断可阻断性，因此 SDK tool_call
// （展示为 PreToolUse）或观察事件可能得到 ActionDeny；但 writeDecision 只看原始
// hookName，这些事件不会输出 cancel。记录必须降级为 would_block / not_applied，
// 不能使用 DecisionLabelsFor 直接标成 denied / emitted_deny。
func emittedDecision(e HookEvent, d runtime.Decision) runtime.Decision {
	switch d.Action {
	case runtime.ActionRedact:
		// Cline 未注册任何可改写控制点；即使策略层意外返回 redact，也不能声称
		// 已执行改写。Reason 与真实输出一致，规则归属仍由 rule_id 保留。
		return runtime.Decision{
			Action:      runtime.ActionAllow,
			WouldAction: runtime.ActionRedact,
			RuleID:      d.RuleID,
			Replacement: d.Replacement,
			Reason:      "Cline 文件式 hook 不能改写入参，仅记录 would_redact，未执行脱敏",
		}
	case runtime.ActionDeny:
		if !decisionSupported(e) {
			return runtime.Decision{
				Action:      runtime.ActionAllow,
				WouldAction: runtime.ActionDeny,
				RuleID:      d.RuleID,
				Reason:      d.Reason,
			}
		}
	}
	return d
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写错误概述，不写原始
// 载荷；spoolPath 为空时不记录。写入失败不影响 Hook 的 fail-open 语义。
func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string) {
	if spoolPath == "" {
		return
	}
	if agentInstanceID == "" {
		agentInstanceID = clineInstanceID()
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: coverageGapEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		// 输入无法解析，无法按 payload 推断表面；不借用进程信号猜测。
		Surface:         "unknown",
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": errSummary(cause),
		},
		Coverage: []runtime.FieldCoverage{{
			Path: rawPayloadField, State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
}

// sessionIdentity 返回原生会话 ID 与来源。Cline 以 taskId 为原生会话 ID；缺失时
// 用 workspaceRoots 派生稳定的 synthetic key（只哈希路径，不读取文件内容），
// 完全无会话证据时使用固定常量，绝不逐事件随机生成，否则同一任务会被拆成多个
// 会话。
func sessionIdentity(e HookEvent) (string, string) {
	if e.TaskID != "" {
		return e.TaskID, "native"
	}
	if len(e.WorkspaceRoots) > 0 {
		sum := sha256.Sum256([]byte(strings.Join(e.WorkspaceRoots, "\x00")))
		return "workspace-" + hex.EncodeToString(sum[:8]), "synthetic"
	}
	return "synthetic-unknown", "synthetic"
}

// clineInstanceID 是 agentInstanceID 缺失时的稳定兜底标识，不与其他产品合并。
func clineInstanceID() string {
	home, _ := os.UserHomeDir()
	return InstanceID(home)
}

// categoriesOf 汇总命中分类，供策略决定事件追溯。
func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, d := range dlp.Detections {
		out = append(out, d.Category)
	}
	return out
}

// errSummary 把错误压缩成单行概述，避免 detail 携带原始载荷或换行。
func errSummary(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if utf8.RuneCountInString(msg) > gapDetailMaxRunes {
		msg = string([]rune(msg)[:gapDetailMaxRunes])
	}
	return msg
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
