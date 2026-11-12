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
	// toolAuthGapDataClassification 表示策略未启用任何 DLP 规则，工具输入的
	// 敏感数据分类不可用；data_classes 保持为空，绝不猜测。
	toolAuthGapDataClassification = "tool_data_classification_unavailable"
	// toolAuthGapDataClassificationTruncated 表示工具输入文本超出分类检查上限，
	// 已检查部分仍有效，但分类可能不完整。
	toolAuthGapDataClassificationTruncated = "tool_data_classification_truncated"
	// toolAuthGapPathIdentity 表示目标路径无法可靠解析，本次授权不携带 paths；
	// 带路径范围的 grant 因此不会命中（不会回退原始字符串前缀）。
	toolAuthGapPathIdentity = "tool_path_identity_unresolved"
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

// builtinReadOnlyTools 是授权不可用时唯一允许继续的显式只读白名单，只覆盖
// 产品/adapter 已核对的原生只读工具。MCP 工具名由工具作者自定（get、read、
// query 都不能证明无副作用，也不能证明 Server 被批准），因此 MCP 标识即使
// basename 命中也不放行；没有显式 grant 时回到审批，授权不可用时拒绝。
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
// action may continue to the contextual judgment path. detectors is the
// platform sensitive-data detector set, the same set used by event DLP; it is
// only used to label data_classes, never to send values.
func toolAuthorizeSync(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string) []byte {
	return toolAuthorizeSyncWithTimeout(ctx, opts, detectors, product, envelope, raw, instanceID, toolAuthorizeTimeout)
}

func toolAuthorizeSyncWithTimeout(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string, timeout time.Duration) []byte {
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
	toolName = normalizeMCPToolName(raw, input, toolName)
	action := classifyToolAction(toolName)
	resourceJSON, classification, pathResolution := toolResourceJSONWithCWD(input, eventCWD(raw), detectors)
	if !classification.Classified {
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapDataClassification,
			"敏感数据分类不可用（策略未启用 DLP 规则），本次授权未携带 data_classes；后端敏感数据策略无法据此判定")
	} else if !classification.Complete {
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapDataClassificationTruncated,
			"工具输入文本超出分类检查上限，data_classes 可能不完整")
	}
	if pathResolution.State != pathResolutionResolved {
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapPathIdentity,
			"目标路径无法可靠解析（"+pathResolution.Reason+"），本次授权不携带 paths；路径范围 grant 不会命中")
	}
	resp, err := judgebridge.Authorize(ctx, judgebridge.StatePath(opts.Home), judgebridge.AuthorizeRequest{
		Product:         string(product),
		NativeSessionID: envelope.SessionID,
		ToolName:        toolName,
		Action:          action,
		ParamsHash:      canonicalParamsHash(input),
		ResourceJSON:    resourceJSON,
	}, timeout)
	if err != nil {
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapUnavailable,
			"工具授权不可用，事件 "+envelope.EventName+" 未取得后端判定；内置只读工具已放行，其余工具已拒绝")
		if isBuiltinReadOnlyTool(toolName) {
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
		// Backend 只在确实创建/复用真实审批请求时返回 request id。没有 id
		// 时不能 ask，也不能把 require_approval 静默降级为 allow。
		requestID := strings.TrimSpace(resp.ApprovalRequestID)
		if requestID == "" {
			return judgeDenyFor(product, envelope.EventName, toolAuthReasonApprovalRequired)
		}
		reason := toolAuthReasonApprovalRequired + " (approval_request_id=" + requestID +
			", 请在 Axivow 控制台批准后重试)"
		// Do not emit a product-native "ask": Claude Code may execute the tool
		// when the local user allows, which would bypass the Backend grant. The
		// action must stay denied until the console approval creates a grant and
		// the client retries.
		return judgeDenyFor(product, envelope.EventName, reason)
	default:
		recordToolAuthGap(opts, product, envelope.EventName, instanceID, toolAuthGapInvalidResponse,
			"工具授权返回未知 effect，事件 "+envelope.EventName+" 已按 fail-closed 处理")
		if isBuiltinReadOnlyTool(toolName) {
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
// MCP identifiers are reduced to their tool basename first. Unknown tools are
// executable by default, never read-only. Outbound network tools map to
// data:egress; Backend treats data:egress and network as the same capability.
func classifyToolAction(toolName string) string {
	name := strings.ToLower(strings.TrimSpace(toolName))
	if _, tool, ok := splitMCPToolName(toolName); ok {
		name = strings.ToLower(tool)
	}
	switch name {
	case "read", "glob", "grep", "list", "view", "ls", "notebookread", "read_file", "readfile",
		"get", "get_file", "getfile", "list_files", "listfiles", "search", "search_code",
		"search_files", "find", "query", "lookup", "describe", "stat":
		return "read"
	case "write", "edit", "multiedit", "notebookedit", "write_file", "writefile", "apply_patch":
		return "write"
	case "webfetch", "websearch", "http", "network", "curl", "wget", "fetch", "request",
		"egress", "upload", "post", "send":
		return "data:egress"
	default:
		return "execute"
	}
}

// isBuiltinReadOnlyTool reports whether a tool is on the explicit native
// read-only whitelist. MCP identifiers never qualify, even when their basename
// matches a native read name.
func isBuiltinReadOnlyTool(toolName string) bool {
	if isMCPToolIdentifier(toolName) {
		return false
	}
	return builtinReadOnlyTools[strings.ToLower(strings.TrimSpace(toolName))]
}

// isMCPToolIdentifier reports whether a name is MCP-sourced in either the
// product form (mcp__server__tool) or the canonical form (mcp:server/tool).
// The canonical form also carries the "unknown server" placeholder.
func isMCPToolIdentifier(toolName string) bool {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	return strings.HasPrefix(lower, "mcp:") || strings.HasPrefix(lower, "mcp__")
}

// mcpSourceKeys 是产品用来声明“这次调用来自 MCP”的字段。只要其中一个键存在
// （即使值为空），事件就不能被当成原生工具处理：缺少 Server 身份时应保持
// unknown，而不是去掉来源冒充本地 Read。
var mcpSourceKeys = []string{"mcp_server", "mcp_server_name", "mcp_server_url", "mcp_tool", "mcpServerName", "mcpServer"}

// hasMCPSourceMarker reports whether the envelope or tool input declares an MCP
// origin, including the case where the server identity is missing.
func hasMCPSourceMarker(raw, input map[string]any, toolName string) bool {
	if isMCPToolIdentifier(toolName) {
		return true
	}
	if hasMCPKey(raw) || hasMCPKey(input) {
		return true
	}
	return false
}

func hasMCPKey(values map[string]any) bool {
	if values == nil {
		return false
	}
	for _, key := range mcpSourceKeys {
		if _, ok := values[key]; ok {
			return true
		}
	}
	for _, nested := range []string{"event", "ctx", "preToolUse"} {
		if inner, ok := values[nested].(map[string]any); ok && hasMCPKey(inner) {
			return true
		}
	}
	return false
}

// normalizeMCPToolName converts product MCP identifiers to the canonical
// mcp:<server>/<tool> form used for grants. The raw product form is preserved
// by Backend when it records the decision; only matching uses the canonical
// identifier. Server fields may be a string or Claude Code's {name, source}
// object and may appear at the top level or inside event/preToolUse/ctx.
func normalizeMCPToolName(raw map[string]any, input map[string]any, toolName string) string {
	if server, tool, ok := splitMCPToolName(toolName); ok {
		return "mcp:" + server + "/" + tool
	}
	server := extractMCPServer(raw)
	if server == "" && input != nil {
		server = extractMCPServer(input)
	}
	tool := firstNonEmptyString(raw["mcp_tool"], input["mcp_tool"])
	if tool == "" {
		tool = toolName
	}
	if s, t, ok := splitMCPToolName(tool); ok {
		return "mcp:" + s + "/" + t
	}
	if server == "" {
		if hasMCPSourceMarker(raw, input, toolName) {
			// 有 MCP 来源标志但缺 Server 身份：保持 unknown，不冒充原生工具。
			return "mcp:unknown/" + tool
		}
		return toolName
	}
	return "mcp:" + server + "/" + tool
}

func extractMCPServer(raw map[string]any) string {
	if raw == nil {
		return ""
	}
	if server := mcpServerValue(raw["mcp_server"]); server != "" {
		return server
	}
	for _, key := range []string{"mcp_server_name", "server", "server_name"} {
		if server := firstNonEmptyString(raw[key]); server != "" {
			return server
		}
	}
	for _, key := range []string{"event", "preToolUse", "ctx"} {
		if nested, ok := raw[key].(map[string]any); ok {
			if server := extractMCPServer(nested); server != "" {
				return server
			}
		}
	}
	return ""
}

// mcpServerValue accepts both a plain server name and Claude Code's
// {name, source} provenance object.
func mcpServerValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		return firstNonEmptyString(typed["name"], typed["server"], typed["server_name"])
	default:
		return ""
	}
}

// splitMCPToolName splits mcp__<server>__<tool> and mcp:<server>/<tool>. The
// first separator wins so tool names may contain further "__" or "/".
func splitMCPToolName(name string) (server, tool string, ok bool) {
	name = strings.TrimSpace(name)
	switch {
	case strings.HasPrefix(name, "mcp__"):
		server, tool, found := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
		if found && server != "" && tool != "" {
			return server, tool, true
		}
	case strings.HasPrefix(name, "mcp:"):
		server, tool, found := strings.Cut(strings.TrimPrefix(name, "mcp:"), "/")
		if found && server != "" && tool != "" {
			return server, tool, true
		}
	}
	return "", "", false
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
// are never included. paths carries the targets resolved by this endpoint (not
// the raw product strings) together with the path style and resolution state,
// so the Backend can apply directory boundaries without interpreting a remote
// filesystem using its own OS rules. data_classes are DLP labels derived from
// the tool input's textual values (command, path, URL, parameter values) with
// path-name and parameter-key markers as supplementary hints; only the labels
// are sent, never the values. They participate in grant scope matching and
// Backend's sensitive-data policy.
type toolResource struct {
	Paths          []string `json:"paths,omitempty"`
	Hosts          []string `json:"hosts,omitempty"`
	DataClasses    []string `json:"data_classes,omitempty"`
	PathStyle      string   `json:"path_style,omitempty"`
	PathResolution string   `json:"path_resolution,omitempty"`
}

// toolResourceJSON builds resource_json and reports whether sensitive-data
// classification ran and whether it inspected every text value. cwd comes from
// the product envelope; it is never replaced with the helper's own cwd.
func toolResourceJSON(input map[string]any, detectors runtime.DetectorSet) (string, toolDataClassResult) {
	resource, classification, _ := toolResourceJSONWithCWD(input, "", detectors)
	return resource, classification
}

func toolResourceJSONWithCWD(input map[string]any, cwd string, detectors runtime.DetectorSet) (string, toolDataClassResult, toolPathResolution) {
	classification := classifyToolDataClasses(input, detectors)
	paths := resolveToolPaths(hostPathStyle(), input, cwd)
	resource := toolResource{
		Paths:          paths.Paths,
		Hosts:          extractHostValues(input),
		PathStyle:      paths.Style,
		PathResolution: paths.State,
	}
	if classification.Classified {
		resource.DataClasses = dataClassLabels(classification.Hints)
	}
	data, err := json.Marshal(resource)
	if err != nil {
		return "{}", classification, paths
	}
	return string(data), classification, paths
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
