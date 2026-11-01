package cursor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// fixtureEvents 把契约 §2 的 21 个事件映射到 Task 1 夹具文件名。
var fixtureEvents = map[string]string{
	"session_start":          eventSessionStart,
	"session_end":            eventSessionEnd,
	"pre_tool_use":           eventPreToolUse,
	"post_tool_use":          eventPostToolUse,
	"post_tool_use_failure":  eventPostToolUseFailure,
	"subagent_start":         eventSubagentStart,
	"subagent_stop":          eventSubagentStop,
	"before_shell_execution": eventBeforeShellExecution,
	"after_shell_execution":  eventAfterShellExecution,
	"before_mcp_execution":   eventBeforeMCPExecution,
	"after_mcp_execution":    eventAfterMCPExecution,
	"before_read_file":       eventBeforeReadFile,
	"after_file_edit":        eventAfterFileEdit,
	"before_submit_prompt":   eventBeforeSubmitPrompt,
	"pre_compact":            eventPreCompact,
	"stop":                   eventStop,
	"after_agent_response":   eventAfterAgentResponse,
	"after_agent_thought":    eventAfterAgentThought,
	"before_tab_file_read":   eventBeforeTabFileRead,
	"after_tab_file_edit":    eventAfterTabFileEdit,
	"workspace_open":         eventWorkspaceOpen,
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hooks", name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

func loadFixture(t *testing.T, name string) HookEvent {
	t.Helper()
	e, err := parseHookEvent(readFixture(t, name))
	if err != nil {
		t.Fatalf("解析夹具 %s 失败: %v", name, err)
	}
	return e
}

func decodeUseNumber(t *testing.T, raw []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("解析 JSON 失败: %v (%s)", err, raw)
	}
}

func numberField(t *testing.T, fields map[string]any, key, want string) {
	t.Helper()
	n, ok := fields[key].(json.Number)
	if !ok {
		t.Fatalf("字段 %s = %#v (%T)，期望 json.Number", key, fields[key], fields[key])
	}
	if n.String() != want {
		t.Fatalf("字段 %s = %s，期望 %s", key, n, want)
	}
}

func knownFieldSet(t *testing.T) map[string]bool {
	t.Helper()
	known := runtime.KnownFieldNamesFor(productID)
	if len(known) == 0 {
		t.Fatal("KnownFieldNamesFor(cursor) 为空")
	}
	set := make(map[string]bool, len(known))
	for _, name := range known {
		if set[name] {
			t.Fatalf("KnownFieldNamesFor(cursor) 含重复字段 %q", name)
		}
		set[name] = true
	}
	return set
}

func assertFieldKeys(t *testing.T, fields map[string]any, want ...string) {
	t.Helper()
	wantSet := make(map[string]bool, len(want))
	for _, key := range want {
		wantSet[key] = true
	}
	var missing, extra []string
	for key := range wantSet {
		if _, ok := fields[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range fields {
		if !wantSet[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) != 0 || len(extra) != 0 {
		t.Fatalf("字段集不一致: 缺少 %v，多出 %v（实际 %v）", missing, extra, fields)
	}
}

func TestParseHookEventFixtures(t *testing.T) {
	for file, want := range fixtureEvents {
		t.Run(file, func(t *testing.T) {
			e, err := parseHookEvent(readFixture(t, file))
			if err != nil {
				t.Fatalf("解析失败: %v", err)
			}
			if e.HookEventName != want {
				t.Fatalf("hook_event_name = %q，期望 %q", e.HookEventName, want)
			}
			if len(e.Extra) != 0 {
				t.Fatalf("已知夹具不应产生未知字段: %v", e.Extra)
			}
		})
	}
}

func TestParseHookEventStripsUTF8BOM(t *testing.T) {
	data := append([]byte{0xEF, 0xBB, 0xBF}, readFixture(t, "session_start")...)
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("带 BOM 的输入应能解析: %v", err)
	}
	if e.HookEventName != eventSessionStart {
		t.Fatalf("hook_event_name = %q", e.HookEventName)
	}
}

func TestParseHookEventRejectsInvalidJSON(t *testing.T) {
	if _, err := parseHookEvent([]byte(`{"hook_event_name":`)); err == nil {
		t.Fatal("畸形 JSON 应返回错误")
	}
}

func TestParseHookEventPreservesUnknownTopLevelFields(t *testing.T) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(readFixture(t, "pre_tool_use"), &obj); err != nil {
		t.Fatalf("准备夹具失败: %v", err)
	}
	obj["future_field"] = json.RawMessage(`{"nested":true}`)
	obj["another_unknown"] = json.RawMessage(`"value"`)
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("编码夹具失败: %v", err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(e.Extra) != 2 {
		t.Fatalf("Extra = %v，期望保留 2 个未知字段", e.Extra)
	}
	var nested map[string]any
	decodeUseNumber(t, e.Extra["future_field"], &nested)
	if nested["nested"] != true {
		t.Fatalf("未知字段原值丢失: %v", nested)
	}
	if string(e.Extra["another_unknown"]) != `"value"` {
		t.Fatalf("未知字段原值丢失: %s", e.Extra["another_unknown"])
	}
	if e.HookEventName != eventPreToolUse || e.ToolName != "Shell" {
		t.Fatalf("未知字段影响了已知字段解析: %+v", e)
	}

	// 未知字段不得进入 Fields，也不能冒充覆盖项。
	fields := normalize(e).Fields
	if _, ok := fields["future_field"]; ok {
		t.Fatal("未知字段不应进入 Fields")
	}
	if _, ok := fields["another_unknown"]; ok {
		t.Fatal("未知字段不应进入 Fields")
	}
}

func TestSessionIdentityFallback(t *testing.T) {
	cases := []struct {
		name     string
		fixture  string
		mutate   func(*HookEvent)
		wantID   string
		wantKind string
	}{
		{"conversation-id-wins", "session_end", func(*HookEvent) {}, "3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f", "conversation_id"},
		{"session-id-fallback", "session_end", func(e *HookEvent) { e.ConversationID = "" }, "3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f", "session_id"},
		{"workspace-open-synthetic", "workspace_open", func(*HookEvent) {}, "", "synthetic"},
		{"no-evidence-synthetic", "workspace_open", func(e *HookEvent) { e.WorkspaceRoots = nil }, "", "synthetic"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := loadFixture(t, tc.fixture)
			tc.mutate(&e)
			id, kind := sessionIdentity(e)
			if kind != tc.wantKind {
				t.Fatalf("sessionIdentity source = %q，期望 %q", kind, tc.wantKind)
			}
			if tc.wantKind == "synthetic" {
				if !strings.HasPrefix(id, "cursor-synthetic-") {
					t.Fatalf("合成会话键 = %q，应带 cursor-synthetic- 前缀", id)
				}
				return
			}
			if id != tc.wantID {
				t.Fatalf("sessionIdentity id = %q，期望 %q", id, tc.wantID)
			}
		})
	}

	// 同一工作区的 workspaceOpen 必须得到稳定合成键，便于关联同一工作区的事件。
	a := loadFixture(t, "workspace_open")
	b := a
	firstID, _ := sessionIdentity(a)
	secondID, _ := sessionIdentity(b)
	if firstID != secondID {
		t.Fatalf("同一工作区的合成会话键不稳定: %q != %q", firstID, secondID)
	}
}

// nativeSessionID 只返回产品原生提供的会话标识；合成键不得冒充原生 ID。
func TestNativeSessionIDStaysEmptyWithoutProductSignal(t *testing.T) {
	if got := nativeSessionID(loadFixture(t, "workspace_open")); got != "" {
		t.Fatalf("workspaceOpen 的 NativeSessionID = %q，必须为空", got)
	}
}

func TestNormalizePreToolUse(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")
	ev := normalize(e)

	if ev.Product != adapter.ProductID(productID) {
		t.Fatalf("Product = %q", ev.Product)
	}
	if ev.AdapterVersion != adapterVersion {
		t.Fatalf("AdapterVersion = %q", ev.AdapterVersion)
	}
	if ev.Surface != adapter.Surface("unknown") {
		t.Fatalf("Surface = %q，Cursor 无已验证表面信号时应为 unknown", ev.Surface)
	}
	if ev.NativeEventName != eventPreToolUse {
		t.Fatalf("NativeEventName = %q", ev.NativeEventName)
	}
	if ev.NativeSchemaVersion != "" {
		t.Fatalf("NativeSchemaVersion 不应设置: %q", ev.NativeSchemaVersion)
	}
	if ev.ProductVersion != "3.2.16" {
		t.Fatalf("ProductVersion = %q", ev.ProductVersion)
	}
	if ev.NativeSessionID != "3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f" {
		t.Fatalf("NativeSessionID = %q", ev.NativeSessionID)
	}
	if ev.NativeToolID != "toolu_01J9Y7B4C5D6E7F8G9H0J1K2L3" {
		t.Fatalf("NativeToolID = %q", ev.NativeToolID)
	}
	if ev.NativeAgentID != "" {
		t.Fatalf("NativeAgentID 不应设置: %q", ev.NativeAgentID)
	}
	if ev.Raw != nil {
		t.Fatal("Task 4 不拼接 Raw，应保持 nil")
	}

	fields := ev.Fields
	want := []string{
		"agent_message", "cwd", "generation_id", "model", "model_id",
		"model_params", "tool_input", "tool_name", "workspace_roots",
	}
	assertFieldKeys(t, fields, want...)
	if fields["tool_name"] != "Shell" {
		t.Fatalf("tool_name = %#v", fields["tool_name"])
	}
	if fields["agent_message"] != "I will scan tracked sources for hard-coded API keys." {
		t.Fatalf("agent_message = %#v", fields["agent_message"])
	}
	input, ok := fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("tool_input = %#v，期望对象", fields["tool_input"])
	}
	if input["command"] != `grep -rn "sk-" src/` {
		t.Fatalf("tool_input.command = %#v", input["command"])
	}
	if input["description"] != "Search tracked sources for API keys" {
		t.Fatalf("tool_input.description = %#v", input["description"])
	}
	numberField(t, input, "timeout_ms", "120000")
	params, ok := fields["model_params"].([]any)
	if !ok || len(params) != 1 {
		t.Fatalf("model_params = %#v", fields["model_params"])
	}
	param, ok := params[0].(map[string]any)
	if !ok || param["id"] != "temperature" {
		t.Fatalf("model_params[0] = %#v", params[0])
	}
	numberField(t, param, "value", "0.2")
}

func TestNormalizeNativeToolIDFallback(t *testing.T) {
	ev := normalize(loadFixture(t, "subagent_start"))
	if ev.NativeAgentID != "sub_01J9Y7B4C5D6E7F8G9H0J1K2L5" {
		t.Fatalf("NativeAgentID = %q", ev.NativeAgentID)
	}
	if ev.NativeToolID != "toolu_01J9Y7B4C5D6E7F8G9H0J1K2L4" {
		t.Fatalf("NativeToolID 应退回 tool_call_id，实际 %q", ev.NativeToolID)
	}
	if _, ok := ev.Fields["tool_call_id"]; ok {
		t.Fatal("原生 ID 不应进入 Fields")
	}
	if _, ok := ev.Fields["subagent_id"]; ok {
		t.Fatal("原生 ID 不应进入 Fields")
	}
}

func TestNormalizeScalarPresence(t *testing.T) {
	start := normalize(loadFixture(t, "session_start")).Fields
	if v, ok := start["is_background_agent"]; !ok || v != false {
		t.Fatalf("is_background_agent 的 false 必须保留: %#v (present=%v)", v, ok)
	}
	if start["composer_mode"] != "agent" {
		t.Fatalf("composer_mode = %#v", start["composer_mode"])
	}

	end := normalize(loadFixture(t, "session_end")).Fields
	if _, ok := end["error_message"]; ok {
		t.Fatal("error_message 为 null 时不应产生字段")
	}
	numberField(t, end, "duration_ms", "184000")
	if end["reason"] != "completed" || end["final_status"] != "success" {
		t.Fatalf("sessionEnd 字段错误: %v", end)
	}

	failure := normalize(loadFixture(t, "post_tool_use_failure")).Fields
	if v, ok := failure["is_interrupt"]; !ok || v != false {
		t.Fatalf("is_interrupt 的 false 必须保留: %#v (present=%v)", v, ok)
	}
	if failure["failure_type"] != "timeout" {
		t.Fatalf("failure_type = %#v", failure["failure_type"])
	}

	compaction := normalize(loadFixture(t, "pre_compact")).Fields
	numberField(t, compaction, "context_usage_percent", "87.5")
	numberField(t, compaction, "context_tokens", "175000")
	numberField(t, compaction, "context_window_size", "200000")
	numberField(t, compaction, "message_count", "42")
	numberField(t, compaction, "messages_to_compact", "18")
	if v, ok := compaction["is_first_compaction"]; !ok || v != false {
		t.Fatalf("is_first_compaction 的 false 必须保留: %#v (present=%v)", v, ok)
	}

	stop := normalize(loadFixture(t, "stop")).Fields
	numberField(t, stop, "loop_count", "0")
}

func TestNormalizeWorkspaceOpenHasNoSession(t *testing.T) {
	ev := normalize(loadFixture(t, "workspace_open"))
	if ev.NativeSessionID != "" {
		t.Fatalf("workspaceOpen 不应产生 NativeSessionID: %q", ev.NativeSessionID)
	}
	if ev.NativeToolID != "" || ev.NativeAgentID != "" {
		t.Fatalf("workspaceOpen 不应产生原生 ID: %+v", ev)
	}
	if ev.ProductVersion != "3.2.16" {
		t.Fatalf("ProductVersion = %q", ev.ProductVersion)
	}
	assertFieldKeys(t, ev.Fields, "workspace_roots")
}

// TestKnownFieldNamesMatchFixtureUnion 保证 KnownFieldNamesFor("cursor") 与
// normalize 实际产生的字段逐项一致：多一项就是永远 not_observed 的伪覆盖，
// 少一项就是无法声明覆盖的真实字段。
func TestKnownFieldNamesMatchFixtureUnion(t *testing.T) {
	known := knownFieldSet(t)
	union := map[string]bool{}
	for file := range fixtureEvents {
		ev := normalize(loadFixture(t, file))
		for key := range ev.Fields {
			union[key] = true
			if !known[key] {
				t.Fatalf("%s 产生未注册字段 %q", file, key)
			}
		}
	}

	var missing, extra []string
	for name := range known {
		if !union[name] {
			missing = append(missing, name)
		}
	}
	for name := range union {
		if !known[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) != 0 || len(extra) != 0 {
		t.Fatalf("字段集不一致: KnownFieldNamesFor 缺 %v，normalize 多 %v", missing, extra)
	}
}

func TestNormalizeExcludesNativeIDsAndPathEvidence(t *testing.T) {
	for file := range fixtureEvents {
		ev := normalize(loadFixture(t, file))
		for _, key := range []string{
			"conversation_id", "session_id", "hook_event_name", "cursor_version",
			"tool_use_id", "tool_call_id", "subagent_id", "transcript_path",
			"agent_transcript_path", "user_email",
		} {
			if _, ok := ev.Fields[key]; ok {
				t.Fatalf("%s 不应把 %q 放进 Fields", file, key)
			}
		}
	}
}

func TestNormalizeDoesNotReadTranscriptPaths(t *testing.T) {
	// 契约只保留路径证据：即使路径指向真实文件，normalize 也不得读取内容。
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(path, []byte(`{"secret":"should-not-be-read"}`), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	e := loadFixture(t, "pre_tool_use")
	e.TranscriptPath = path
	ev := normalize(e)
	for key, value := range ev.Fields {
		if s, ok := value.(string); ok && strings.Contains(s, "should-not-be-read") {
			t.Fatalf("transcript_path 内容被读取进字段 %q", key)
		}
	}
}
