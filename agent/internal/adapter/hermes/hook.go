// Hermes shell hook 的同步处理入口：从 stdin 读一个 hook 信封，本地评估策略，
// 把决策写回 stdout，并把已脱敏的观测事件与策略决定追加到本地 spool。
//
// 处理顺序固定为：限读 1 MiB → 解析 → 校验 hook_event_name 在受管目录内 →
// normalize → DLP 脱敏 → 原始载荷脱敏 → 策略评估 → 生成脱敏后的 modify 参数 →
// 写 spool → 写 stdout。任何失败都只返回 FailClosedError（由 main 决定 exit 1
// 还是 exit 2），绝不把未检查内容当作已检查上报，也不在 stdout 输出猜测性决策。
// 不受管的事件名只记录覆盖缺口，不映射成正常事件。
//
// 契约见 docs/architecture/hermes-adapter-hooks.md §4–§6。

package hermes

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

const (
	// maxHookInput 限制整个 stdin 的读取上限（契约 §4.5）。
	maxHookInput = 1 << 20

	// 覆盖缺口原因。detail 只记录固定文案，绝不携带原始载荷。
	gapReasonReadFailed    = "read_hook_input_failed"
	gapReasonOversize      = "oversize_hook_input"
	gapReasonUnparseable   = "unparseable_hook_input"
	gapReasonUnmanaged     = "事件不在 Hermes 受管目录"
	nativePayloadField     = "native_payload"
	toolInputField         = "tool_input"
	toolInputUnknownReason = "tool_input 非对象，无法生成字段级覆盖"

	// coverageTruncated 标记受 1 MiB 输入上限约束、可能不完整的字段。
	// runtime 没有独立的状态常量；取值与 Codex adapter 的截断标记一致。
	coverageTruncated = runtime.CoverageState("truncated")
)

// FailClosedError 标记 Hook 内部错误。它本身不决定是否可以阻断：main 只有在
// integrations.hermes.fail_closed 为 true 且产品为 hermes 时才把它映射为退出码
// 2（Hermes 对 pre_tool_call 的阻断语义）；其他情况仍返回退出码 1。
//
// HandleHook 不接收 fail_closed 参数：业务配置只能从 --config 读取，adapter
// 只负责如实报告失败类型。
type FailClosedError struct {
	Reason string
}

func (e *FailClosedError) Error() string { return e.Reason }

// HandleHook 读取一个 Hermes shell hook 事件、评估策略、向 stdout 写决策，并把
// 脱敏后的观测事件与策略决定追加到 spoolPath（为空时不写）。
//
// 返回的错误是 *FailClosedError：parse/oversize 这类无法审查的输入，以及
// stdout 写失败，都由 main 结合 fail_closed 决定退出码。spool 写入失败被忽略
// （不影响决策，也不返回错误），由 daemon 侧上报审计缺口。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		recordCoverageGap(spoolPath, instanceID, gapReasonReadFailed, "读取 Hook 输入失败", []runtime.FieldCoverage{{
			Path: nativePayloadField, State: runtime.CoverageNotCollected, Reason: "读取 Hook 输入失败，未获得任何载荷",
		}})
		return &FailClosedError{Reason: "Hermes Hook 读取输入失败"}
	}
	if len(data) > maxHookInput {
		// 整个 stdin 上限为 1 MiB；超限部分无法审查。标记受限字段为 truncated，
		// 只写覆盖缺口，不解析也不输出决策。main 会在退出前 drain 剩余 stdin。
		recordCoverageGap(spoolPath, instanceID, gapReasonOversize, "Hook 输入超过 1 MiB 上限，已截断，未完整检查", truncationCoverage())
		return &FailClosedError{Reason: "Hermes Hook 输入超过 1 MiB 上限"}
	}
	e, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口，不写 stdout。
		recordCoverageGap(spoolPath, instanceID, gapReasonUnparseable, "Hermes Hook 输入不是有效 JSON", []runtime.FieldCoverage{{
			Path: nativePayloadField, State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		}})
		return &FailClosedError{Reason: "Hermes Hook 输入不是有效 JSON"}
	}
	// 不在受管 11 事件目录内的 hook_event_name（含空名）不映射成任何已知事件：
	// 只写固定原因的覆盖缺口，不写观测事件、不输出决策，按 exit 0 返回。
	// 事件名本身是不可信内容，也不写入记录。
	if !isManagedEventName(e.HookEventName) {
		recordCoverageGap(spoolPath, instanceID, gapReasonUnmanaged, gapReasonUnmanaged, []runtime.FieldCoverage{{
			Path: nativePayloadField, State: runtime.CoverageNotCollected, Reason: gapReasonUnmanaged,
		}})
		return nil
	}

	normalized := normalize(e, instanceID)
	// 脱敏发生在事件离开端点之前；Fields 与 Raw 都只记录脱敏后的内容。
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	// R13：pre_tool_call 的 tool_input 非对象时，无法声明字段级覆盖。
	if e.HookEventName == eventPreToolCall {
		if _, ok := normalized.Fields[toolInputField].(map[string]any); !ok {
			coverage = append(coverage, runtime.FieldCoverage{
				Path: toolInputField, State: runtime.CoverageUnknown, Reason: toolInputUnknownReason,
			})
		}
	}

	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// 内置规则默认 observe；block 只在 Hermes 已验证的同步点 pre_tool_call
	// 执行，其余事件只记录 would_block。会话型规则需要 session 与 spool 目录；
	// 缺失时 ruleexec/rulepack 记录覆盖缺口而不是假装检查完成。
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:         dlp.Matches,
		SessionID:       normalized.NativeSessionID,
		StateDir:        stateDir,
		RulesUnverified: true,
		// pre_tool_call 已完成 Hermes 实机阻断验证；该控制点上所有已实现规则
		// 共用同一决策与输出契约。PreModelSwitch/委派等非同步规则不会列入。
		VerifiedBlockRules: rulepack.RuleIDsAtControlPoints("PreToolUse"),
		Now:                time.Now(),
	})
	decision := rules.Decision
	coverage = ruleexec.AppendCoverage(coverage, rules.Coverage)
	// modify 只能基于脱敏后的完整对象；绝不回退到原始 e.ToolInput。
	scrubbedArgs := scrubbedToolArgs(e, decision, normalized.Fields[toolInputField])
	emitted := emittedDecision(e, decision, scrubbedArgs)

	// 原始载荷另行脱敏后写入 Raw；无法解析时丢弃而不是原样保留。
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), e.payload())
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: nativePayloadField, State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	} else {
		normalized.Raw = scrubbedRaw
	}

	fields := make(map[string]any, len(normalized.Fields)+1)
	for k, v := range normalized.Fields {
		fields[k] = v
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	normalized.Fields = fields

	if spoolPath != "" {
		// spool 写入失败不改变决策，也不把 Hook 升级为阻断：审计缺口由 daemon
		// 的队列/覆盖缺口上报，不能因本地磁盘问题阻断用户操作。
		if err := recordHookEvents(spoolPath, instanceID, e, normalized, emitted, rules.Findings, coverage, policy.Version); err == nil {
			// 成功落盘后才记录“已收到首个事件”：安装成功不等于已生效，
			// pending_restart → supported 依赖这个事实。R19：集成状态是每用户
			// 文件，与安装、helper 和能力探测共用同一路径；hook 进程按当前用户
			// home 解析。状态刷新失败同样不得影响 Hook 决策。
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				_ = RefreshLastHookEvent(DefaultStatePath(home), time.Now().UTC())
			}
		}
	}
	if err := writeDecision(stdout, e, emitted, scrubbedArgs); err != nil {
		// 写不出决策时 Hermes 会把退出码 1 当作告警并继续；fail_closed 开启时
		// 必须让 main 有机会用退出码 2 阻断，因此包装为 FailClosedError。
		return &FailClosedError{Reason: "Hermes Hook 写入决策失败"}
	}
	return nil
}

// truncationCoverage 声明受 stdin 1 MiB 上限约束的字段。conversation_history、
// tool_result、final_response 是契约中的受控大字段；超限时只能声明“可能不完整”，
// 不能当作已完整检查。native_payload 同样被截断。
func truncationCoverage() []runtime.FieldCoverage {
	const reason = "输入超过 1 MiB 上限，内容可能被截断，未完整检查"
	return []runtime.FieldCoverage{
		{Path: nativePayloadField, State: coverageTruncated, Reason: reason},
		{Path: "conversation_history", State: coverageTruncated, Reason: reason},
		{Path: "tool_result", State: coverageTruncated, Reason: reason},
		{Path: "final_response", State: coverageTruncated, Reason: reason},
	}
}

// scrubbedToolArgs 从脱敏后的 Fields["tool_input"] 生成 modify 的完整参数对象。
// 只处理 pre_tool_call 的 redact；值不是对象时返回 nil，由 writeDecision 显式
// 降级为 block。绝不读取原始 e.ToolInput。
func scrubbedToolArgs(e HookEvent, d runtime.Decision, toolInput any) map[string]any {
	if e.HookEventName != eventPreToolCall || d.Action != runtime.ActionRedact {
		return nil
	}
	args, ok := toolInput.(map[string]any)
	if !ok {
		return nil
	}
	if d.Replacement != "" {
		if replaced, ok := runtime.ReplaceRedactionPlaceholders(args, d.Replacement).(map[string]any); ok {
			args = replaced
		}
	}
	return args
}

// emittedDecision 返回 writeDecision 实际会输出的决策。pre_tool_call 的 redact
// 在无法生成完整合法 args 时会降级为 block；事件记录必须与真实输出一致，不能
// 声称已脱敏。
func emittedDecision(e HookEvent, d runtime.Decision, scrubbedArgs map[string]any) runtime.Decision {
	if d.Action != runtime.ActionRedact || e.HookEventName != eventPreToolCall {
		return d
	}
	args, ok := safeModifyArgs(e, scrubbedArgs)
	if !ok {
		return runtime.Decision{Action: runtime.ActionDeny, RuleID: d.RuleID, Reason: unsafeModifyMessage}
	}
	if _, err := json.Marshal(modifyOutput{Action: actionModify, Args: args}); err != nil {
		return runtime.Decision{Action: runtime.ActionDeny, RuleID: d.RuleID, Reason: unsafeModifyMessage}
	}
	return d
}
