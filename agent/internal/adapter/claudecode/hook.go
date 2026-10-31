// Package claudecode 的 Hook 处理器：作为 Settings Hook 子命令运行，从 stdin 读单个
// Claude Code Hook 事件 JSON，本地评估策略后向 stdout 写决策（block/deny）或空输出（放行）。
package claudecode

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxHookInput 限制 Hook 输入大小（计划约定 1 MiB）。
const maxHookInput = 1 << 20

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
)

// HookEvent 是 Claude Code Settings Hook 的输入信封。保留原始 JSON 以支持未知字段。
type HookEvent struct {
	HookEventName  string          `json:"hook_event_name"`
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	Prompt         string          `json:"prompt"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolResponse   json.RawMessage `json:"tool_response"`
}

// hookOutput 是写回 stdout 的 Hook 决策。
type hookOutput struct {
	Decision           string              `json:"decision,omitempty"`
	Reason             string              `json:"reason,omitempty"`
	HookSpecificOutput *hookSpecificOutput `json:"hookSpecificOutput,omitempty"`
}

type hookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
	// UpdatedInput carries the redacted tool input for an allow decision.
	UpdatedInput json.RawMessage `json:"updatedInput,omitempty"`
}

// HandleHook 从 stdin 读取事件、评估策略、向 stdout 写决策，并把脱敏事件与策略决定追加到
// 本地事件缓冲文件（spoolPath 为空时不写）。诊断错误返回 error（由调用方写 stderr）。
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		return errors.New("Hook 输入超过 1 MiB 上限")
	}
	var e HookEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return errors.New("Hook 输入不是有效 JSON")
	}
	normalized := normalize(e)
	// 只检查 Hook 实际暴露的字段；在事件离开端点前不可逆脱敏。
	dlp := runtime.ScrubFields(normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(p, normalized, dlp.Matches)
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && e.HookEventName == "PreToolUse" {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, p, dlp, decision, agentInstanceID)
	}
	return writeDecision(stdout, e, decision, redacted)
}

// recordHookEvents appends the scrubbed event and, when a rule applied, the
// policy decision to the local spool file for the daemon to upload. Raw
// payloads are scrubbed too; unparseable payloads are dropped rather than
// leaking secrets.
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, agentInstanceID string) {
	if agentInstanceID == "" {
		agentInstanceID = ClaudeInstanceID("")
	}
	osUser := runtime.OSUserID()
	now := time.Now().UTC()
	fields := map[string]any{}
	for k, v := range dlp.Fields {
		fields[k] = v
	}
	if len(dlp.Detections) > 0 {
		cats := make([]string, 0, len(dlp.Detections))
		for _, det := range dlp.Detections {
			cats = append(cats, det.Category)
		}
		fields["_axivow_dlp"] = map[string]any{
			"categories": cats,
			"scrubbed":   true,
			"applied":    d.Action == runtime.ActionRedact,
		}
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	scrubbedRaw, _, ok := runtime.ScrubJSON(raw)
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以整绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// Record the producing process so a session-targeted Kill Switch can verify
	// a fresh PID instead of terminating every Claude process.
	_ = runtime.RecordSessionPID(spoolPath, sessionID, os.Getpid())
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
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
	action, execStatus := decisionLabels(d)
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: "AxivowPolicyDecision",
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        osUser,
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"action":           action,
			"rule_id":          d.RuleID,
			"policy_version":   p.Version,
			"control_point":    e.HookEventName,
			"reason":           d.Reason,
			"execution_status": execStatus,
			"target_event_id":  obs.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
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

func decisionLabels(d runtime.Decision) (action, execStatus string) {
	switch d.Action {
	case runtime.ActionDeny:
		return "denied", "enforced"
	case runtime.ActionRedact:
		return "redacted", "enforced"
	}
	switch d.WouldAction {
	case runtime.ActionDeny:
		return "would_block", "not_applied"
	case runtime.ActionRedact:
		return "would_redact", "not_applied"
	}
	return "detected", "not_applied"
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// normalize 将 Claude Code Hook 事件映射为共享 RuntimeEvent，保留原始扩展字段。
// 结构化字段（tool_input/tool_response）解析为通用值，供 DLP 递归检查；解析失败
// 时保留原字符串，仍会接受 DLP 检查。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	if e.Prompt != "" {
		fields["prompt"] = e.Prompt
	}
	if e.ToolName != "" {
		fields["tool_name"] = e.ToolName
	}
	if len(e.ToolInput) > 0 {
		fields["tool_input"] = decodeJSONValue(e.ToolInput)
	}
	if len(e.ToolResponse) > 0 {
		fields["tool_response"] = decodeJSONValue(e.ToolResponse)
	}
	if e.Cwd != "" {
		fields["cwd"] = e.Cwd
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurface()),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.TranscriptPath,
		Fields:          fields,
	}
}

// decodeJSONValue parses a JSON payload into generic values, keeping numbers
// as json.Number to avoid precision loss.
func decodeJSONValue(raw []byte) any {
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	return v
}

// writeDecision 将决策写回 stdout。放行时输出为空（Claude Code 视为 allow）。
// PreToolUse 的 redact 只有在能生成 updatedInput 时才以 allow 放行改写后的输入；
// 生成失败时显式 deny，绝不静默降级。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, redacted json.RawMessage) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	out := hookOutput{}
	switch e.HookEventName {
	case "PreToolUse":
		switch d.Action {
		case runtime.ActionDeny:
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName:            e.HookEventName,
				PermissionDecision:       "deny",
				PermissionDecisionReason: d.Reason,
			}
		case runtime.ActionRedact:
			if len(redacted) == 0 {
				out.HookSpecificOutput = &hookSpecificOutput{
					HookEventName:            e.HookEventName,
					PermissionDecision:       "deny",
					PermissionDecisionReason: "脱敏失败，拒绝执行",
				}
			} else {
				out.HookSpecificOutput = &hookSpecificOutput{
					HookEventName:            e.HookEventName,
					PermissionDecision:       "allow",
					PermissionDecisionReason: d.Reason,
					UpdatedInput:             redacted,
				}
			}
		}
	case "UserPromptSubmit":
		out.Decision = "block"
		out.Reason = d.Reason
	}
	if out.Decision == "" && out.HookSpecificOutput == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// redactedToolInput marshals the scrubbed tool input and applies the policy's
// replacement text to DLP placeholders. It returns nil if the value cannot be
// encoded, which the writer turns into an explicit deny.
func redactedToolInput(v any, replacement string) json.RawMessage {
	if v == nil {
		return nil
	}
	if replacement != "" {
		v = replaceRedactionPlaceholders(v, replacement)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}

var redactionPlaceholderRE = regexp.MustCompile(`\[已脱敏:[^\]]+\]`)

func replaceRedactionPlaceholders(v any, replacement string) any {
	switch t := v.(type) {
	case string:
		return redactionPlaceholderRE.ReplaceAllString(t, replacement)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = replaceRedactionPlaceholders(val, replacement)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = replaceRedactionPlaceholders(val, replacement)
		}
		return out
	default:
		return v
	}
}
