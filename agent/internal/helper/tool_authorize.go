package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// toolAuthorizeTimeout bounds one synchronous authorization call. The helper's
// budget is deliberately shorter than the AI judgment budget: authorization is
// a grant lookup, not a model call.
const toolAuthorizeTimeout = 500 * time.Millisecond

const (
	// toolAuthGapUnavailable 表示本次工具动作未取得后端授权判定（桥不可用、
	// 超时、RPC 失败）。调用方必须按 fail-closed 处理高风险工具。
	toolAuthGapUnavailable = "tool_authorization_unavailable"
	// toolAuthGapInvalidResponse 表示后端返回了无法识别的 effect。
	toolAuthGapInvalidResponse = "tool_authorization_invalid_response"
	// toolAuthReasonApprovalRequired 是无原生审批通道时的显式拒绝原因。
	toolAuthReasonApprovalRequired = "approval_required"
)

// toolAuthorizationEvents 是携带工具动作、可在执行前授权的事件。产品原生
// 事件名保持原样；不在表中或缺少 tool_name 的事件只观察，不做授权。
var toolAuthorizationEvents = map[string]bool{
	"PreToolUse":           true,
	"preToolUse":           true,
	"pre_tool_call":        true,
	"tool.execute.before":  true,
	"before_tool_call":     true,
	"beforeShellExecution": true,
	"beforeMCPExecution":   true,
	"beforeReadFile":       true,
	"beforeTabFileRead":    true,
	"tools/pre-execute":    true,
}

// builtinReadOnlyTools 是授权不可用时唯一允许继续的显式只读白名单。它必须
// 与 Backend ToolGrant 的内置只读集合保持一致；不得按前缀或产品默认值扩展。
var builtinReadOnlyTools = map[string]bool{
	"read":         true,
	"glob":         true,
	"grep":         true,
	"list":         true,
	"view":         true,
	"ls":           true,
	"notebookread": true,
}

// toolAuthorizeSync applies ToolGrant authorization to one synchronous tool
// action before AI judgment. It returns native deny bytes, or nil when the
// action may continue to the contextual judgment path.
func toolAuthorizeSync(ctx context.Context, opts Options, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string) []byte {
	return toolAuthorizeSyncWithTimeout(ctx, opts, product, envelope, raw, instanceID, toolAuthorizeTimeout)
}

func toolAuthorizeSyncWithTimeout(ctx context.Context, opts Options, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string, timeout time.Duration) []byte {
	if len(raw) == 0 || envelope.CoverageGap != "" {
		return nil
	}
	if !toolAuthorizationEvents[envelope.EventName] {
		return nil
	}
	toolName, input := extractToolCall(raw)
	if toolName == "" {
		// 没有工具名的“工具事件”无法映射动作，只观察。
		return nil
	}
	action := classifyToolAction(toolName)
	resp, err := judgebridge.Authorize(ctx, judgebridge.StatePath(opts.Home), judgebridge.AuthorizeRequest{
		Product:         string(product),
		NativeSessionID: envelope.SessionID,
		ToolName:        toolName,
		Action:          action,
		ParamsHash:      canonicalParamsHash(input),
		ResourceJSON:    toolResourceJSON(input),
	}, timeout)
	if err != nil {
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapUnavailable,
			"工具授权不可用，事件 "+envelope.EventName+" 未取得后端判定；内置只读工具已放行，其余工具已拒绝")
		if builtinReadOnlyTools[strings.ToLower(toolName)] {
			return nil
		}
		return judgeDenyFor(product, envelope.EventName, "tool authorization unavailable (fail closed)")
	}
	switch strings.ToLower(strings.TrimSpace(resp.Effect)) {
	case "allow":
		return nil
	case "deny":
		reason := "tool authorization denied"
		if code := strings.TrimSpace(resp.ReasonCode); code != "" {
			reason += ": " + code
		}
		return judgeDenyFor(product, envelope.EventName, reason)
	case "require_approval":
		// 当前没有 adapter 声明经过验证的原生 ask 通道。明确拒绝，不能把
		// require_approval 静默降级为 allow。
		return judgeDenyFor(product, envelope.EventName, toolAuthReasonApprovalRequired)
	default:
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapInvalidResponse,
			"工具授权返回未知 effect，事件 "+envelope.EventName+" 已按 fail-closed 处理")
		if builtinReadOnlyTools[strings.ToLower(toolName)] {
			return nil
		}
		return judgeDenyFor(product, envelope.EventName, "tool authorization invalid response (fail closed)")
	}
}

func recordToolAuthGap(opts Options, product adapter.ProductID, eventName, instanceID, reason, detail string) {
	if opts.SpoolPath == "" {
		return
	}
	_ = runtime.RecordCoverageGap(opts.SpoolPath, string(product), "", instanceID, reason, detail)
}

// classifyToolAction maps a product tool name to the generic ToolGrant action.
// Unknown tools are executable by default, never read-only.
func classifyToolAction(toolName string) string {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "glob", "grep", "list", "view", "ls", "notebookread", "read_file", "readfile":
		return "read"
	case "write", "edit", "multiedit", "notebookedit", "write_file", "writefile", "apply_patch":
		return "write"
	case "webfetch", "websearch", "http", "network", "curl", "wget", "fetch", "request":
		return "network"
	default:
		return "execute"
	}
}

// extractToolCall resolves the tool name and parameter object across product
// envelopes: top-level tool_name/tool, OpenClaw's event.toolName+params,
// DeepSeek Harness's event.name+arguments, Cline's preToolUse.toolName+
// parameters, and Kilo's top-level tool+args.
func extractToolCall(raw map[string]any) (string, map[string]any) {
	toolName := firstNonEmptyString(raw["tool_name"], raw["tool"])
	var input map[string]any
	if event, ok := raw["event"].(map[string]any); ok {
		toolName = firstNonEmptyString(toolName, event["toolName"], event["name"], event["tool_name"])
		input = firstMap(event["params"], event["arguments"], event["args"], event["tool_input"])
	}
	if ctx, ok := raw["ctx"].(map[string]any); ok {
		toolName = firstNonEmptyString(toolName, ctx["toolName"], ctx["tool_name"])
	}
	if pre, ok := raw["preToolUse"].(map[string]any); ok {
		toolName = firstNonEmptyString(toolName, pre["toolName"], pre["tool_name"])
		if input == nil {
			input = firstMap(pre["parameters"], pre["params"])
		}
	}
	if input == nil {
		input = firstMap(raw["tool_input"], raw["args"], raw["parameters"], raw["arguments"])
	}
	if input == nil {
		input = map[string]any{}
	}
	// Cursor 的 beforeShellExecution/beforeReadFile 等事件把 command、file_path
	// 或 url 放在顶层；仅在工具入参没有同名字段时补入，command 只参与摘要。
	for _, key := range []string{"command", "file_path", "path", "url", "host", "mcp_server_url"} {
		if _, exists := input[key]; exists {
			continue
		}
		if value, ok := raw[key]; ok {
			input[key] = value
		}
	}
	return strings.TrimSpace(toolName), input
}

func firstNonEmptyString(values ...any) string {
	for _, value := range values {
		if text, ok := value.(string); ok {
			if text = strings.TrimSpace(text); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstMap(values ...any) map[string]any {
	for _, value := range values {
		if mapped, ok := value.(map[string]any); ok && mapped != nil {
			return mapped
		}
	}
	return nil
}

// canonicalParamsHash is the SHA-256 of the canonical parameter JSON. Go's
// encoding/json sorts map keys, so equal parameter sets produce equal digests.
// The parameters themselves never leave the endpoint through this path.
func canonicalParamsHash(input map[string]any) string {
	if input == nil {
		input = map[string]any{}
	}
	data, err := json.Marshal(input)
	if err != nil {
		data = []byte("{}")
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// toolResource is the resource_json shape accepted by the Backend. Only
// identifiers needed for scope matching are sent; commands and payload text
// are never included.
type toolResource struct {
	Paths []string `json:"paths,omitempty"`
	Hosts []string `json:"hosts,omitempty"`
}

func toolResourceJSON(input map[string]any) string {
	resource := toolResource{
		Paths: extractPathValues(input),
		Hosts: extractHostValues(input),
	}
	data, err := json.Marshal(resource)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func extractPathValues(input map[string]any) []string {
	var out []string
	for _, key := range []string{"file_path", "path", "notebook_path", "paths"} {
		out = appendUniqueStrings(out, stringValues(input[key])...)
	}
	return out
}

func extractHostValues(input map[string]any) []string {
	var out []string
	for _, key := range []string{"url", "mcp_server_url", "host", "hosts", "domain"} {
		for _, value := range stringValues(input[key]) {
			if host := hostOf(value); host != "" {
				out = appendUniqueStrings(out, host)
			}
		}
	}
	return out
}

func stringValues(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func appendUniqueStrings(out []string, values ...string) []string {
	seen := make(map[string]bool, len(out)+len(values))
	for _, value := range out {
		seen[value] = true
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// hostOf extracts a hostname from a URL or host value. URL paths, queries and
// userinfo are dropped so credentials and query parameters never reach the
// authorization request.
func hostOf(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Hostname() == "" {
			return ""
		}
		return strings.ToLower(parsed.Hostname())
	}
	if i := strings.IndexAny(value, "/?#"); i >= 0 {
		value = value[:i]
	}
	if i := strings.LastIndex(value, "@"); i >= 0 {
		value = value[i+1:]
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	value = strings.Trim(value, "[]")
	return strings.ToLower(value)
}
