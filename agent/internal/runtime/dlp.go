// Package runtime 的端点 DLP：只检查 Hook/Mods 实际暴露的字段，检测凭证、隐私数据
// 与自定义模式；命中后在事件离开端点前不可逆脱敏，并记录分类、字段与覆盖状态。
// 无法观察的字段显式标记 not_observed/unknown，绝不当作已检查。
package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// CoverageState 表示字段的观察/检查状态。
type CoverageState string

const (
	CoverageObserved     CoverageState = "observed"
	CoverageNotObserved  CoverageState = "not_observed"
	CoverageNotCollected CoverageState = "not_collected"
	CoverageUnknown      CoverageState = "unknown"
	// CoverageTruncated 表示字段已观察但按上限截断；调用方不得把截断内容
	// 当作完整正文，下游投影需要显式处理缺口。
	CoverageTruncated CoverageState = "truncated"
)

// FieldCoverage 记录单个字段的覆盖状态与原因。
type FieldCoverage struct {
	Path   string        `json:"field_path"`
	State  CoverageState `json:"state"`
	Reason string        `json:"reason,omitempty"`
}

// Detection 是某字段命中的一类数据。
type Detection struct {
	Category string `json:"category"`
	Field    string `json:"field"`
	Count    int    `json:"count"`
	// Original 是首个命中的原文样本（最多 512 字节）；仅当策略启用
	// captureOriginal 时填充，供有权限的控制台用户查看“脱敏前”内容。
	Original string `json:"original,omitempty"`
	// Truncated 表示 Original 因长度上限被截断。
	Truncated bool `json:"truncated,omitempty"`
}

// DLPResult 是脱敏后的字段、覆盖状态与检测摘要。
type DLPResult struct {
	Fields     map[string]any
	Coverage   []FieldCoverage
	Detections []Detection
	// Matches 用于策略匹配：键为分类，以及 "字段路径\x00分类"。
	Matches map[string]bool
}

// KnownFieldNames 是 Claude Code Hook/Mods 适配器实际会暴露的字段；未出现的字段
// 会显式标记 not_observed，而不是静默视为已检查。只列出 normalize 确实会产生的
// 字段，避免出现永远 not_observed 的伪覆盖项。其他产品使用 KnownFieldNamesFor。
var KnownFieldNames = []string{
	"prompt", "prompt_id", "tool_name", "tool_input", "tool_response",
	"tool_use_id", "cwd", "scratchpad_dir", "permission_mode", "effort",
	"effort_level", "agent_id", "agent_type", "duration_ms", "mcp_server",
	"error", "is_interrupt", "last_assistant_message", "reason",
	"from_model", "to_model", "task_id", "task_subject", "task_description",
	"permission_suggestions", "action", "content",
	"text_delta", "text_delta_truncated", "message_id", "message_index", "final",
}

// codexKnownFieldNames 是 Codex adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/codex-adapter-hooks.md §4.3。session_id、
// hook_event_name、transcript_path、agent_transcript_path 映射为原生 ID/事件名
// 或只作路径证据，不进入字段表。
var codexKnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "tool_input", "tool_response",
	"cwd", "model", "permission_mode", "turn_id", "source", "reason",
	"trigger", "agent_id", "agent_type", "stop_hook_active",
	"last_assistant_message",
}

// cursorKnownFieldNames 是 Cursor adapter normalize 实际会产生的字段，契约见
// docs/architecture/cursor-adapter-hooks.md §4.4（唯一来源，51 项）。conversation_id/
// session_id/hook_event_name/tool_use_id/tool_call_id/subagent_id 映射为原生 ID 或
// 事件名；cursor_version 映射 ProductVersion；transcript_path/agent_transcript_path/
// user_email 只作路径证据或不采集，均不进入字段表。
var cursorKnownFieldNames = []string{
	"agent_message", "attachments", "command", "composer_mode", "content",
	"context_tokens", "context_usage_percent", "context_window_size", "cwd",
	"description", "duration", "duration_ms", "edits", "error_message",
	"failure_type", "file_path", "final_status", "generation_id", "git_branch",
	"is_background_agent", "is_first_compaction", "is_interrupt",
	"is_parallel_worker", "loop_count", "mcp_server_name", "mcp_server_url",
	"message_count", "messages_to_compact", "model", "model_id", "model_params",
	"modified_files", "output", "parent_conversation_id", "prompt", "reason",
	"result_json", "sandbox", "status", "subagent_model", "subagent_type",
	"summary", "task", "text", "tool_call_count", "tool_input", "tool_name",
	"tool_output", "trigger", "url", "workspace_roots",
}

// kilocodeKnownFieldNames 是 Kilo Code adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/kilocode-adapter-hooks.md §6.1。session_id、event、
// call_id、tool 映射为原生 ID/事件名，不作为普通字段重复上报。
var kilocodeKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
	"cwd", "error", "permission_type", "permission_patterns", "permission_reply",
	"bus_event", "status", "file_path", "command", "arguments", "attachments",
	"agent", "model", "message_id", "plugin_version", "surface",
}

// openclawKnownFieldNames 是 OpenClaw adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/openclaw-adapter-hooks.md §4。sessionId、runId、
// toolCallId 等映射为原生 ID 或进入字段表；sessionFile/transcript 路径只作
// 证据，不读取，也不进入字段表。
var openclawKnownFieldNames = []string{
	"session_key", "agent_id", "run_id", "tool_name", "tool_call_id",
	"tool_input", "tool_result", "tool_status", "tool_denied_reason",
	"prompt", "system_prompt", "history", "messages", "content",
	"from", "to", "channel_id", "account_id", "sender_id", "sender_is_owner",
	"success", "error", "duration_ms", "reason", "message_count", "message_id",
	"model", "provider", "usage", "workspace_dir", "trigger", "sandboxed",
	"output", "child_session_key", "target_session_key", "target_kind", "outcome",
	"tokens_before", "tokens_after", "compacted_count", "transcript_archived",
}

// qoderKnownFieldNames 是 Qoder adapter normalize 实际会产生的字段，契约见
// docs/architecture/qoder-adapter-hooks.md §4.3。两个产品 ID 共用字段集。
var qoderKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
	"mcp_context", "mcp_server_name", "original_request_name", "permission_suggestions",
	"error", "error_type", "error_details", "is_interrupt", "reason",
	"stop_hook_active", "last_assistant_message",
	"source", "file_path", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "title", "details",
	"action", "content", "mode", "url", "elicitation_id", "requested_schema",
	"agent_id", "agent_type", "cwd", "model", "permission_mode",
}

// workbuddyKnownFieldNames 是 WorkBuddy adapter normalize 实际会产生的字段，
// 与 agent/internal/adapter/workbuddy/hook.go 的 KnownFieldNames 逐项、逐序一致
// （契约见 docs/architecture/workbuddy-adapter-hooks.md）。session_id、
// hook_event_name、transcript_path 映射为原生 ID/事件名或只作路径证据，
// 不进入字段表；runtime 不导入 adapter 包，此处为复制维护，一致性由测试固定。
var workbuddyKnownFieldNames = []string{
	"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
	"cwd", "permission_mode", "generation_id", "model", "client", "version",
	"source", "reason", "trigger", "custom_instructions", "compact_summary",
	"notification_type", "message", "agent_id", "agent_type",
	"stop_hook_active", "last_assistant_message",
}

// hermesKnownFieldNames 是 Hermes shell hook 载荷实际会暴露的字段。
var hermesKnownFieldNames = []string{
	"prompt", "response", "tool_name", "tool_input", "tool_result",
	"command", "task_id", "turn_id", "tool_call_id", "api_request_id",
	"model", "platform", "sender_id", "parent_session_id",
	"child_session_id", "child_role", "child_goal", "child_summary",
	"child_status", "duration_ms", "status", "error_type",
	"error_message", "completed", "failed", "interrupted",
	"turn_exit_reason", "coding", "attempt", "final_response",
	"changed_paths", "cwd",
}

// clineKnownFieldNames 是 Cline adapter normalize 实际会产生的字段，
// 契约见 docs/architecture/cline-adapter-hooks.md §4.3。hookName、taskId、
// userId 映射为原生事件名/会话 ID 或身份证据，attachments 当前恒为空，
// 都不进入字段表。
var clineKnownFieldNames = []string{
	"prompt", "tool_name", "tool_input", "tool_response", "success",
	"execution_time_ms", "workspace_roots", "cline_version",
	"model_provider", "model_slug", "task_ulid", "initial_task",
	"completion_status", "task_result", "event_timestamp",
}

// deepseekHarnessKnownFieldNames 是 DeepSeek Harness adapter normalize 实际会
// 产生的字段，契约见 docs/architecture/deepseek-harness-adapter-hooks.md §4。
// session_id、agent_id、callId 映射为原生 ID；event/seq/time 只作信封证据，
// 都不进入字段表。
var deepseekHarnessKnownFieldNames = []string{
	"profile", "harness_home", "cwd", "turn", "step", "reason",
	"runtime_id", "source_seq", "native_seq", "native_time",
	"source", "status", "lifecycle_incomplete", "start_observed",
	"ambiguous_live_agents",
	"message_id", "prompt", "source_kind", "output", "content_types",
	"model", "provider", "usage", "interrupted",
	"tool_name", "tool_call_id", "tool_input", "tool_result", "tool_status",
	"error", "message_count", "payload_truncated",
	"action", "would_action", "rule_id",
}

// KnownFieldNamesFor 返回产品 adapter 实际会暴露的字段清单（副本）。
// 未知产品返回 nil：无法确认该产品的字段集合时，不生成 observed/not_observed
// 覆盖声明，避免把未检查的字段伪装成已检查。
func KnownFieldNamesFor(product string) []string {
	switch product {
	case "claude-code":
		return append([]string(nil), KnownFieldNames...)
	case "codex":
		return append([]string(nil), codexKnownFieldNames...)
	case "cursor":
		return append([]string(nil), cursorKnownFieldNames...)
	case "kilocode":
		return append([]string(nil), kilocodeKnownFieldNames...)
	case "openclaw":
		return append([]string(nil), openclawKnownFieldNames...)
	case "qoder", "qoder-cn":
		return append([]string(nil), qoderKnownFieldNames...)
	case "workbuddy":
		return append([]string(nil), workbuddyKnownFieldNames...)
	case "hermes":
		return append([]string(nil), hermesKnownFieldNames...)
	case "cline":
		return append([]string(nil), clineKnownFieldNames...)
	case "deepseek-harness":
		return append([]string(nil), deepseekHarnessKnownFieldNames...)
	default:
		return nil
	}
}

// KnownDetectorCategories 返回内置检测分类清单（排序后的副本）。
// 平台策略可通过 spec.detectors 覆盖或新增分类，规则校验以编译后的
// DetectorSet.Categories() 为准。
func KnownDetectorCategories() []string {
	return DefaultDetectorSet().Categories()
}

// Metadata 汇总命中分类，作为受控元数据（normalized_fields._axivow_dlp）随
// 事件上报，供控制台“敏感数据事件”查询。applied 表示策略改写是否实际执行，
// 仅观察或仅脱敏上报时为 false。无命中返回 nil。
func (r DLPResult) Metadata(applied bool) map[string]any {
	if len(r.Detections) == 0 {
		return nil
	}
	cats := make([]string, 0, len(r.Detections))
	seen := make(map[string]bool, len(r.Detections))
	detections := make([]any, 0, len(r.Detections))
	for _, d := range r.Detections {
		if !seen[d.Category] {
			seen[d.Category] = true
			cats = append(cats, d.Category)
		}
		item := map[string]any{
			"category": d.Category,
			"field":    d.Field,
			"count":    d.Count,
		}
		if d.Original != "" {
			item["original"] = d.Original
		}
		if d.Truncated {
			item["truncated"] = true
		}
		detections = append(detections, item)
	}
	return map[string]any{
		"categories": cats,
		"detections": detections,
		"scrubbed":   true,
		"applied":    applied,
	}
}

// RedactionPlaceholder 生成不可逆脱敏占位符。
func RedactionPlaceholder(category string) string { return "[已脱敏:" + category + "]" }

type detector struct {
	category string
	re       *regexp.Regexp
	validate func(string) bool
	// context 用于需要检查匹配周边字符的规则（例如裸手机号不能出现在
	// UUID、版本号或哈希片段里）。start/end 是匹配在 source 中的字节区间。
	context func(match, source string, start, end int) bool
}

// dateLike rejects ISO/date-shaped candidates such as 2026-10-31. Without this
// guard the broad phone pattern classifies every timestamp date as pii.phone.
var dateLike = regexp.MustCompile(`^(?:19|20)\d{2}[-/.]\d{1,2}[-/.]\d{1,2}$`)

// maxCapturedOriginalBytes 限制单个命中原文样本的大小，避免事件体积失控。
const maxCapturedOriginalBytes = 512

// captureOriginalSample 截取命中原文样本；按 UTF-8 字符边界截断。
func captureOriginalSample(value string) (string, bool) {
	if len(value) <= maxCapturedOriginalBytes {
		return value, false
	}
	cut := maxCapturedOriginalBytes
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut], true
}

// assignmentValueOK 排除把环境变量引用或函数调用误当成口令赋值的情况。
func assignmentValueOK(match, _ string, _, _ int) bool {
	idx := strings.IndexAny(match, ":=")
	if idx < 0 {
		return true
	}
	value := strings.Trim(strings.TrimSpace(match[idx+1:]), `"'`)
	lower := strings.ToLower(value)
	for _, prefix := range []string{"process.env", "env.", "os.environ", "${", "$("} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	return !strings.ContainsAny(value, "()")
}

// phoneContextOK rejects bare digit runs that sit inside identifiers: UUID
// segments, version strings, hashes and URLs. Formatted numbers (with +, spaces,
// parentheses or hyphens) are handled by the shape validator instead.
func phoneContextOK(match, source string, start, end int) bool {
	formatted := strings.ContainsAny(match, "+()- ")
	checkPrev, checkNext := start > 0, end < len(source)
	var prev, next rune
	if checkPrev {
		prev, _ = utf8.DecodeLastRuneInString(source[:start])
	}
	if checkNext {
		next, _ = utf8.DecodeRuneInString(source[end:])
	}
	if formatted {
		// URL 路径、查询参数和版本后缀里的“带分隔符数字段”不是电话号码。
		for _, r := range []rune{prev, next} {
			if r == '/' || r == '?' || r == '&' || r == '=' || r == '%' || r == '#' || r == '_' || r == ':' || r == '-' {
				return false
			}
			if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				return false
			}
		}
		return true
	}
	if checkPrev && isIdentifierRune(prev) {
		return false
	}
	if checkNext && isIdentifierRune(next) {
		return false
	}
	return true
}

func isIdentifierRune(r rune) bool {
	return (r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		r == '.' || r == '_' || r == '-' || r == '/' || r == ':'
}

// identifierContextOK rejects matches embedded in UUIDs, hashes and version
// strings. Used by numeric rules such as credit-card detection where Luhn may
// accidentally succeed on a slice of an identifier.
func identifierContextOK(_ string, source string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(source[:start])
		if isIdentifierRune(r) {
			return false
		}
	}
	if end < len(source) {
		r, _ := utf8.DecodeRuneInString(source[end:])
		if isIdentifierRune(r) {
			return false
		}
	}
	return true
}

// looksLikePhone accepts candidates with at least 8 digits, rejecting long
// digit runs that are more likely identifiers (handled by Luhn/credit-card),
// dates, times, and bare 8-digit tokens.
func looksLikePhone(s string) bool {
	trimmed := strings.TrimSpace(s)
	if dateLike.MatchString(trimmed) {
		return false
	}
	digits := countDigits(trimmed)
	if digits < 8 || digits > 15 {
		return false
	}
	// 纯 8 位数字更可能是日期/编号；带区号或分隔符的电话仍会保留。
	if digits == 8 && !strings.ContainsAny(trimmed, "+() -") {
		return false
	}
	// 4-4-4 分组是银行卡的典型格式，不按电话处理。
	groups := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ' ' || r == '-' || r == '(' || r == ')'
	})
	if len(groups) >= 3 {
		allFour := true
		for _, group := range groups {
			if len(group) != 4 {
				allFour = false
				break
			}
		}
		if allFour {
			return false
		}
	}
	return true
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// luhn validates a credit-card candidate (digits only after stripping separators).
func luhn(s string) bool {
	var digits []int
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits = append(digits, int(r-'0'))
		}
	}
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// ScrubFields deep-copies fields, redacting every detected value in place and
// producing coverage for the Claude Code known field set. The input map is not
// mutated. 使用内置默认规则；运行时请使用 ScrubFieldsWith 传入平台策略的规则集。
func ScrubFields(fields map[string]any) DLPResult {
	return ScrubFieldsFor("claude-code", fields)
}

// ScrubFieldsFor 按产品已知字段集脱敏，使用内置默认规则集。
func ScrubFieldsFor(product string, fields map[string]any) DLPResult {
	return ScrubFieldsWithFor(DefaultDetectorSet(), product, fields)
}

// ScrubFieldsWith 按给定规则集脱敏 Claude Code 字段。规则集来自当前平台策略
// （Policy.DetectorSet），内置规则只是策略未声明分类时的兜底。
func ScrubFieldsWith(set DetectorSet, fields map[string]any) DLPResult {
	return ScrubFieldsWithFor(set, "claude-code", fields)
}

// ScrubFieldsWithFor 按给定规则集与产品已知字段集脱敏。规则集与字段集相互独立：
// 平台策略的新增 detector 对所有产品生效，覆盖声明仍只按该产品自己的字段集生成。
func ScrubFieldsWithFor(set DetectorSet, product string, fields map[string]any) DLPResult {
	return scrubFields(set, product, fields)
}

// scrubFields 是产品化脱敏实现：规则集与已知字段集相互独立，任一产品都不会
// 借用其他产品的字段覆盖声明。
func scrubFields(set DetectorSet, product string, fields map[string]any) DLPResult {
	detections := map[string]*Detection{}
	out := make(map[string]any, len(fields))
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = scrubValue(set, fields[k], k, detections)
	}

	result := DLPResult{Fields: out, Matches: map[string]bool{}}
	for _, name := range KnownFieldNamesFor(product) {
		if _, ok := fields[name]; ok {
			result.Coverage = append(result.Coverage, FieldCoverage{Path: name, State: CoverageObserved})
		} else {
			result.Coverage = append(result.Coverage, FieldCoverage{
				Path: name, State: CoverageNotObserved, Reason: "该事件不提供此字段",
			})
		}
	}
	for _, d := range detections {
		result.Detections = append(result.Detections, *d)
	}
	sort.Slice(result.Detections, func(i, j int) bool {
		if result.Detections[i].Field == result.Detections[j].Field {
			return result.Detections[i].Category < result.Detections[j].Category
		}
		return result.Detections[i].Field < result.Detections[j].Field
	})
	for _, d := range result.Detections {
		result.Matches[d.Category] = true
		result.Matches[d.Field+"\x00"+d.Category] = true
	}
	return result
}

func scrubValue(set DetectorSet, v any, path string, detections map[string]*Detection) any {
	switch t := v.(type) {
	case string:
		return scrubString(set, t, path, detections)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = scrubValue(set, val, path+"."+k, detections)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = scrubValue(set, val, path, detections)
		}
		return out
	case json.Number, float64, bool, nil:
		return v
	default:
		return v
	}
}

func scrubString(set DetectorSet, s, path string, detections map[string]*Detection) string {
	out := s
	// URL userinfo is a security signal in its own right (rt.egress.userinfo).
	// A PII detector may match the whole "user:pass@host" span; replacing that
	// span verbatim would also remove the "@", making the URL look like it had
	// no userinfo at all. Keep the structural "@" and host while the credential
	// itself stays redacted.
	for _, d := range set.detectors {
		matches := d.re.FindAllStringIndex(out, -1)
		if len(matches) == 0 {
			continue
		}
		userinfoEnd := -1
		if isURLField(path) {
			if end, ok := urlUserinfoEnd(out); ok {
				userinfoEnd = end
			}
		}
		var b strings.Builder
		last := 0
		for _, loc := range matches {
			b.WriteString(out[last:loc[0]])
			match := out[loc[0]:loc[1]]
			// 已脱敏占位符不再被后续宽泛规则二次改写，避免特定分类被覆盖成宽泛分类。
			if strings.Contains(match, "[已脱敏:") {
				b.WriteString(match)
				last = loc[1]
				continue
			}
			accepted := (d.validate == nil || d.validate(match)) &&
				(d.context == nil || d.context(match, out, loc[0], loc[1]))
			if !accepted {
				b.WriteString(match)
				last = loc[1]
				continue
			}
			key := path + "\x00" + d.category
			if detections[key] == nil {
				detections[key] = &Detection{Category: d.category, Field: path}
			}
			det := detections[key]
			det.Count++
			if set.captureOriginal && det.Original == "" {
				det.Original, det.Truncated = captureOriginalSample(match)
			}
			placeholder := RedactionPlaceholder(d.category)
			if userinfoEnd >= 0 && loc[1] > userinfoEnd {
				// The match consumed the "@" (and possibly part of the host).
				// Re-append the unmasked suffix beginning with "@" so the URL
				// still parses as userinfo-bearing for the runtime rulepack.
				// The regular [已脱敏:...] placeholder contains brackets and a
				// colon, which net/url rejects in userinfo; use a URL-safe token.
				b.WriteString(urlRedactedToken)
				b.WriteString(out[userinfoEnd:])
				last = len(out)
				break
			}
			b.WriteString(placeholder)
			last = loc[1]
		}
		b.WriteString(out[last:])
		out = b.String()
	}
	return out
}

// urlRedactedToken replaces URL userinfo. It must stay URL-safe: brackets and
// colons make net/url reject the whole userinfo, which would hide the fact that
// the URL carried credentials.
const urlRedactedToken = "redacted"

// isURLField reports whether a hook field is a URL. Only tool_input.url-like
// paths get structural URL redaction; arbitrary text keeps whole-match masking.
func isURLField(path string) bool {
	return path == "url" || strings.HasSuffix(path, ".url")
}

// urlUserinfoEnd returns the index of the "@" separating URL userinfo from the
// host, when the string is a parseable URL carrying userinfo.
func urlUserinfoEnd(s string) (int, bool) {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return 0, false
	}
	start := strings.Index(s, "://")
	if start < 0 {
		return 0, false
	}
	authStart := start + 3
	at := strings.IndexByte(s[authStart:], '@')
	if at < 0 {
		return 0, false
	}
	return authStart + at, true
}

// ScrubJSON parses raw JSON, scrubs its string values, and returns the
// re-encoded JSON. Unknown fields are preserved. On parse failure the input is
// dropped (nil) so unparsed payloads cannot leak secrets.
func ScrubJSON(raw []byte) ([]byte, map[string]*Detection, bool) {
	return ScrubJSONWith(DefaultDetectorSet(), raw)
}

// ScrubJSONWith 与 ScrubJSON 相同，但使用给定规则集。
func ScrubJSONWith(set DetectorSet, raw []byte) ([]byte, map[string]*Detection, bool) {
	if len(raw) == 0 {
		return nil, nil, true
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, nil, false
	}
	detections := map[string]*Detection{}
	scrubbed := scrubValue(set, v, "native_payload", detections)
	out, err := json.Marshal(scrubbed)
	if err != nil {
		return nil, nil, false
	}
	return out, detections, true
}

// TransformHash is a stable hash of a transformed value, recorded instead of
// the transformed content itself.
func TransformHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
