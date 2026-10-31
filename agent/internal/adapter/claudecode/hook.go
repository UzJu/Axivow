// Package claudecode 的 Hook 处理器：作为 Settings Hook 子命令运行，从 stdin 读单个
// Claude Code Hook 事件 JSON，本地评估策略后向 stdout 写决策（block/deny）或空输出（放行）。
package claudecode

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"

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
}

// HandleHook 从 stdin 读取事件、评估策略、向 stdout 写决策。诊断错误返回 error（由调用方写 stderr）。
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy) error {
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
	normalized := normalize(e, data)
	matched := detect(normalized)
	decision := runtime.Decide(p, normalized, matched)
	return writeDecision(stdout, e, decision)
}

// normalize 将 Claude Code Hook 事件映射为共享 RuntimeEvent，保留原始扩展字段。
func normalize(e HookEvent, raw []byte) adapter.RuntimeEvent {
	fields := map[string]any{}
	if e.Prompt != "" {
		fields["prompt"] = e.Prompt
	}
	if e.ToolName != "" {
		fields["tool_name"] = e.ToolName
	}
	if len(e.ToolInput) > 0 {
		fields["tool_input"] = json.RawMessage(e.ToolInput)
	}
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface("cli"),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.TranscriptPath,
		Fields:          fields,
		Raw:             raw,
	}
}

// apiKeyPattern 匹配常见 API 密钥形态，用于 secret.api_key 检测器。
var apiKeyPattern = regexp.MustCompile(`(sk-ant-[A-Za-z0-9_-]+|sk-[A-Za-z0-9]{20,}|AIza[0-9A-Za-z_-]{30,}|ghp_[A-Za-z0-9]{30,})`)

// detect 对事件实际可见字段做凭证检测。只检测 Hook 暴露的字段，不读取凭证存储。
func detect(e adapter.RuntimeEvent) bool {
	for _, v := range e.Fields {
		switch s := v.(type) {
		case string:
			if apiKeyPattern.MatchString(s) {
				return true
			}
		}
	}
	return false
}

// writeDecision 将决策写回 stdout。放行时输出为空（Claude Code 视为 allow）。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	out := hookOutput{}
	switch e.HookEventName {
	case "PreToolUse":
		decision := "deny"
		if d.Action == runtime.ActionDeny {
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName:            e.HookEventName,
				PermissionDecision:       decision,
				PermissionDecisionReason: d.Reason,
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
