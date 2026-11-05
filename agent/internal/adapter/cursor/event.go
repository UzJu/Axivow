// Cursor Hook 的同步处理：读取 stdin、DLP、策略决策、跨作用域去重与 spool 记录。
// 契约见 docs/architecture/cursor-adapter-hooks.md §5.4/§6。
//
// 解析与 normalize 在 hook.go，stdout 决策输出在 output.go；本文件负责把一次
// Hook 调用串起来，并保证未检查的内容不会上报。

package cursor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

const (
	// maxHookInput 限制 Hook 输入大小（契约 §6：超过 1 MiB 丢弃并记录覆盖缺口）。
	maxHookInput = 1 << 20

	gapReasonOversize    = "载荷超过 1 MiB，已丢弃"
	gapReasonUnparseable = "载荷无法解析，已丢弃"

	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"
	dlpMetadataField        = "_axivow_dlp"
)

// RuntimeOptions 携带由 Agent YAML 控制、影响同步决策输出的运行时开关。
// 零值等价于默认行为（允许 preToolUse 改写）；调用方必须显式传入配置值。
type RuntimeOptions struct {
	// RedactAllowUpdatedInput 对应
	// integrations.cursor.redact_allow_updated_input。false 时 redact 不得输出
	// allow+updated_input，必须降级为 deny。
	RedactAllowUpdatedInput bool
	// StatePath 是 Axivow 自有的 cursor-integration.json。处理事件成功后在该
	// 文件记录 last_hook_event_at；为空时不写。
	StatePath string
	// EvidencePath 是 spool 同目录的 cursor-hook-evidence.json。状态文件可能由
	// root 安装者写入、普通用户 Hook 进程不可写，证据文件是能力上报的回退来源。
	EvidencePath string
}

// hookEventEvidenceInterval 限制 last_hook_event_at 的落盘频率，避免每个 Hook
// 事件都抢状态锁；首次事件总是写入，因此 pending_review 能及时转为 supported。
const hookEventEvidenceInterval = time.Minute

// HandleHook 读取一个 Cursor Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。保留旧签名，默认允许
// preToolUse 自动改写。
//
// 顺序遵循契约：限读 1 MiB → 剥离 BOM → 解析（失败写覆盖缺口）→ normalize →
// DLP → Decide → 去重 → 记录 → 输出决策。去重命中时跳过 spool 写入，但 stdout
// 决策照常输出；解析失败或超限时 stdout 保持为空，不把未检查内容上报。
func HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, agentInstanceID string) error {
	return HandleHookWithOptions(stdin, stdout, policy, spoolPath, agentInstanceID, RuntimeOptions{RedactAllowUpdatedInput: true})
}

// HandleHookWithOptions 是 HandleHook 的可配置版本，把配置中的改写开关一路
// 传到决策输出与事件记录。
func HandleHookWithOptions(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, opts RuntimeOptions) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Cursor Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	event, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口。
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}

	normalized := normalize(event)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// 内置规则默认 observe；block 只在 Cursor 已验证的同步控制点、且版本达到
	// hooks 门槛时执行，其余情况由 ruleexec 记录 would_block。
	sessionID, _ := sessionIdentity(event)
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:          dlp.Matches,
		SessionID:        sessionID,
		StateDir:         stateDir,
		BlockUnsupported: !decisionSupported(event),
		RulesUnverified:  true,
		Now:              time.Now(),
	})
	decision := rules.Decision
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && event.HookEventName == eventPreToolUse {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		fresh, claimErr := claimEvent(spoolPath, dedupeKey(event))
		// 去重是抑制重复记录的最佳努力手段：锁或写入失败时宁可重复记录，也不
		// 让一条真实事件静默消失。
		if claimErr != nil || fresh {
			recordHookEvents(spoolPath, event, data, policy, dlp, decision, redacted, rules.Findings, rules.Coverage, agentInstanceID, opts)
		}
	}
	// 事件已被成功解析并处理：记录运行证据，供 hook:runtime 从 pending_review
	// 转为 supported。证据写失败只影响能力状态，不影响本次决策或 Hook 退出码，
	// 但必须留下诊断而不是静默。
	recordHookEventEvidence(spoolPath, opts, agentInstanceID)
	return writeDecisionWithOptions(stdout, event, decision, redacted, opts.RedactAllowUpdatedInput)
}

// decisionSupported 报告本次 payload 是否具备输出阻断决策的能力：事件必须是
// Cursor 已验证的同步控制点，且 cursor_version 达到 Axivow 的 hooks 门槛。
// 版本缺失或低于门槛时按未验证处理，只记录 would_block。
func decisionSupported(e HookEvent) bool {
	if !emitsDecision(e.HookEventName) {
		return false
	}
	version := strings.TrimSpace(e.CursorVersion)
	return version != "" && VersionAtLeast(version, MinHooksVersion)
}

// recordHookEventEvidence 把“已成功处理事件”的证据写入安装状态文件（若可写）与
// spool 同目录的证据文件。状态写入失败只打印诊断，由证据文件兜底；两条通道都
// 失败时记录覆盖缺口，避免 hook:runtime 永久停在 pending_review 且无迹可查。
func recordHookEventEvidence(spoolPath string, opts RuntimeOptions, agentInstanceID string) {
	now := time.Now().UTC()
	stateOK := false
	if opts.StatePath != "" {
		err := UpdateIntegrationState(opts.StatePath, func(state *IntegrationState) bool {
			if state.LastHookEventAt != nil && now.Sub(*state.LastHookEventAt) < hookEventEvidenceInterval {
				return false
			}
			state.LastHookEventAt = &now
			return true
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Axivow Cursor：写入 last_hook_event_at 失败：%v\n", err)
		} else {
			stateOK = true
		}
	}
	evidenceOK := false
	if opts.EvidencePath != "" {
		if err := RecordHookEvidence(opts.EvidencePath, now); err != nil {
			fmt.Fprintf(os.Stderr, "Axivow Cursor：写入 hook 运行证据失败：%v\n", err)
		} else {
			evidenceOK = true
		}
	}
	if (opts.StatePath != "" || opts.EvidencePath != "") && !stateOK && !evidenceOK {
		recordCoverageGap(spoolPath, "hook 运行证据写入失败", errors.New("状态文件与证据文件均不可写"), agentInstanceID)
	}
}

// stripUserEmail 从原始载荷中移除 user_email。契约要求不采集、不记录该字段；
// 解析失败时原样返回，调用方的 DLP 解析会自行处理。已知字段之外的内容（包括
// 未知顶层字段）保持不变。
func stripUserEmail(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return raw
	}
	if _, ok := fields["user_email"]; !ok {
		return raw
	}
	delete(fields, "user_email")
	stripped, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return stripped
}

// recordHookEvents 把一个观测事件和（命中规则时的）策略决定写入 spool。
// 传入字段必须是 DLP 脱敏后的结果；原始载荷只以脱敏形式记录。findings 是
// 内置规则的命中（已按同步点重算），ruleCoverage 是规则评估阶段新增的覆盖缺口。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, d runtime.Decision, redacted json.RawMessage, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, agentInstanceID string, opts RuntimeOptions) {
	if agentInstanceID == "" {
		agentInstanceID = CursorInstanceID("")
	}
	emitted := emittedDecisionWithOptions(e, d, redacted, opts.RedactAllowUpdatedInput)
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	coverage = ruleexec.AppendCoverage(coverage, ruleCoverage)

	// Raw 必须来自原始 stdin 字节：重新 marshal HookEvent 会丢失 Extra 等未声明
	// 字段。ScrubJSONWith 与 claudecode/codex 使用同一 DLP 入口；BOM 在解析前
	// 已剥离，这里同样剥离后再脱敏。契约明确不采集 user_email，因此在进入 DLP
	// 之前先从 Raw 中显式剔除该字段。
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), stripUserEmail(bytes.TrimPrefix(raw, utf8BOM)))
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// 记录产生事件的进程，供按会话的 Kill Switch 沿 PPID 解析真正的 Cursor 客户端。
	_ = runtime.RecordSessionPID(spoolPath, sessionID, productID, os.Getpid(), runtime.PIDKindHook)

	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.ToolCallID
	}
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		NativeAgentID:   e.SubagentID,
		NativeToolID:    toolID,
		AgentProduct:    productID,
		ProductVersion:  e.CursorVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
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
	if emitted.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, emitted)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          emitted.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.HookEventName,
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
		ProductVersion:  e.CursorVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写错误概述，不写原始
// 载荷；spoolPath 为空时不记录。
func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string) {
	recordCoverageGapFor(spoolPath, coverageGapEventName, reason, errSummary(cause), agentInstanceID)
}

// RecordGateCoverageGap 记录同步门禁在读取载荷前拒绝执行的原因。native_event_name
// 来自 CLI 的 --event 参数，事件本身没有被解析或检查，因此只写覆盖缺口。
func RecordGateCoverageGap(spoolPath, eventName, reason, agentInstanceID string) {
	if strings.TrimSpace(eventName) == "" {
		eventName = coverageGapEventName
	}
	recordCoverageGapFor(spoolPath, eventName, reason, reason, agentInstanceID)
}

func recordCoverageGapFor(spoolPath, eventName, reason, detail, agentInstanceID string) {
	if spoolPath == "" {
		return
	}
	if agentInstanceID == "" {
		agentInstanceID = CursorInstanceID("")
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: eventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": detail,
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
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
	const maxRunes = 200
	if runes := []rune(msg); len(runes) > maxRunes {
		msg = string(runes[:maxRunes])
	}
	return msg
}

func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, detection := range dlp.Detections {
		out = append(out, detection.Category)
	}
	return out
}

func newEventID() string {
	return randomHex() + randomHex()
}
