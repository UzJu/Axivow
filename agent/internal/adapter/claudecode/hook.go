// Package claudecode 的 Hook 处理器：作为 Settings Hook 子命令运行，从 stdin 读单个
// Claude Code Hook 事件 JSON，本地评估策略后向 stdout 写决策（block/deny）或空输出（放行）。
package claudecode

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxHookInput 限制 Hook 输入大小（计划约定 1 MiB）。
const maxHookInput = 1 << 20

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
)

// HookEvent 是 Claude Code Settings Hook 的输入信封。官方文档中的公共字段与
// 常用事件字段显式声明以进入 normalize；结构不确定的字段使用 json.RawMessage
// 保留原始值。未声明的字段不会丢弃，原始 JSON 仍由 recordHookEvents 保留。
type HookEvent struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	PromptID       string `json:"prompt_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	ScratchpadDir  string `json:"scratchpad_dir"`
	PermissionMode string `json:"permission_mode"`
	// Source is the SessionStart origin (startup|resume|clear|compact); empty
	// for events that do not carry it.
	Source    string          `json:"source"`
	Effort    json.RawMessage `json:"effort"`
	AgentID   string          `json:"agent_id"`
	AgentType string          `json:"agent_type"`
	// TeammateIdle 的 teammate/team 名称；teammate_name 是即将 idle 的
	// teammate 名，team_name 在 2.1.178 起为会话派生值（已弃用但仍派发）。
	TeammateName string          `json:"teammate_name"`
	TeamName     string          `json:"team_name"`
	Prompt       string          `json:"prompt"`
	ToolName     string          `json:"tool_name"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
	// ToolCalls is PostToolBatch's required batch array: one element per call
	// with tool_name, tool_input, tool_use_id and optional tool_response.
	ToolCalls  json.RawMessage `json:"tool_calls"`
	DurationMS json.RawMessage `json:"duration_ms"`
	// MCPServer 在 Claude Code 2.1.274+ 是 { name, source } 对象（McpServerProvenance），
	// 早期或第三方形状也可能是字符串。用 RawMessage 保留原始形状，避免对象形状
	// 使整条 Hook 输入解析失败而丢失 MCP 工具事件。
	MCPServer json.RawMessage `json:"mcp_server"`
	// Elicitation/ElicitationResult 使用 mcp_server_name 字符串；Notification
	// 使用 notification_type 与 message 描述 elicitation 应答结果。
	MCPServerName    string          `json:"mcp_server_name"`
	NotificationType string          `json:"notification_type"`
	Message          string          `json:"message"`
	Mode             string          `json:"mode"`
	RequestedSchema  json.RawMessage `json:"requested_schema"`
	Error            json.RawMessage `json:"error"`
	IsInterrupt      *bool           `json:"is_interrupt"`
	// LastAssistantMessage is the Stop/SubagentStop final assistant text; the
	// transcript file may lag behind it.
	LastAssistantMessage  string          `json:"last_assistant_message"`
	Reason                string          `json:"reason"`
	FromModel             string          `json:"from_model"`
	ToModel               string          `json:"to_model"`
	TaskID                string          `json:"task_id"`
	TaskSubject           string          `json:"task_subject"`
	TaskDescription       string          `json:"task_description"`
	PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
	Action                json.RawMessage `json:"action"`
	Content               json.RawMessage `json:"content"`
	// InstructionsLoaded / FileChanged / ConfigChange 标准化字段。Claude Code
	// 在这些事件里通过 file_path 指向被加载/变更/改写的文件；其余字段描述
	// 加载原因与触发来源。未知字段仍保留在原始 JSON 中。
	FilePath        string          `json:"file_path"`
	MemoryType      string          `json:"memory_type"`
	LoadReason      string          `json:"load_reason"`
	Globs           json.RawMessage `json:"globs"`
	TriggerFilePath string          `json:"trigger_file_path"`
	ParentFilePath  string          `json:"parent_file_path"`
	// Event 是 FileChanged 的变更类型（change/add/remove 等）；与
	// HookEventName（hook_event_name）不同。
	Event     string `json:"event"`
	Directory string `json:"directory"`
	// MessageDisplay 的流式正文：delta 是助手正文增量，message_id 标识所属
	// 消息，index 是消息序号，final 标记该消息结束。字段缺失时保持零值，
	// normalize 只在客户端实际提供时写入规范化字段。
	Delta        string `json:"delta"`
	MessageID    string `json:"message_id"`
	MessageIndex *int   `json:"index"`
	Final        *bool  `json:"final"`
}

// isCursorPayload 识别 Cursor 形状的 stdin：存在 Cursor 独有的 cursor_version，
// 或存在 conversation_id 且不存在 session_id。Cursor 的 sessionStart/sessionEnd
// 会同时带 session_id 与 cursor_version，因此 session_id 不能单独否定前一个条件。
// 无法解析的输入不在这里吞掉，交由正常解析路径返回诊断错误。
func isCursorPayload(raw []byte) bool {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	if _, ok := probe["cursor_version"]; ok {
		return true
	}
	if _, ok := probe["session_id"]; ok {
		return false
	}
	_, hasConversation := probe["conversation_id"]
	return hasConversation
}

// hookErrorWriter 接收 Hook 自身的诊断信息（测试可替换）。只允许写错误
// 摘要，不得写入 Hook 载荷或未脱敏字段。
var hookErrorWriter io.Writer = os.Stderr

// lastSpoolErrorLog 是 spool 写入错误日志的节流时间戳（纳秒）。Hook 进程
// 生命周期很短，节流主要用于同一进程内的多次追加。
var lastSpoolErrorLog atomic.Int64

const spoolErrorLogInterval = 30 * time.Second

// reportSpoolError 把事件缓冲写入失败写到 stderr，不改变本次决策。只输出
// 错误文本（路径与系统错误），不包含事件载荷。
func reportSpoolError(operation string, err error) {
	now := time.Now().UnixNano()
	last := lastSpoolErrorLog.Load()
	if last != 0 && time.Duration(now-last) < spoolErrorLogInterval {
		return
	}
	if !lastSpoolErrorLog.CompareAndSwap(last, now) {
		return
	}
	fmt.Fprintf(hookErrorWriter, "Axivow Hook: %s写入失败: %v\n", operation, err)
}

// HandleHook 从 stdin 读取事件、评估策略、向 stdout 写决策，并把脱敏事件与策略决定追加到
// 本地事件缓冲文件（spoolPath 为空时不写）。诊断错误返回 error（由调用方写 stderr）。
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	return handleHook(stdin, stdout, source, spoolPath, agentInstanceID, nil, true)
}

// ObserveLaunchImage runs in the live Hook process, before helper IPC, and is
// used by the local fallback path when no helper is available.
func ObserveLaunchImage(data []byte) *runtime.LaunchImage {
	pid, started := hookProcessIdentity()
	return ObserveLaunchImageForProcess(data, pid, started, nil)
}

// LaunchImageResolveTimeout bounds one launch image capture, including the
// complete-file hash when the helper cache misses.
const LaunchImageResolveTimeout = 8 * time.Second

// LaunchImageHelperReserve keeps the helper's capture deadline below the
// client's timeout so adapter processing and the response still fit. The
// client adds LaunchImageClientMargin on top of observeTimeout+8s.
const (
	LaunchImageHelperReserve = 1 * time.Second
	LaunchImageClientMargin  = 1 * time.Second
)

// HookProcessIdentity returns the short-lived Hook process identity forwarded
// to the per-user helper. The helper re-verifies it through the OS; the values
// are never treated as executable evidence on their own.
func HookProcessIdentity() (pid int, startedNS int64) {
	return hookProcessIdentity()
}

// ObserveLaunchImageForProcess resolves the launch image for the given live
// Hook process. The helper uses it with its persistent cache so identical
// executable digests are computed once and shared across short-lived Hooks.
func ObserveLaunchImageForProcess(data []byte, hookPID int, hookStartedNS int64, cache *LaunchImageCache) *runtime.LaunchImage {
	return ObserveLaunchImageForProcessContext(context.Background(), data, hookPID, hookStartedNS, cache)
}

// ObserveLaunchImageForProcessContext is ObserveLaunchImageForProcess bounded
// by ctx. Cancellation or deadline expiry fails closed with nil; partial or
// unverified evidence is never returned or cached.
func ObserveLaunchImageForProcessContext(ctx context.Context, data []byte, hookPID int, hookStartedNS int64, cache *LaunchImageCache) *runtime.LaunchImage {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil
	}
	var e HookEvent
	if isCursorPayload(data) || json.Unmarshal(data, &e) != nil || e.SessionID == "" {
		return nil
	}
	version := toolTranscriptVersion(e, time.Now().UTC())
	if e.HookEventName == "SessionStart" || version != "" {
		return captureLaunchImageForProcess(ctx, hookPID, hookStartedNS, version, cache)
	}
	return nil
}

// HandleHookWithImage consumes the separately collected local observation.
func HandleHookWithImage(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, launch *runtime.LaunchImage) error {
	return handleHook(stdin, stdout, source, spoolPath, agentInstanceID, launch, false)
}

func handleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string, launch *runtime.LaunchImage, collect bool) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		return errors.New("Hook 输入超过 1 MiB 上限")
	}
	// 第三方导入保护：Cursor 可能把同一份 command hook 配置带到 Claude Code，
	// 或环境里存在共享注册。Cursor 载荷没有 session_id、带 cursor_version 或
	// conversation_id；在解析和策略评估前直接忽略，不输出决策，但记录一条
	// 覆盖缺口，避免第三方载荷被静默丢弃。
	if isCursorPayload(data) {
		fmt.Fprintln(hookErrorWriter, "Axivow Hook：忽略 Cursor 形状的输入（第三方导入保护）")
		if err := runtime.RecordCoverageGap(spoolPath, productID, adapterVersion, agentInstanceID,
			"third_party_payload_ignored", "Cursor 形状的第三方 Hook 载荷未解析"); err != nil {
			reportSpoolError("覆盖缺口事件", err)
		}
		return nil
	}
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return errors.New("Hook 输入不是有效 JSON")
	}
	normalized := normalize(e)
	// 记忆事件补充文件内容哈希，用于 file_path + hash + session 关联；
	// 只记录哈希与大小，不读取/上报正文。
	attachFileEvidence(normalized.Fields, e)
	// Self-protection is always on, independent of the downloaded policy mode.
	// An AI asking to remove hooks/services must not be able to disable
	// protection by first switching the policy to observe.
	//
	// The decision runs on the unscrubbed normalized fields so it still sees a
	// command that DLP would truncate at 64 KiB; unscrubbed fields are never
	// written to the spool, logs or stderr.
	decision, _ := runtime.SynchronousDecision(normalized, false)
	// 只检查 Hook 实际暴露的字段；识别规则以平台策略下发为准，脱敏发生在
	// 事件离开端点之前。fields 与 raw 共享一个请求级 ScanMemo：相同字符串
	// 叶子只全量扫描一次，且二者合计受同一扫描预算约束。
	set := policy.Sensitive.DetectorSet()
	memo := runtime.NewScanMemo()
	dlp := runtime.ScrubFieldsWithMemo(set, memo, normalized.Fields)
	normalized.Fields = dlp.Fields
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, set, memo, decision, agentInstanceID, launch, collect)
	}
	// 模型地址命中拦截策略时，提问本身仍放行，但用 systemMessage 按实际执行层
	// 如实告知用户，避免把仅配置 DNS 层的策略描述成已拦截。
	if decision.Action == runtime.ActionAllow {
		if notice := egressBlockNotice(policy, e); notice != "" {
			return json.NewEncoder(stdout).Encode(hookOutput{SystemMessage: notice})
		}
	}
	return writeDecision(stdout, e, decision)
}

// recordHookEvents appends the scrubbed event and, when a self-protection
// deny applied, the policy decision to the local spool file for the daemon to
// upload. Raw payloads are scrubbed too; unparseable payloads are dropped
// rather than leaking secrets. set/memo 来自 HandleHook 的同一次请求，
// raw 与规范化字段共享扫描结果与预算。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, set runtime.DetectorSet, memo *runtime.ScanMemo, d runtime.Decision, agentInstanceID string, launch *runtime.LaunchImage, collect bool) {
	if agentInstanceID == "" {
		agentInstanceID = ClaudeInstanceID("")
	}
	osUser := runtime.OSUserID()
	now := time.Now().UTC()
	fields := map[string]any{}
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	if metadata := dlp.Metadata(false); metadata != nil {
		fields["_axivow_dlp"] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	if _, truncated := truncateTextDelta(e.Delta); truncated {
		coverage = markTextDeltaTruncated(coverage)
	}
	scrubbedRaw, _, ok := runtime.ScrubJSONWithMemo(set, memo, raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以整绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// Record the producing hook process in O(1); the helper resolves the owning
	// client asynchronously instead of walking the process table inside the
	// hook's synchronous decision budget.
	_ = runtime.RecordAdapterHookSessionPID(spoolPath, sessionID, productID, os.Getpid())
	version := toolTranscriptVersion(e, now)
	if sessionSource != "native" || (e.HookEventName != "SessionStart" && version == "") {
		launch = nil
	} else if collect {
		launch = captureLaunchImage(version)
	}
	obs := runtime.EventRecord{
		ProductVersion:  version,
		LaunchImage:     launch,
		VersionSource:   "claude-hook-tool-transcript",
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		NativeToolID:    e.ToolUseID,
		NativeAgentID:   e.AgentID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	if err := runtime.AppendEventRecord(spoolPath, obs); err != nil {
		reportSpoolError("事件", err)
	}
	if d.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, d)
	decisionFields := map[string]any{
		"action":           action,
		"rule_id":          d.RuleID,
		"policy_version":   policy.Version,
		"control_point":    e.HookEventName,
		"reason":           d.Reason,
		"execution_status": execStatus,
		"target_event_id":  obs.EventID,
		"detected":         categoriesOf(dlp),
	}
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		NativeToolID:    e.ToolUseID,
		NativeAgentID:   e.AgentID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields:          decisionFields,
		ObservedAt:      now,
	}
	if err := runtime.AppendEventRecord(spoolPath, dec); err != nil {
		reportSpoolError("策略决定事件", err)
	}
}

// sessionIdentity returns the native session id, or a synthetic key derived
// from the transcript path when the client provides none. The synthetic key is
// stable within one transcript and never merges across sessions.
// syntheticSessionID is generated once per hook process when the source provides
// no session id. It scopes correlation to this Claude process only.
var syntheticSessionID = newEventID()

func sessionIdentity(e HookEvent) (string, string) {
	if e.SessionID != "" {
		return e.SessionID, "native"
	}
	if e.TranscriptPath != "" {
		sum := sha256.Sum256([]byte(e.TranscriptPath))
		return "transcript-" + hex.EncodeToString(sum[:8]), "synthetic"
	}
	return "synthetic-" + syntheticSessionID, "synthetic"
}

func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, d := range dlp.Detections {
		out = append(out, d.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// egressBlockNotice 在会话使用的模型地址命中拦截规则时给出用户可见提示。
// 它只影响提示文本，不改变本次提问的放行/阻断决策。
//
// 提示必须区分“策略要求拦截”和“本机确实在拦截”：策略可以只启用 DNS/hosts
// 层，而使用代理或自定义 DNS 的客户端会绕过该层。未启用任何作用于模型请求
// 的执行层时不得声称已拦截。
func egressBlockNotice(policy runtime.PolicyBundle, e HookEvent) string {
	if e.HookEventName != "UserPromptSubmit" || policy.Runtime.Egress == nil {
		return ""
	}
	// Claude Code 通过 ANTHROPIC_BASE_URL 指向模型地址；未设置时为官方默认地址。
	host := egress.HostFromAddress(os.Getenv("ANTHROPIC_BASE_URL"))
	if host == "" {
		host = "api.anthropic.com"
	}
	egressPolicy := *policy.Runtime.Egress
	// 观察模式下端点会把拦截动作降级为观察，不得提示已拦截。
	mode := egressPolicy.PublishMode(string(policy.Runtime.Mode))
	d := egressPolicy.Clamp(mode).Decide(host, productID)
	if d.Expectation != egress.ActionBlock {
		return ""
	}
	switch layers := enforcedEgressLayers(egressPolicy.Enforcement); {
	case len(layers) == 0:
		return fmt.Sprintf(
			"%s: 模型地址 %s 命中平台拦截策略，但本机没有启用能拦截模型请求的执行层（DNS、IP 规则、本地代理均为关闭），请求不会被拦截；请联系管理员调整模型访问策略。",
			securityBrand, host)
	case len(layers) == 1 && layers[0] == "DNS/hosts":
		return fmt.Sprintf(
			"%s: 模型地址 %s 命中平台拦截策略，当前仅启用 DNS/hosts 层；使用代理或自定义 DNS 的客户端仍可能访问。如需强制阻断，请在控制台启用 IP 规则层或本地代理层。",
			securityBrand, host)
	default:
		return fmt.Sprintf("%s: %s", securityBrand,
			egressPolicy.RenderBlockedNotice(host, 443, d.RuleID))
	}
}

// enforcedEgressLayers 返回真正作用于模型请求的执行层。托管配置层只把地址
// 写进受控产品的 WebFetch 配置，不覆盖模型 API 流量，因此不计入拦截能力。
func enforcedEgressLayers(e egress.Enforcement) []string {
	var layers []string
	if e.DNS == egress.LayerModeEnforce {
		layers = append(layers, "DNS/hosts")
	}
	if e.IPRules == egress.LayerModeEnforce {
		layers = append(layers, "IP 规则")
	}
	if e.Proxy == egress.LayerModeEnforce {
		layers = append(layers, "本地代理")
	}
	return layers
}
