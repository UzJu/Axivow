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
	// 带路径范围的 grant 因此不会命中（不回退原始字符串前缀）。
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

// builtinReadOnlyTools 是授权不可用时唯一允许继续的显式只读白名单。它必须
// 与 Backend ToolGrant 的内置只读集合保持一致；不得按前缀、MCP basename 或
// 产品默认值扩展。未知 MCP 工具一律按高风险处理。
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
//
// The exported behavior keeps the legacy helper-local budget so existing
// callers and tests are unchanged; the server passes the request-derived budget
// through toolAuthorizeSyncBudget.
func toolAuthorizeSync(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string) []byte {
	return toolAuthorizeSyncBudget(ctx, opts, detectors, product, envelope, raw, instanceID, BudgetFromWaitMS(defaultWaitMS), runtime.DefaultObserveBundle(), "")
}

// toolAuthorizeSyncWithTimeout keeps the explicit-timeout form used by unit
// tests. The timeout maps onto the authorization segment of a synthetic budget.
func toolAuthorizeSyncWithTimeout(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string, timeout time.Duration) []byte {
	return toolAuthorizeSyncDecision(ctx, opts, detectors, product, envelope, raw, instanceID, timeout, runtime.DefaultObserveBundle(), "")
}

// toolAuthorizeSyncDecision is the testable form with an explicit policy and
// target event id. Authorization failures always follow the D1=C matrix.
func toolAuthorizeSyncDecision(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string, timeout time.Duration, policy runtime.PolicyBundle, targetEventID string) []byte {
	ms := int(timeout / time.Millisecond)
	if ms <= 0 {
		ms = int(toolAuthorizeTimeout / time.Millisecond)
	}
	return toolAuthorizeSyncBudget(ctx, opts, detectors, product, envelope, raw, instanceID,
		Budget{ClientMS: MaxWaitMS, WaitMS: MaxWaitMS, AuthMS: ms, JudgeMS: minJudgeMS, ObserveMS: defaultObserveMS}, policy, targetEventID)
}

// toolAuthorizeSyncBudget is the budget-aware authorization entry point. The
// authorization call is bounded by Budget.AuthMS so it always stays inside the
// caller's remaining deadline.
func toolAuthorizeSyncBudget(ctx context.Context, opts Options, detectors runtime.DetectorSet, product adapter.ProductID, envelope Envelope, raw map[string]any, instanceID string, budget Budget, policy runtime.PolicyBundle, targetEventID string) []byte {
	timeout := budget.AuthDuration()
	if timeout <= 0 {
		timeout = toolAuthorizeTimeout
	}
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
	classification := classifyToolDataClasses(input, detectors)
	coverage := envelopeCoverage(envelope, classification)
	resourceJSON := marshalToolResource(input, classification, coverage, eventCWD(raw))
	if envelope.Truncated {
		recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, "input_truncated",
			"上游信封已截断，工具输入未完整传入，本次分类可能不完整")
	}
	if len(rawPathValues(input)) > 0 {
		if paths := resolveToolPaths(hostPathStyle(), input, eventCWD(raw)); paths.State != pathResolutionResolved {
			recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
				toolAuthGapPathIdentity,
				"目标路径无法可靠解析（"+paths.Reason+"），本次授权不携带 paths；路径范围 grant 不会命中")
		}
	}
	switch classification.Coverage {
	case "not_collected":
		recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, toolAuthGapDataClassification,
			"敏感数据分类不可用（策略未启用 DLP 规则或预算耗尽），本次授权未携带完整 data_classes；后端敏感数据策略无法据此判定")
	case "truncated":
		recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID, toolAuthGapDataClassificationTruncated,
			"工具输入文本超出分类检查上限或预算，data_classes 可能不完整")
	}
	failure := FailurePolicy{
		Observe:    PolicyObserve(policy),
		FailClosed: opts.FailClosed != nil && opts.FailClosed[product],
		Offline:    opts.Offline,
		SyncEvent:  runtime.IsSynchronousEvent(string(product), envelope.EventName),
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
		return applyAuthorizationFailure(opts, product, envelope, instanceID, toolName, coverage, targetEventID,
			FailureAuthorizeTimeout, failure)
	}
	switch strings.ToLower(strings.TrimSpace(resp.Effect)) {
	case "allow":
		return nil
	case "deny":
		reason := "tool authorization denied"
		if code := strings.TrimSpace(resp.ReasonCode); code != "" {
			reason += ": " + code
		}
		recordToolAuthDeny(opts, product, envelope, instanceID, reason, FailureAuthorizeDenied, coverage, targetEventID)
		return judgeDenyFor(product, envelope.EventName, reason)
	case "require_approval":
		// Backend 只在确实创建/复用真实审批请求时返回 request id。没有 id
		// 时不能 ask，也不能把 require_approval 静默降级为 allow。
		requestID := strings.TrimSpace(resp.ApprovalRequestID)
		if requestID == "" {
			recordToolAuthDeny(opts, product, envelope, instanceID, toolAuthReasonApprovalRequired, FailureAuthorizeDenied, coverage, targetEventID)
			return judgeDenyFor(product, envelope.EventName, toolAuthReasonApprovalRequired)
		}
		reason := toolAuthReasonApprovalRequired + " (approval_request_id=" + requestID +
			", 请在 Axivow 控制台批准后重试)"
		// Do not emit a product-native "ask": Claude Code may execute the tool
		// when the local user allows, which would bypass the Backend grant. The
		// action must stay denied until the console approval creates a grant and
		// the client retries.
		recordToolAuthDeny(opts, product, envelope, instanceID, reason, FailureAuthorizeDenied, coverage, targetEventID)
		return judgeDenyFor(product, envelope.EventName, reason)
	default:
		return applyAuthorizationFailure(opts, product, envelope, instanceID, toolName, coverage, targetEventID,
			FailureAuthorizeInvalidResponse, failure)
	}
}

// applyAuthorizationFailure applies D1=C to a failed or unparseable
// authorization response. Observe/offline/no-explicit-fail_closed allow with a
// gap; only enforce + explicit fail_closed + verified control point deny.
func applyAuthorizationFailure(opts Options, product adapter.ProductID, envelope Envelope, instanceID, toolName, coverage, targetEventID string, trigger FailureTrigger, failure FailurePolicy) []byte {
	// MCP 调用在授权不可用时一律拒绝：工具名由作者自定，无法仅凭名称证明
	// 无副作用，也不存在“原生只读”这一依据，不能沿用降级放行矩阵。
	if isMCPToolIdentifier(toolName) && !isBuiltinReadOnlyTool(toolName) {
		reason := "tool authorization unavailable for MCP (fail closed)"
		recordToolAuthDeny(opts, product, envelope, instanceID, reason, trigger, coverage, targetEventID)
		return judgeDenyFor(product, envelope.EventName, reason)
	}
	outcome := DecideFailure(trigger, failure)
	if isBuiltinReadOnlyTool(toolName) {
		recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			trigger.String()+"_read_only_allowed", "内置只读工具在授权失败时放行，未取得后端判定")
		return nil
	}
	if outcome.Deny {
		recordToolAuthDeny(opts, product, envelope, instanceID, outcome.Reason, trigger, coverage, targetEventID)
		return judgeDenyFor(product, envelope.EventName, outcome.Reason)
	}
	if outcome.GapReason != "" {
		recordToolAuthGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			outcome.GapReason, outcome.Detail)
	}
	return nil
}

// recordToolAuthDeny 写入一次工具授权拒绝决策，去重由 audit.go 负责。
func recordToolAuthDeny(opts Options, product adapter.ProductID, envelope Envelope, instanceID, reason string, trigger FailureTrigger, coverage, targetEventID string) {
	audit := DecisionAudit{
		Product:             product,
		EventName:           envelope.EventName,
		SessionID:           envelope.SessionID,
		InstanceID:          instanceID,
		Reason:              reason,
		Trigger:             trigger,
		DataClassesCoverage: coverage,
		TargetEventID:       targetEventID,
	}
	var target []byte
	if targetEventID == "" {
		if len(envelope.Raw) > 0 {
			if data, err := json.Marshal(envelope.Raw); err == nil {
				target = data
			}
		}
		if len(target) == 0 {
			target = []byte(string(product) + "|" + envelope.SessionID + "|" + envelope.EventName + "|" + reason)
		}
	}
	recordDenyDecision(opts, audit, target)
}

func recordToolAuthGap(opts Options, product adapter.ProductID, eventName, sessionID, instanceID, reason, detail string) {
	recordDegradedGap(opts, product, eventName, sessionID, instanceID, reason, detail)
}

// envelopeCoverage 描述本次工具输入分类覆盖了多少内容。上游截断、DLP 单字段/
// 总预算截断或未扫描都不得声称 full。
func envelopeCoverage(envelope Envelope, classification toolDataClassResult) string {
	if envelope.Truncated {
		return "truncated"
	}
	switch classification.Coverage {
	case "not_collected", "truncated":
		return classification.Coverage
	}
	if classification.Classified && !classification.Complete {
		return "truncated"
	}
	return "full"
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

// isBuiltinReadOnlyTool reports whether a tool is on the explicit built-in
// read-only whitelist. MCP tool names are never classified as read-only: an
// unknown MCP tool may be destructive, so a fail_closed deployment must not
// allow it on the strength of its basename.
func isBuiltinReadOnlyTool(toolName string) bool {
	if isMCPToolIdentifier(toolName) {
		return false
	}
	return builtinReadOnlyTools[strings.ToLower(strings.TrimSpace(toolName))]
}

// normalizeMCPToolName converts product MCP identifiers to the canonical
// mcp:<server>/<tool> form used for grants. The raw product form is preserved
// by Backend when it records the decision; only matching uses the canonical
// identifier. Server fields may be a string or Claude Code's {name, source}
// object and may appear at the top level or inside event/preToolUse/ctx.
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
	return hasMCPKey(raw) || hasMCPKey(input)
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

func normalizeMCPToolName(raw map[string]any, input map[string]any, toolName string) string {
	if server, tool, ok := splitMCPToolName(toolName); ok {
		return "mcp:" + server + "/" + tool
	}
	server := extractMCPServer(raw)
	if server == "" && input != nil {
		server = extractMCPServer(input)
	}
	if server == "" {
		if hasMCPSourceMarker(raw, input, toolName) {
			// 有 MCP 来源标志但缺 Server 身份：保持 unknown，不能去掉来源
			// 冒充原生 Read，否则会落回原生只读白名单。
			tool := firstNonEmptyString(raw["mcp_tool"], input["mcp_tool"])
			if tool == "" {
				tool = toolName
			}
			return "mcp:unknown/" + tool
		}
		return toolName
	}
	tool := firstNonEmptyString(raw["mcp_tool"], input["mcp_tool"])
	if tool == "" {
		tool = toolName
	}
	if s, t, ok := splitMCPToolName(tool); ok {
		return "mcp:" + s + "/" + t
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
	if call, ok := raw["toolCall"].(map[string]any); ok {
		input := firstMap(call["args"])
		if input == nil {
			input = map[string]any{}
		}
		return strings.TrimSpace(stringValue(call["name"])), input
	}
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
// are never included. data_classes are DLP labels derived from the tool input's
// textual values (command, path, URL, parameter values) with path-name and
// parameter-key markers as supplementary hints; only the labels are sent, never
// the values. They participate in grant scope matching and Backend's
// sensitive-data policy.
type toolResource struct {
	Paths []string `json:"paths,omitempty"`
	Hosts []string `json:"hosts,omitempty"`
	// PathStyle/PathResolution 是端点侧路径证据：Backend 只对 resolved 且
	// 形式合法的绝对路径做目录边界匹配，不用它自己的宿主 OS 解释远端路径。
	PathStyle      string   `json:"path_style,omitempty"`
	PathResolution string   `json:"path_resolution,omitempty"`
	DataClasses    []string `json:"data_classes,omitempty"`
	// DataClassesCoverage 表示本次分类覆盖了多少输入：full 或 truncated。
	// 截断时绝不声称已检查全部内容。
	DataClassesCoverage string `json:"data_classes_coverage,omitempty"`
}

// toolResourceJSON builds resource_json and reports whether sensitive-data
// classification ran and whether it inspected every text value.
func toolResourceJSON(input map[string]any, detectors runtime.DetectorSet) (string, toolDataClassResult) {
	classification := classifyToolDataClasses(input, detectors)
	return marshalToolResource(input, classification, envelopeCoverage(Envelope{}, classification), ""), classification
}

// marshalToolResource serializes the identifier-only resource_json. coverage is
// "full" or "truncated"; a truncated classification is never reported as full.
func marshalToolResource(input map[string]any, classification toolDataClassResult, coverage, cwd string) string {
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
	if coverage != "" && coverage != "full" {
		resource.DataClassesCoverage = coverage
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
