package behavior

import (
	"encoding/json"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// 单会话标签上限：只保留有界标签，防止高基数 tool/host 撑大基线与 API。
const (
	maxToolTagsPerSession = 24
	maxHostTagsPerSession = 24
	maxTagLength          = 128
	maxRoleLength         = 64
)

// Event 是行为特征提取所需的单条已脱敏事件投影。只读取 normalized_fields
// 与原生事件名，不读取 native_payload 正文。
type Event struct {
	NativeEventName string
	Normalized      []byte
	ObservedAt      time.Time
}

// SessionSample 是一个待聚合的会话及其事件。Role 为空串表示未知角色。
// EventsTruncated 表示事件读取达到单会话上限，样本不是完整会话。
type SessionSample struct {
	OrganizationID  string
	EndpointID      string
	AgentProduct    string
	SessionID       string
	StartedAt       time.Time
	LastEventAt     time.Time
	Events          []Event
	EventsTruncated bool
}

// Features 是单会话的确定性行为特征。所有字段都是计数、数值或短标签，
// 不包含正文、完整路径或命令原文，可安全持久化和展示。
type Features struct {
	ToolCounts      map[string]int `json:"tool_counts,omitempty"`
	Hosts           []string       `json:"hosts,omitempty"`
	PathCategories  map[string]int `json:"path_categories,omitempty"`
	SensitiveReads  int            `json:"sensitive_reads"`
	Egress          int            `json:"egress"`
	TokenRateApprox float64        `json:"token_rate_approx"`
	DurationSeconds float64        `json:"duration_seconds"`
	EventCount      int            `json:"event_count"`
	Role            string         `json:"role,omitempty"`
	TagsTruncated   bool           `json:"tags_truncated,omitempty"`
	// Truncated 表示会话事件读取达到上限，特征不是完整会话；signal 必须
	// 显式暴露该覆盖缺口，不能当作完整样本。
	Truncated bool `json:"truncated,omitempty"`
}

var toolEventNames = map[string]struct{}{
	"pretooluse":           {},
	"posttooluse":          {},
	"posttoolusefailure":   {},
	"permissionrequest":    {},
	"tool.execute.before":  {},
	"tool.execute.after":   {},
	"tool/call":            {},
	"tool.call":            {},
	"tool/result":          {},
	"before_tool_call":     {},
	"pre_tool_call":        {},
	"post_tool_call":       {},
	"tools/pre-execute":    {},
	"tools/post-execute":   {},
	"beforeshellexecution": {},
	"beforemcpexecution":   {},
	"beforereadfile":       {},
	"beforetabfileread":    {},
	"aftershellexecution":  {},
	"aftermcpexecution":    {},
	"afterfileedit":        {},
	"aftertabfileedit":     {},
}

// pathCategoryRules 顺序敏感：越具体的类别越靠前。写入基线的只有类别标签，
// 不保存命中的完整路径。
var pathCategoryRules = []struct {
	category   string
	substrings []string
}{
	{"ssh", []string{"/.ssh/", "id_rsa", "id_ed25519", "known_hosts", "authorized_keys"}},
	{"aws", []string{"/.aws/", "aws/credentials", ".aws/config"}},
	{"gcp", []string{"application_default_credentials", "/.config/gcloud/"}},
	{"azure", []string{"/.azure/", "azure/accessTokens"}},
	{"keychain", []string{"keychain", "login.keychain", "/library/keychains/"}},
	{"cloud_metadata", []string{"169.254.169.254", "metadata.google.internal"}},
	{"env_file", []string{"/.env", ".env.local", ".env.production"}},
	{"secret_store", []string{".netrc", ".pgpass", ".npmrc", "vault", "secrets/"}},
}

var egressCommandTokens = []string{"curl", "wget", "nc ", "ncat", "socat", "scp", "rsync", "ssh ", "dig ", "nslookup"}

// ExtractFeatures 从会话事件中提取确定性特征。无法观察的字段按缺失处理，
// 不推断为安全；解析失败的事件只计事件数，不贡献标签。
func ExtractFeatures(sample SessionSample) Features {
	features := Features{
		ToolCounts:     map[string]int{},
		PathCategories: map[string]int{},
		EventCount:     len(sample.Events),
		Truncated:      sample.EventsTruncated,
	}
	hosts := map[string]struct{}{}
	approxTokens := 0.0
	for _, event := range sample.Events {
		fields := map[string]any{}
		if len(event.Normalized) > 0 {
			if err := json.Unmarshal(event.Normalized, &fields); err != nil {
				fields = map[string]any{}
			}
		}
		name := strings.ToLower(strings.TrimSpace(event.NativeEventName))
		toolName := extractToolName(name, fields)
		if toolName != "" {
			features.ToolCounts[toolName]++
		}
		if role := extractRole(fields); role != "" && features.Role == "" {
			features.Role = role
		}
		command, path, rawURL := toolInput(fields)
		if host := hostOf(rawURL); host != "" {
			hosts[host] = struct{}{}
		}
		for _, candidate := range stringValues(fields["host"], fields["hosts"], fields["target_host"]) {
			if host := hostOf(candidate); host != "" {
				hosts[host] = struct{}{}
			}
		}
		if category := pathCategory(path); category != "" {
			features.PathCategories[category]++
			features.SensitiveReads++
		} else if category := pathCategory(command); category != "" {
			features.PathCategories[category]++
			features.SensitiveReads++
		}
		if isEgress(name, fields, rawURL, command) {
			features.Egress++
		}
		approxTokens += approximateTokens(fields, command)
	}
	features.Hosts = boundedSet(hosts, maxHostTagsPerSession, &features.TagsTruncated)
	features.ToolCounts = boundedCounts(features.ToolCounts, maxToolTagsPerSession, &features.TagsTruncated)
	features.DurationSeconds = sessionDuration(sample)
	if features.DurationSeconds > 0 {
		features.TokenRateApprox = round3(approxTokens / features.DurationSeconds)
	}
	return features
}

// sessionDuration 使用会话墙钟跨度；缺失或异常时退回事件跨度，最短 1 秒，
// 避免除零和无限速率。
func sessionDuration(sample SessionSample) float64 {
	duration := sample.LastEventAt.Sub(sample.StartedAt).Seconds()
	if duration < 1 && len(sample.Events) > 1 {
		first := sample.Events[0].ObservedAt
		last := sample.Events[len(sample.Events)-1].ObservedAt
		for _, event := range sample.Events[1:] {
			if event.ObservedAt.Before(first) {
				first = event.ObservedAt
			}
			if event.ObservedAt.After(last) {
				last = event.ObservedAt
			}
		}
		duration = last.Sub(first).Seconds()
	}
	if duration < 1 {
		return 1
	}
	return round3(duration)
}

func extractToolName(eventName string, fields map[string]any) string {
	if _, ok := toolEventNames[eventName]; !ok {
		return ""
	}
	name := bounded(stringValue(fields["tool_name"]), maxTagLength)
	if name == "" {
		name = bounded(stringValue(fields["tool"]), maxTagLength)
	}
	return name
}

func extractRole(fields map[string]any) string {
	for _, key := range []string{"agent_role", "role", "subagent_role"} {
		if role := bounded(stringValue(fields[key]), maxRoleLength); role != "" {
			return strings.ToLower(role)
		}
	}
	return ""
}

func toolInput(fields map[string]any) (command, path, rawURL string) {
	input, ok := fields["tool_input"].(map[string]any)
	if !ok {
		return "", "", ""
	}
	path = firstString(input, "file_path", "path", "notebook_path", "target_file", "file")
	rawURL = firstString(input, "url")
	command = stringValue(input["command"])
	return command, path, rawURL
}

func pathCategory(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	lower := strings.ToLower(text)
	for _, rule := range pathCategoryRules {
		for _, needle := range rule.substrings {
			if strings.Contains(lower, needle) {
				return rule.category
			}
		}
	}
	return ""
}

func isEgress(eventName string, fields map[string]any, rawURL, command string) bool {
	if rawURL != "" && hostOf(rawURL) != "" {
		return true
	}
	if direction := strings.ToLower(stringValue(fields["direction"])); direction == "egress" || direction == "outbound" {
		return true
	}
	if strings.Contains(eventName, "network") || strings.Contains(eventName, "http") {
		return true
	}
	lower := " " + strings.ToLower(command) + " "
	for _, token := range egressCommandTokens {
		if strings.Contains(lower, " "+token) || strings.Contains(lower, token+" ") {
			return true
		}
	}
	return false
}

// approximateTokens 是粗糙的 token 预算近似（ASCII 约 4 字符/token，CJK 约
// 2 字符/token）；只用于速率比较，不声称等于供应商 tokenizer 结果。
func approximateTokens(fields map[string]any, command string) float64 {
	total := 0.0
	for _, key := range []string{"prompt", "prompt_text"} {
		if text, ok := fields[key].(string); ok {
			total += float64(utf8.RuneCountInString(text))
		}
	}
	// 只有在没有提示正文时才使用 prompt_chars，避免同一内容被计算两次。
	if total == 0 {
		if chars, ok := numericValue(fields["prompt_chars"]); ok && chars > 0 {
			total += chars
		}
	}
	total += float64(utf8.RuneCountInString(command))
	if input, ok := fields["tool_input"].(map[string]any); ok {
		for _, key := range []string{"content", "new_string", "old_string"} {
			if text, ok := input[key].(string); ok {
				total += float64(utf8.RuneCountInString(text))
			}
		}
	}
	return total / 4
}

func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidates := []string{raw}
	if !strings.Contains(raw, "://") {
		candidates = append(candidates, "//"+raw)
	}
	for _, candidate := range candidates {
		parsed, err := url.Parse(candidate)
		if err != nil || parsed.Host == "" {
			continue
		}
		if host := normalizeHost(parsed.Host); host != "" {
			return host
		}
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return normalizeHost(host)
	}
	return normalizeHost(raw)
}

func normalizeHost(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	raw = strings.Trim(raw, "[]")
	raw = strings.TrimSuffix(raw, ".")
	if raw == "" || strings.ContainsAny(raw, " /\\") {
		return ""
	}
	if len(raw) > maxTagLength {
		raw = raw[:maxTagLength]
	}
	return raw
}

func bounded(text string, limit int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if utf8.RuneCountInString(text) > limit {
		runes := []rune(text)
		text = string(runes[:limit])
	}
	return text
}

func boundedSet(values map[string]struct{}, limit int, truncated *bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	if len(out) > limit {
		*truncated = true
		out = out[:limit]
	}
	return out
}

func boundedCounts(values map[string]int, limit int, truncated *bool) map[string]int {
	if len(values) <= limit {
		return values
	}
	type pair struct {
		key   string
		count int
	}
	pairs := make([]pair, 0, len(values))
	for key, count := range values {
		pairs = append(pairs, pair{key, count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count != pairs[j].count {
			return pairs[i].count > pairs[j].count
		}
		return pairs[i].key < pairs[j].key
	})
	out := make(map[string]int, limit)
	for _, item := range pairs[:limit] {
		out[item.key] = item.count
	}
	*truncated = true
	return out
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func stringValues(values ...any) []string {
	var out []string
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			out = append(out, typed)
		case []any:
			for _, item := range typed {
				if text, ok := item.(string); ok {
					out = append(out, text)
				}
			}
		}
	}
	return out
}

func firstString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := stringValue(values[key]); text != "" {
			return text
		}
	}
	return ""
}

func numericValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func round3(value float64) float64 {
	return float64(int64(value*1000+0.5)) / 1000
}
