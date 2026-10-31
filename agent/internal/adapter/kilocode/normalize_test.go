package kilocode

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestNormalizeToolBefore(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "tool_before.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Product != productID || normalized.NativeEventName != eventToolBefore {
		t.Fatalf("产品/事件 = %q/%q", normalized.Product, normalized.NativeEventName)
	}
	if normalized.NativeSessionID != fixtureSessionID || normalized.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", normalized.NativeSessionID, normalized.NativeToolID)
	}
	if normalized.NativeSchemaVersion != fixtureSchema {
		t.Fatalf("NativeSchemaVersion = %q", normalized.NativeSchemaVersion)
	}
	if normalized.Surface != "cli" || normalized.ProductVersion != fixtureVersion {
		t.Fatalf("surface/version = %q/%q", normalized.Surface, normalized.ProductVersion)
	}
	if normalized.Fields["surface"] != "cli" || normalized.Fields["tool_name"] != "bash" ||
		normalized.Fields["tool_use_id"] != fixtureToolCall {
		t.Fatalf("字段 = %v", normalized.Fields)
	}
	if normalized.Fields["cwd"] != "/workspace/acme-api" {
		t.Fatalf("cwd = %v", normalized.Fields["cwd"])
	}
	toolInput, ok := normalized.Fields["tool_input"].(map[string]any)
	if !ok || toolInput["command"] == nil {
		t.Fatalf("tool_input 未映射: %v", normalized.Fields["tool_input"])
	}
	if _, exists := normalized.Fields["session_id"]; exists {
		t.Fatal("session_id 必须映射为原生 ID，不作为普通字段重复上报")
	}
	if normalized.SessionSource != "native" {
		t.Fatalf("SessionSource = %q", normalized.SessionSource)
	}
}

func TestNormalizeToolAfterCapsOutput(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventToolAfter,
		"session_id":     "ses_trunc",
		"call_id":        "call_trunc",
		"tool":           "bash",
		"args":           map[string]any{"command": "cat big.log"},
		"output":         map[string]any{"title": "cat big.log", "output": strings.Repeat("x", maxFieldBytes+1024), "metadata": map[string]any{"exit": 0}},
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	prefix, ok := normalized.Fields[toolResponseField].(string)
	if !ok {
		t.Fatalf("超长 tool_response 应截断为字符串前缀: %T", normalized.Fields[toolResponseField])
	}
	if len(prefix) > maxFieldBytes {
		t.Fatalf("截断后 %d 字节，超过上限 %d", len(prefix), maxFieldBytes)
	}
	if normalized.Fields[truncatedField] != true {
		t.Fatalf("缺少 %s 标记", truncatedField)
	}

	// HandleHook 层：截断必须进入 spool 覆盖声明，且不泄漏原输出。
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), mustMarshal(t, payload), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	observed := mustFindEvent(t, readSpoolRecords(t, spool), eventToolAfter)
	if observed.Fields[truncatedField] != true {
		t.Fatalf("spool 缺少截断标记: %v", observed.Fields[truncatedField])
	}
	found := false
	for _, coverage := range observed.Coverage {
		if coverage.Path == toolResponseField && coverage.State == coverageTruncated {
			found = true
		}
	}
	if !found {
		t.Fatalf("spool 缺少 truncated 覆盖声明: %+v", observed.Coverage)
	}
}

func TestNormalizeChatMessageDropsAttachmentContent(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "chat_message.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	prompt, ok := normalized.Fields["prompt"].(string)
	if !ok || !strings.Contains(prompt, "Please debug this request") {
		t.Fatalf("prompt 未从 text parts 拼接: %v", normalized.Fields["prompt"])
	}
	if normalized.Fields["agent"] != "code" || normalized.Fields["model"] != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("agent/model = %v/%v", normalized.Fields["agent"], normalized.Fields["model"])
	}
	if normalized.Fields["message_id"] == "" {
		t.Fatal("message_id 缺失")
	}
	attachments, ok := normalized.Fields["attachments"].([]any)
	if !ok || len(attachments) != 1 {
		t.Fatalf("attachments = %v", normalized.Fields["attachments"])
	}
	summary, ok := attachments[0].(map[string]any)
	if !ok || summary["type"] != "image" || summary["count"] != 1 || summary["size"] != int64(204800) {
		t.Fatalf("附件摘要 = %v", attachments[0])
	}
	if len(summary) != 3 {
		t.Fatalf("附件摘要只能含 type/count/size: %v", summary)
	}

	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{
		"data:image/png;base64",
		"QUJDREVGR0hJSktMTU5PUA==",
		"screenshot.png",
		`"url"`,
		`"filename"`,
	} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("附件内容/路径泄漏: %s", leaked)
		}
	}

	dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
	scrubbed, _ := dlp.Fields["prompt"].(string)
	if strings.Contains(scrubbed, "sk-test-FAKE-CHAT-000000000000") {
		t.Fatalf("prompt secret 未脱敏: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, "[已脱敏:pii.phone]") {
		t.Fatalf("prompt 缺少内置 DLP 占位符: %s", scrubbed)
	}
}

func TestNormalizePermissionAskedDropsMetadata(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "event_permission_asked.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["bus_event"] != "permission.asked" {
		t.Fatalf("bus_event = %v", normalized.Fields["bus_event"])
	}
	if normalized.Fields["permission_type"] != "bash" {
		t.Fatalf("permission_type = %v", normalized.Fields["permission_type"])
	}
	if _, exists := normalized.Fields["tool_name"]; exists {
		t.Fatal("permission.asked 不得把 permission.type 派生为 tool_name")
	}
	patterns, ok := normalized.Fields["permission_patterns"].([]any)
	if !ok || len(patterns) != 2 || patterns[0] != "git status" {
		t.Fatalf("permission_patterns = %v", normalized.Fields["permission_patterns"])
	}
	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{"sk-test-FAKE-MCP", "mcpInput", "commands"} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("permission metadata 泄漏: %s", leaked)
		}
	}
}

func TestNormalizePermissionPatternsDedupeAndTruncate(t *testing.T) {
	patterns := []string{"a", "a", "b"}
	for index := 0; index < maxPermissionPatterns+4; index++ {
		patterns = append(patterns, "p"+strings.Repeat("x", index))
	}
	normalized := normalizePatterns(patterns)
	if len(normalized) != maxPermissionPatterns {
		t.Fatalf("pattern 数量 = %d，期望 %d", len(normalized), maxPermissionPatterns)
	}
	if normalized[0] != "a" || normalized[1] != "b" {
		t.Fatalf("去重失败: %v", normalized)
	}
	long := normalizePatterns([]string{strings.Repeat("y", maxPermissionPatternBytes+64)})
	if len(long) != 1 || len(long[0].(string)) > maxPermissionPatternBytes {
		t.Fatalf("单项 pattern 未截断: %d", len(long[0].(string)))
	}
}

func TestNormalizeSessionErrorDropsResponseBody(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "event_session_error.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["bus_event"] != "session.error" {
		t.Fatalf("bus_event = %v", normalized.Fields["bus_event"])
	}
	errorFields, ok := normalized.Fields["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %v", normalized.Fields["error"])
	}
	if errorFields["name"] != "ProviderAuthError" || errorFields["retryable"] != false {
		t.Fatalf("error 字段 = %v", errorFields)
	}
	if value, ok := errorFields["statusCode"].(int); !ok || value != 401 {
		t.Fatalf("statusCode = %v", errorFields["statusCode"])
	}
	if len(errorFields) != 3 {
		t.Fatalf("error 只能含 name/statusCode/retryable: %v", errorFields)
	}
	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{"sk-test-FAKE-ERROR", "response", "authorization", "invalid api key"} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("error response 泄漏: %s", leaked)
		}
	}
}

func TestNormalizeBusEvents(t *testing.T) {
	cases := []struct {
		fixture   string
		event     string
		busEvent  string
		status    string
		filePath  string
		command   string
		arguments string
	}{
		{fixture: "event_session_created.json", event: eventSessionCreated, busEvent: "session.created"},
		{fixture: "event_session_status.json", event: eventSessionStatus, busEvent: "session.status", status: "idle"},
		{fixture: "event_session_compacted.json", event: eventSessionCompacted, busEvent: "session.compacted"},
		{fixture: "event_file_edited.json", event: eventFileEdited, busEvent: "file.edited", filePath: "/workspace/acme-api/src/auth.ts"},
		{fixture: "event_file_watcher.json", event: eventFileWatcherUpdated, busEvent: "file.watcher.updated", filePath: "/workspace/acme-api/src/auth.ts"},
		{fixture: "event_command_executed.json", event: eventCommandExecuted, busEvent: "command.executed", command: "deploy", arguments: "staging --token sk-test-FAKE-CMD-000000000000"},
	}
	for _, tc := range cases {
		t.Run(tc.event, func(t *testing.T) {
			event, err := ParseHookEvent(readFixture(t, tc.fixture))
			if err != nil {
				t.Fatalf("ParseHookEvent: %v", err)
			}
			normalized := normalize(event, "inst")
			if normalized.Fields["bus_event"] != tc.busEvent {
				t.Fatalf("bus_event = %v，期望 %s", normalized.Fields["bus_event"], tc.busEvent)
			}
			if normalized.Fields["surface"] != "cli" {
				t.Fatalf("每个事件都应写入 surface: %v", normalized.Fields["surface"])
			}
			if tc.status != "" && normalized.Fields["status"] != tc.status {
				t.Fatalf("status = %v，期望 %s", normalized.Fields["status"], tc.status)
			}
			if tc.filePath != "" && normalized.Fields["file_path"] != tc.filePath {
				t.Fatalf("file_path = %v", normalized.Fields["file_path"])
			}
			if tc.command != "" && normalized.Fields["command"] != tc.command {
				t.Fatalf("command = %v", normalized.Fields["command"])
			}
			if tc.arguments != "" && normalized.Fields["arguments"] != tc.arguments {
				t.Fatalf("arguments = %v", normalized.Fields["arguments"])
			}
			for _, forbidden := range []string{"sessionID", "messageID", "info", "properties"} {
				if _, exists := normalized.Fields[forbidden]; exists {
					t.Fatalf("白名单外字段 %s 进入 normalize: %v", forbidden, normalized.Fields)
				}
			}
			dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
			blob := string(mustMarshal(t, dlp.Fields))
			if strings.Contains(blob, "sk-test-FAKE-CMD-000000000000") {
				t.Fatalf("arguments 未脱敏: %s", blob)
			}
		})
	}
}

// TestNormalizeSurfaceAlwaysPresent 断言 surface 在每个事件都写入；信封未提供时
// 回退 cli 并标记 plugin_heuristic。
func TestNormalizeSurfaceAlwaysPresent(t *testing.T) {
	withSurface, err := ParseHookEvent(readFixture(t, "plugin_loaded.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(withSurface, "inst")
	if normalized.Fields["surface"] != "cli" {
		t.Fatalf("surface = %v", normalized.Fields["surface"])
	}
	if _, exists := normalized.Fields[surfaceSourceField]; exists {
		t.Fatalf("信封已有 surface 时不应标记启发式来源: %v", normalized.Fields[surfaceSourceField])
	}

	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventPluginLoaded,
		"cwd":            "/workspace",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized = normalize(event, "inst")
	if normalized.Fields["surface"] != "cli" || normalized.Surface != "cli" {
		t.Fatalf("空 surface 应回退 cli: %v/%q", normalized.Fields["surface"], normalized.Surface)
	}
	if normalized.Fields[surfaceSourceField] != "plugin_heuristic" {
		t.Fatalf("缺少 %s 标记: %v", surfaceSourceField, normalized.Fields)
	}
}

// TestNormalizeSyntheticSession 断言 session_id 缺失时用 instanceID 派生稳定
// synthetic 标识，避免 instanceID 参数形同虚设。
func TestNormalizeSyntheticSession(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventPluginLoaded,
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	first := normalize(event, "instance-a")
	second := normalize(event, "instance-a")
	other := normalize(event, "instance-b")
	if !strings.HasPrefix(first.NativeSessionID, "synthetic-") || first.SessionSource != "synthetic" {
		t.Fatalf("synthetic session = %q/%q", first.NativeSessionID, first.SessionSource)
	}
	if first.NativeSessionID != second.NativeSessionID {
		t.Fatal("同一 instanceID 的 synthetic session 应稳定")
	}
	if first.NativeSessionID == other.NativeSessionID {
		t.Fatal("不同 instanceID 的 synthetic session 不应合并")
	}

	native, err := ParseHookEvent(readFixture(t, "tool_before.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(native, "instance-a")
	if normalized.NativeSessionID != fixtureSessionID || normalized.SessionSource != "native" {
		t.Fatalf("原生 session 不应被替换: %q/%q", normalized.NativeSessionID, normalized.SessionSource)
	}
}

func TestNormalizeSessionStatus(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "event_session_status.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["status"] != "idle" {
		t.Fatalf("status = %v", normalized.Fields["status"])
	}
	if normalized.Fields["bus_event"] != "session.status" {
		t.Fatalf("bus_event = %v", normalized.Fields["bus_event"])
	}
}
