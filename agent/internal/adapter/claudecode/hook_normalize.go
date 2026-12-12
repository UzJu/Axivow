package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// normalize 将 Claude Code Hook 事件映射为共享 RuntimeEvent，保留原始扩展字段。
// 结构化字段（tool_input/tool_response）解析为通用值，供 DLP 递归检查；解析失败
// 时保留原字符串，仍会接受 DLP 检查。
func normalize(e HookEvent) adapter.RuntimeEvent {
	fields := map[string]any{}
	addStringField(fields, "prompt", e.Prompt)
	addStringField(fields, "prompt_id", e.PromptID)
	addStringField(fields, "tool_name", e.ToolName)
	addStringField(fields, "tool_use_id", e.ToolUseID)
	addRawField(fields, "tool_input", e.ToolInput)
	addRawField(fields, "tool_response", e.ToolResponse)
	addRawField(fields, "tool_calls", e.ToolCalls)
	addStringField(fields, "cwd", e.Cwd)
	addStringField(fields, "scratchpad_dir", e.ScratchpadDir)
	addStringField(fields, "permission_mode", e.PermissionMode)
	if len(e.Effort) > 0 {
		effort := decodeJSONValue(e.Effort)
		if effort != nil {
			fields["effort"] = effort
			if object, ok := effort.(map[string]any); ok {
				if level, ok := object["level"].(string); ok && level != "" {
					fields["effort_level"] = level
				}
			}
		}
	}
	addStringField(fields, "agent_id", e.AgentID)
	addStringField(fields, "agent_type", e.AgentType)
	addStringField(fields, "teammate_name", e.TeammateName)
	addStringField(fields, "team_name", e.TeamName)
	addRawField(fields, "duration_ms", e.DurationMS)
	addStringField(fields, "source", e.Source)
	// DirectoryAdded 与 FileChanged 都携带 directory；不能只在记忆事件里读取，
	// 否则 DirectoryAdded 会静默丢掉该字段。
	addStringField(fields, "directory", e.Directory)
	addRawField(fields, "mcp_server", e.MCPServer)
	addStringField(fields, "mcp_server_name", e.MCPServerName)
	addStringField(fields, "notification_type", e.NotificationType)
	addStringField(fields, "message", e.Message)
	addStringField(fields, "mode", e.Mode)
	addRawField(fields, "requested_schema", e.RequestedSchema)
	addRawField(fields, "error", e.Error)
	if e.IsInterrupt != nil {
		fields["is_interrupt"] = *e.IsInterrupt
	}
	addStringField(fields, "last_assistant_message", e.LastAssistantMessage)
	addStringField(fields, "reason", e.Reason)
	addStringField(fields, "from_model", e.FromModel)
	addStringField(fields, "to_model", e.ToModel)
	addStringField(fields, "task_id", e.TaskID)
	addStringField(fields, "task_subject", e.TaskSubject)
	addStringField(fields, "task_description", e.TaskDescription)
	addRawField(fields, "permission_suggestions", e.PermissionSuggestions)
	addRawField(fields, "action", e.Action)
	addRawField(fields, "content", e.Content)
	addMessageDisplayFields(fields, e)
	addMemoryFields(fields, e)
	return adapter.RuntimeEvent{
		Product:         adapter.ProductID(productID),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurface()),
		NativeEventName: e.HookEventName,
		NativeSessionID: e.SessionID,
		NativeAgentID:   e.AgentID,
		NativeToolID:    e.ToolUseID,
		Fields:          fields,
	}
}

// addMemoryFields 标准化 InstructionsLoaded / FileChanged 的记忆字段，以及
// ConfigChange 的原生 file_path。只在对应事件上读取这些字段，避免其他事件的
// 同名字段混入；缺失字段由 DLP 覆盖声明标记 not_observed，原始 JSON 仍由
// recordHookEvents 保留。
func addMemoryFields(fields map[string]any, e HookEvent) {
	switch e.HookEventName {
	case "ConfigChange":
		// ConfigChange 原生载荷带 file_path，runtime/selfprotect.go 的
		// ConfigChange 分支依赖该字段判定 Axivow 自有配置是否被改写。
		addStringField(fields, "file_path", e.FilePath)
		return
	case "InstructionsLoaded", "FileChanged":
	default:
		return
	}
	addStringField(fields, "file_path", e.FilePath)
	addStringField(fields, "memory_type", e.MemoryType)
	addStringField(fields, "load_reason", e.LoadReason)
	addRawField(fields, "globs", e.Globs)
	addStringField(fields, "trigger_file_path", e.TriggerFilePath)
	addStringField(fields, "parent_file_path", e.ParentFilePath)
	addStringField(fields, "event", e.Event)
	addStringField(fields, "directory", e.Directory)
}

// maxMemoryEvidenceBytes 限制记忆文件哈希的读取大小；只记录哈希与大小，
// 不把正文写入事件。
const maxMemoryEvidenceBytes int64 = 4 << 20

// attachFileEvidence 为记忆事件补充被加载/变更文件的内容哈希，供
// file_path + hash + session 关联。文件不可读或超限时只记录状态，不中断 Hook。
func attachFileEvidence(fields map[string]any, e HookEvent) {
	if e.HookEventName != "InstructionsLoaded" && e.HookEventName != "FileChanged" {
		return
	}
	path := strings.TrimSpace(e.FilePath)
	if path == "" || !filepath.IsAbs(path) {
		fields["file_hash_state"] = "not_collected"
		return
	}
	data, err := fsread.ReadFileLimit(path, maxMemoryEvidenceBytes)
	if err != nil {
		fields["file_hash_state"] = "not_collected"
		return
	}
	sum := sha256.Sum256(data)
	fields["file_hash"] = hex.EncodeToString(sum[:])
	fields["file_size"] = int64(len(data))
	fields["file_hash_state"] = "observed"
}

// addStringField records a present, non-empty scalar field.
func addStringField(fields map[string]any, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

// addRawField records a raw JSON value only when the client actually sent a
// non-null value. The value is decoded generically so DLP can inspect nested
// strings; the original field shape stays in the raw event record.
func addRawField(fields map[string]any, key string, raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	fields[key] = decodeJSONValue(raw)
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
