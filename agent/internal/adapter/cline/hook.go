// Cline 文件式 Hook 的事件解析、normalize、HandleHook 与 stdout 决策输出。
// 契约见 docs/architecture/cline-adapter-hooks.md。
//
// 本文件只处理“收到一个 stdin JSON 事件之后”的纯逻辑：解析、标准化、决策与
// 写出；spool 记录与 session 边界见 event.go。

package cline

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	productID      = "cline"
	adapterVersion = "0.1.0"
	// maxHookInput 限制 Hook 输入大小（契约 §6）；HandleHook 读取时多读 1 字节
	// 以识别超限。
	maxHookInput = 1 << 20
)

// 4.1.26 实际接线的扩展事件名（PascalCase），契约 §3.1。
const (
	eventTaskStart        = "TaskStart"
	eventUserPromptSubmit = "UserPromptSubmit"
	eventPreToolUse       = "PreToolUse"
	eventPostToolUse      = "PostToolUse"
	eventTaskComplete     = "TaskComplete"
	eventTaskCancel       = "TaskCancel"
	// eventToolCall 是 CLI/SDK 契约的工具事件名；真实 Cline CLI 3.0.76 的
	// tool_call hook 输出 cancel:true 会阻止工具执行（2026-12-11 VM 实测）。
	eventToolCall = "tool_call"
)

// sdkEventMapping 把 SDK/CLI 契约事件名映射到扩展契约事件名（契约 §2）。
// 映射只影响展示与策略匹配，不改变 payload，也不赋予该事件同步阻断能力：
// writeDecision 以原始 hookName 判定控制点，SDK 事件一律输出空。
var sdkEventMapping = map[string]string{
	"tool_call":     eventPreToolUse,
	"agent_start":   eventTaskStart,
	"tool_result":   eventPostToolUse,
	"prompt_submit": eventUserPromptSubmit,
	"agent_end":     eventTaskComplete,
	"agent_abort":   eventTaskCancel,
}

// extensionEvents 是扩展契约的 6 个已接线事件，payload 表面为 VS Code 系扩展。
var extensionEvents = map[string]bool{
	eventTaskStart: true, eventUserPromptSubmit: true, eventPreToolUse: true,
	eventPostToolUse: true, eventTaskComplete: true, eventTaskCancel: true,
}

// sdkEvents 是 SDK/CLI 契约的 snake_case 事件名，payload 表面为 CLI。
// 契约 §4.4 的 PreCompact 是 PascalCase 且扩展侧未接线，按 §8.1“其他/无法识别”
// 归入 unknown，不借 CLI 表面冒充扩展。
var sdkEvents = map[string]bool{
	"agent_start": true, "agent_resume": true, "agent_abort": true,
	"agent_end": true, "agent_error": true, "tool_call": true,
	"tool_result": true, "prompt_submit": true, "session_shutdown": true,
}

// 策略没有附加原因时的兜底文案：golden 要求 cancel 输出必须带非空 errorMessage。
const reasonDenyFallback = "策略拒绝，无附加原因"

// HookEvent 是 Cline 文件式 hook 的 stdin 信封，字段按契约 §4 声明。
// 未知顶层字段保留在 Extra，不静默丢弃；normalize 不使用 Extra，原始 JSON
// 仍由调用方脱敏后写入 RuntimeEvent.Raw。
type HookEvent struct {
	// 公共字段
	ClineVersion   string   `json:"clineVersion"`
	HookName       string   `json:"hookName"`
	Timestamp      string   `json:"timestamp"`
	TaskID         string   `json:"taskId"`
	WorkspaceRoots []string `json:"workspaceRoots"`
	UserID         string   `json:"userId"`
	Model          *struct {
		Provider string `json:"provider"`
		Slug     string `json:"slug"`
	} `json:"model"`
	// 事件附加字段
	PreToolUse *struct {
		ToolName   string     `json:"toolName"`
		Parameters parameters `json:"parameters"`
	} `json:"preToolUse"`
	PostToolUse *struct {
		ToolName        string     `json:"toolName"`
		Parameters      parameters `json:"parameters"`
		Result          string     `json:"result"`
		Success         bool       `json:"success"`
		ExecutionTimeMS int64      `json:"executionTimeMs"`
	} `json:"postToolUse"`
	UserPromptSubmit *struct {
		Prompt      string   `json:"prompt"`
		Attachments []string `json:"attachments"`
	} `json:"userPromptSubmit"`
	TaskStart    *taskMetadataEnvelope `json:"taskStart"`
	TaskComplete *taskMetadataEnvelope `json:"taskComplete"`
	TaskCancel   *taskMetadataEnvelope `json:"taskCancel"`
	// Extra 保留未声明的顶层字段原值。
	Extra map[string]json.RawMessage `json:"-"`
}

// taskMetadataEnvelope 是 taskStart/taskComplete/taskCancel 的公共外壳。
// 键为 taskId（与顶层冗余）、ulid、initialTask/result/completionStatus。
type taskMetadataEnvelope struct {
	TaskMetadata map[string]string `json:"taskMetadata"`
}

// parameters 是 Cline 的 map<string,string> 工具入参。Cline 会把非字符串值
// JSON.stringify 后写入；解析端仍防御性处理原始非字符串值，避免单个异常值让
// 整个事件解析失败：字符串原样保留，其他 JSON 值按其 JSON 文本保留。
type parameters map[string]string

func (p *parameters) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		*p = nil
		return nil
	}
	out := make(parameters, len(raw))
	for key, value := range raw {
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			out[key] = text
			continue
		}
		trimmed := strings.TrimSpace(string(value))
		if trimmed == "null" {
			out[key] = ""
			continue
		}
		out[key] = trimmed
	}
	*p = out
	return nil
}

// hookOutput 是 Cline 文件式 hook 的 stdout 结构（契约 §5.1）。Axivow 只输出
// cancel 与 errorMessage；绝不输出 contextModification、shouldContinue、
// overrideInput 或 SDK 订阅层的 review/context。
type hookOutput struct {
	Cancel       *bool  `json:"cancel,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// hookEventFieldNames 是 HookEvent 已声明的顶层 JSON 字段名集合，从 struct tag
// 派生，避免字段表与 UnmarshalJSON 两处手工维护导致漂移。
var hookEventFieldNames = func() map[string]bool {
	t := reflect.TypeOf(HookEvent{})
	names := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names[name] = true
		}
	}
	return names
}()

// UnmarshalJSON 把未声明的顶层字段原样保留到 Extra。已知字段仍按 struct 声明
// 解析，未知字段既不报错也不丢弃。
func (e *HookEvent) UnmarshalJSON(data []byte) error {
	type hookEventAlias HookEvent
	var alias hookEventAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for name := range hookEventFieldNames {
		delete(all, name)
	}
	if len(all) > 0 {
		alias.Extra = all
	}
	*e = HookEvent(alias)
	return nil
}

// parseHookEvent 解析 Cline 写给文件式 hook 的 stdin JSON。hookName 缺失时返回
// 明确错误，不猜测事件类型；调用方必须保持 stdout 为空并记录覆盖缺口（契约 §4.1）。
func parseHookEvent(data []byte) (HookEvent, error) {
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return HookEvent{}, fmt.Errorf("Cline Hook 输入不是有效 JSON: %w", err)
	}
	if e.HookName == "" {
		return HookEvent{}, errors.New("Cline Hook 输入缺少 hookName")
	}
	return e, nil
}

// nativeEventName 把 SDK/CLI 事件名映射为扩展事件名，仅用于展示与策略匹配；
// 未映射的事件名保持原样。
func nativeEventName(hookName string) string {
	if mapped, ok := sdkEventMapping[hookName]; ok {
		return mapped
	}
	return hookName
}

// surfaceFor 按 payload 契约推断运行表面（契约 §8.1）：扩展 PascalCase 事件为
// vs-code，SDK/CLI snake_case 事件为 cli，其余无法识别时为 unknown。
func surfaceFor(hookName string) adapter.Surface {
	switch {
	case extensionEvents[hookName]:
		return adapter.Surface("vs-code")
	case sdkEvents[hookName]:
		return adapter.Surface("cli")
	default:
		return adapter.Surface("unknown")
	}
}

// normalize 把 Cline Hook 事件映射为共享 RuntimeEvent。字段集与契约 §4.3 的
// KnownFieldNamesFor("cline") 逐项一致；hookName/taskId 映射为原生事件名/会话 ID，
// userId 不作为身份，attachments 当前恒空，都不进入 Fields。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "cline_version", e.ClineVersion)
	addStringField(fields, "event_timestamp", e.Timestamp)
	// workspaceRoots 是必填字段，可能为空数组；缺失时按空处理（契约 §4.1）。
	roots := make([]any, len(e.WorkspaceRoots))
	for i, root := range e.WorkspaceRoots {
		roots[i] = root
	}
	fields["workspace_roots"] = roots
	if e.Model != nil {
		fields["model_provider"] = orUnknown(e.Model.Provider)
		fields["model_slug"] = orUnknown(e.Model.Slug)
	}
	switch nativeEventName(e.HookName) {
	case eventPreToolUse:
		if e.PreToolUse != nil {
			addStringField(fields, "tool_name", e.PreToolUse.ToolName)
			addParametersField(fields, "tool_input", e.PreToolUse.Parameters)
		}
	case eventPostToolUse:
		if e.PostToolUse != nil {
			addStringField(fields, "tool_name", e.PostToolUse.ToolName)
			addParametersField(fields, "tool_input", e.PostToolUse.Parameters)
			addStringField(fields, "tool_response", e.PostToolUse.Result)
			fields["success"] = e.PostToolUse.Success
			fields["execution_time_ms"] = e.PostToolUse.ExecutionTimeMS
		}
	case eventUserPromptSubmit:
		if e.UserPromptSubmit != nil {
			addStringField(fields, "prompt", e.UserPromptSubmit.Prompt)
		}
	case eventTaskStart:
		addMetadataField(fields, e.TaskStart, "ulid", "task_ulid")
		addMetadataField(fields, e.TaskStart, "initialTask", "initial_task")
	case eventTaskComplete:
		addMetadataField(fields, e.TaskComplete, "ulid", "task_ulid")
		addMetadataField(fields, e.TaskComplete, "result", "task_result")
	case eventTaskCancel:
		addMetadataField(fields, e.TaskCancel, "ulid", "task_ulid")
		addMetadataField(fields, e.TaskCancel, "completionStatus", "completion_status")
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         surfaceFor(e.HookName),
		NativeEventName: nativeEventName(e.HookName),
		NativeSessionID: e.TaskID,
		NativeAgentID:   "",
		NativeToolID:    "",
		Fields:          fields,
	}
}

// addStringField 记录存在的非空标量字段；缺失与空串都不产生字段，
// 避免在覆盖声明里留下永远 not_observed 的伪字段。
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addParametersField 把 map<string,string> 入参转成通用 map 以便 DLP 递归检查
// 其中的字符串值；nil 表示客户端没有发送 parameters。
func addParametersField(fields map[string]any, key string, params parameters) {
	if params == nil {
		return
	}
	out := make(map[string]any, len(params))
	for name, value := range params {
		out[name] = value
	}
	fields[key] = out
}

// addMetadataField 从 taskMetadata 取出一个可缺失的字符串；缺失或空串都不产生
// 字段（SDK 桥接后 ulid/initialTask 可能为空，不能当作稳定证据）。
func addMetadataField(fields map[string]any, envelope *taskMetadataEnvelope, metadataKey, fieldKey string) {
	if envelope == nil {
		return
	}
	addStringField(fields, fieldKey, envelope.TaskMetadata[metadataKey])
}

// orUnknown 把 Cline 的空模型字段填为 "unknown"，与上游行为一致（契约 §4.1）。
func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

// writeDecision 把本地策略决定写回 stdout。扩展的 PreToolUse / UserPromptSubmit
// / TaskStart 与 CLI 的 tool_call 在 deny 时输出 cancel:true；redact、allow 与
// 所有观察事件输出为空（契约 §5.2）。
//
// 判定使用原始 hookName 而不是映射后的名字：CLI 的 tool_call 虽然展示为
// PreToolUse，能力与版本门槛按 CLI 表面单独判定；CLI 的 prompt_submit/
// agent_start 输出被忽略，不获得阻断能力。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	if !decisionSupported(e) {
		// PostToolUse 的 cancel 只能事后终止整轮；TaskComplete/TaskCancel 输出被
		// 忽略；未知事件与 SDK 事件一律不输出。版本未达核对基线时也不输出。
		return nil
	}
	cancel := true
	return json.NewEncoder(w).Encode(hookOutput{
		Cancel:       &cancel,
		ErrorMessage: runtime.BrandReason(orFallback(d.Reason, reasonDenyFallback)),
	})
}

// HandleHook 从 stdin 读取一个 Cline 文件式 hook 事件、本地评估策略、向 stdout
// 写决策，并把脱敏事件与策略决定追加到 spoolPath（为空时不写）。输入超过 1 MiB
// 或不是合法 JSON 时只记录覆盖缺口并返回 error，stdout 必须保持为空（契约 §6）。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Cline Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	e, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口。
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}
	// 只有扩展契约事件才构成 vs-code 表面已运行的证据；SDK/CLI 事件不能冒充。
	// 证据写失败只让 hook:runtime 保持 unknown，不影响本次 Hook 的 fail-open 语义。
	if surfaceFor(e.HookName) == adapter.Surface(surfaceVSCode) {
		recordHookRuntimeEvidence(spoolPath)
	}
	normalized := normalize(e)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	// Always-on self-protection runs on every sync hook; the AI judgment path
	// is applied by the per-user helper after this deterministic output.
	decision, _ := runtime.SynchronousDecision(normalized, !decisionSupported(e))
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, decision, agentInstanceID)
	}
	return writeDecision(stdout, e, decision)
}

// decisionSupported 报告本次事件是否具备输出阻断的能力。扩展事件的原始
// hookName 必须是已验证的同步控制点，且扩展版本不低于逐事件源码核对基线
// 4.1.26；版本缺失或更旧时按未验证处理，只记录 would_block。
//
// CLI 的文件式 hook 不携带 clineVersion（真实 3.0.76 载荷为空），但 tool_call
// 的 cancel:true 已在真实 CLI 3.0.76 实测阻止工具执行；版本由安装器按
// CliMinHooksVersion 把关，这里不再依赖 payload 版本。CLI 的
// prompt_submit/agent_start 输出被同版本实测忽略，因此仍只观察。
func decisionSupported(e HookEvent) bool {
	if e.HookName == eventToolCall {
		return true
	}
	if !emitsCancel(e.HookName) {
		return false
	}
	return versionAtLeast(strings.TrimSpace(e.ClineVersion), auditedHooksVersion)
}

// emitsCancel 报告原始 hookName 是否为 Cline 扩展已验证的同步控制点。
// writeDecision 与事件记录共用该判定，避免“决策被判 deny 但实际未输出”被
// 记录成已阻断。CLI 的同步控制点单独由 decisionSupported 判定。
func emitsCancel(hookName string) bool {
	switch hookName {
	case eventPreToolUse, eventUserPromptSubmit, eventTaskStart:
		return true
	default:
		return false
	}
}

// orFallback 在策略没有给出原因时返回兜底文案，避免 omitempty 丢掉 golden
// 要求存在的 errorMessage 字段。
func orFallback(reason, fallback string) string {
	if reason != "" {
		return reason
	}
	return fallback
}

// JudgeDeny encodes a contextual-judgment deny for Cline.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookName: eventName, ClineVersion: "4.1.26"}, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
