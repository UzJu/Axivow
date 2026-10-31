package hermes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	fixtureSessionID      = "sess_fixture_001"
	fixtureToolCallID     = "call_fixture_001"
	fixtureChildSessionID = "sess_fixture_child_001"
)

// allFixtures 是首期 11 个 Hermes hook 事件对应的夹具文件名（不含扩展名）。
var allFixtures = []string{
	"pre_tool_call", "post_tool_call", "pre_llm_call", "post_llm_call",
	"on_session_start", "on_session_end", "on_session_finalize", "on_session_reset",
	"subagent_start", "subagent_stop", "pre_verify",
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

// fixturePayload 把夹具解码为可改写的通用 JSON 对象，供测试追加未知字段。
func fixturePayload(t *testing.T, name string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(readFixture(t, name), &payload); err != nil {
		t.Fatalf("解码夹具 %s 失败: %v", name, err)
	}
	return payload
}

func decodeIdentity(t *testing.T, payload map[string]any) HookEvent {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("解析改写后的夹具失败: %v", err)
	}
	return e
}

// TestNormalizeFixtures 逐事件断言 normalize 的 Fields、原生 ID 与事件名。
func TestNormalizeFixtures(t *testing.T) {
	cases := []struct {
		fixture    string
		wantFields map[string]any
		wantToolID string
		wantAgent  string
	}{
		{
			fixture: "pre_tool_call",
			wantFields: map[string]any{
				"tool_name":      "terminal",
				"tool_input":     map[string]any{"command": "fixture-tool --dry-run /home/fixture/project/sample"},
				"cwd":            "/home/fixture/project",
				"command":        "fixture-tool --dry-run /home/fixture/project/sample",
				"task_id":        "task_fixture_001",
				"turn_id":        "sess_fixture_001:task_fixture_001:tur_00000001",
				"tool_call_id":   fixtureToolCallID,
				"api_request_id": "sess_fixture_001:task_fixture_001:tur_00000001:api:1",
			},
			wantToolID: fixtureToolCallID,
		},
		{
			fixture: "post_tool_call",
			wantFields: map[string]any{
				"tool_name":      "terminal",
				"tool_input":     map[string]any{"command": "fixture-tool --dry-run /home/fixture/project/sample"},
				"cwd":            "/home/fixture/project",
				"command":        "fixture-tool --dry-run /home/fixture/project/sample",
				"task_id":        "task_fixture_001",
				"turn_id":        "sess_fixture_001:task_fixture_001:tur_00000001",
				"tool_call_id":   fixtureToolCallID,
				"api_request_id": "sess_fixture_001:task_fixture_001:tur_00000001:api:1",
				"tool_result":    "fixture-tool: dry run completed, 0 files changed",
				"duration_ms":    json.Number("42"),
				"status":         "ok",
			},
			wantToolID: fixtureToolCallID,
		},
		{
			fixture: "pre_llm_call",
			wantFields: map[string]any{
				"cwd":     "/home/fixture/project",
				"task_id": "task_fixture_001",
				"turn_id": "sess_fixture_001:task_fixture_001:tur_00000002",
				"prompt":  "Summarize the fixture report.",
				"conversation_history": []any{
					map[string]any{"role": "user", "content": "Hello from the fixture workspace."},
					map[string]any{"role": "assistant", "content": "Fixture assistant reply."},
				},
				"is_first_turn": false,
				"model":         "fixture-model-1",
				"platform":      "cli",
				"sender_id":     "sender_fixture_001",
			},
		},
		{
			fixture: "post_llm_call",
			wantFields: map[string]any{
				"cwd":     "/home/fixture/project",
				"task_id": "task_fixture_001",
				"turn_id": "sess_fixture_001:task_fixture_001:tur_00000002",
				"prompt":  "Summarize the fixture report.",
				"conversation_history": []any{
					map[string]any{"role": "user", "content": "Hello from the fixture workspace."},
					map[string]any{"role": "assistant", "content": "Fixture assistant reply."},
				},
				"response": "The fixture report contains three sample findings.",
				"model":    "fixture-model-1",
				"platform": "cli",
			},
		},
		{
			fixture: "on_session_start",
			wantFields: map[string]any{
				"cwd":      "/home/fixture/project",
				"model":    "fixture-model-1",
				"platform": "cli",
			},
		},
		{
			fixture: "on_session_end",
			wantFields: map[string]any{
				"cwd":              "/home/fixture/project",
				"task_id":          "task_fixture_001",
				"turn_id":          "sess_fixture_001:task_fixture_001:tur_00000002",
				"completed":        true,
				"failed":           false,
				"interrupted":      false,
				"turn_exit_reason": "completed",
				"model":            "fixture-model-1",
				"platform":         "cli",
			},
		},
		{
			fixture:    "on_session_finalize",
			wantFields: map[string]any{"cwd": "/home/fixture/project"},
		},
		{
			fixture:    "on_session_reset",
			wantFields: map[string]any{"cwd": "/home/fixture/project"},
		},
		{
			fixture: "subagent_start",
			wantFields: map[string]any{
				"cwd":               "/home/fixture/project",
				"parent_session_id": fixtureSessionID,
				"child_session_id":  fixtureChildSessionID,
				"child_role":        "researcher",
				"child_goal":        "Collect synthetic fixture evidence.",
			},
			wantAgent: fixtureChildSessionID,
		},
		{
			fixture: "subagent_stop",
			wantFields: map[string]any{
				"cwd":               "/home/fixture/project",
				"parent_session_id": fixtureSessionID,
				"child_session_id":  fixtureChildSessionID,
				"child_role":        "researcher",
				"child_summary":     "Collected three synthetic fixture records.",
				"child_status":      "completed",
				"duration_ms":       json.Number("1200"),
			},
			wantAgent: fixtureChildSessionID,
		},
		{
			fixture: "pre_verify",
			wantFields: map[string]any{
				"cwd":            "/home/fixture/project",
				"platform":       "cli",
				"model":          "fixture-model-1",
				"coding":         true,
				"attempt":        json.Number("1"),
				"final_response": "Fixture verification summary.",
				"changed_paths":  []any{"/home/fixture/project/src/sample.txt"},
			},
		},
	}

	if len(cases) != len(allFixtures) {
		t.Fatalf("夹具表覆盖 %d 个事件，期望 %d 个", len(cases), len(allFixtures))
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			e := loadFixture(t, tc.fixture)
			got := normalize(e, "inst-test")
			if got.Product != adapter.ProductID(productID) {
				t.Fatalf("Product = %q", got.Product)
			}
			if got.AdapterVersion != adapterVersion {
				t.Fatalf("AdapterVersion = %q", got.AdapterVersion)
			}
			if got.NativeEventName != tc.fixture {
				t.Fatalf("NativeEventName = %q", got.NativeEventName)
			}
			if got.NativeSessionID != fixtureSessionID {
				t.Fatalf("NativeSessionID = %q", got.NativeSessionID)
			}
			if got.NativeToolID != tc.wantToolID {
				t.Fatalf("NativeToolID = %q，期望 %q", got.NativeToolID, tc.wantToolID)
			}
			if got.NativeAgentID != tc.wantAgent {
				t.Fatalf("NativeAgentID = %q，期望 %q", got.NativeAgentID, tc.wantAgent)
			}
			if got.NativeSchemaVersion != "" {
				t.Fatalf("Hermes 没有 hook schema 版本，应留空: %q", got.NativeSchemaVersion)
			}
			if !reflect.DeepEqual(got.Fields, tc.wantFields) {
				t.Fatalf("Fields 不匹配:\n got  = %#v\n want = %#v", got.Fields, tc.wantFields)
			}
		})
	}
}

// TestParsePreservesUnknownExtra 断言未知 extra 键与 middleware_trace 内容不丢失
// （保留在原始载荷中），也不进入 Fields。
func TestParsePreservesUnknownExtra(t *testing.T) {
	payload := fixturePayload(t, "pre_tool_call")
	extra, ok := payload["extra"].(map[string]any)
	if !ok {
		t.Fatal("夹具缺少 extra 对象")
	}
	extra["x_future_extra"] = map[string]any{"nested": []any{"a", "b"}}
	extra["middleware_trace"] = []any{map[string]any{"step": "gateway", "detail": "fixture"}}
	e := decodeIdentity(t, payload)

	if _, ok := e.Extra["x_future_extra"]; !ok {
		t.Fatalf("未知 extra 键未保留: %#v", e.Extra)
	}
	raw := string(e.payload())
	if !strings.Contains(raw, `"x_future_extra"`) || !strings.Contains(raw, `"middleware_trace"`) {
		t.Fatalf("未知 extra 键未保留在原始载荷中: %s", raw)
	}
	fields := normalize(e, "inst-test").Fields
	if _, ok := fields["x_future_extra"]; ok {
		t.Fatalf("未知 extra 键不应进入 Fields: %#v", fields)
	}
	if _, ok := fields["middleware_trace"]; ok {
		t.Fatalf("middleware_trace 只保留在 Raw，不进入 Fields: %#v", fields)
	}
}

// TestParsePreservesUnknownTopLevel 断言 0.22.5 的 profile 与更高版本可能新增的
// 未知顶层字段不因结构体未声明而丢失。
func TestParsePreservesUnknownTopLevel(t *testing.T) {
	payload := fixturePayload(t, "pre_tool_call")
	payload["profile"] = "gateway-profile"
	payload["future_top_level"] = map[string]any{"flags": []any{"x"}}
	e := decodeIdentity(t, payload)

	if e.Profile != "gateway-profile" {
		t.Fatalf("Profile = %q", e.Profile)
	}
	if e.ToolName != "terminal" || e.SessionID != fixtureSessionID {
		t.Fatalf("已知顶层字段解析受影响: tool_name=%q session_id=%q", e.ToolName, e.SessionID)
	}
	raw := string(e.payload())
	if !strings.Contains(raw, `"future_top_level"`) || !strings.Contains(raw, `"profile"`) {
		t.Fatalf("未知顶层字段未保留在原始载荷中: %s", raw)
	}
	fields := normalize(e, "inst-test").Fields
	if fields["profile"] != "gateway-profile" {
		t.Fatalf("profile 应进入 Fields: %#v", fields)
	}
	if _, ok := fields["future_top_level"]; ok {
		t.Fatalf("未知顶层字段不应进入 Fields: %#v", fields)
	}
	if _, ok := fields["_axivow_unsupported"]; ok {
		t.Fatalf("不应发明覆盖标记字段: %#v", fields)
	}
}

// TestSessionIdentityFallback 覆盖 session_id → extra.parent_session_id →
// synthetic 的回退与来源标记。
func TestSessionIdentityFallback(t *testing.T) {
	if id, source := sessionIdentity(HookEvent{SessionID: "native-1"}); id != "native-1" || source != sessionSourcePayload {
		t.Fatalf("session_id 优先: %q/%q", id, source)
	}
	parent := HookEvent{Extra: map[string]any{"parent_session_id": "parent-1"}}
	if id, source := sessionIdentity(parent); id != "parent-1" || source != sessionSourceParent {
		t.Fatalf("parent_session_id 回退: %q/%q", id, source)
	}
	id, source := sessionIdentity(HookEvent{})
	if id != "" || source != sessionSourceSynthetic {
		t.Fatalf("无会话证据应标记 synthetic: %q/%q", id, source)
	}

	// 完全缺失会话证据时，normalize 生成带实例 ID 的 synthetic 会话，并在同一
	// 进程内保持稳定，避免同一 hook 进程把事件拆成多个会话。
	event := HookEvent{HookEventName: "on_session_start", Extra: map[string]any{}}
	first := normalize(event, "inst-abc").NativeSessionID
	if !strings.HasPrefix(first, "hermes-inst-abc-") {
		t.Fatalf("synthetic 会话格式错误: %q", first)
	}
	if second := normalize(event, "inst-abc").NativeSessionID; second != first {
		t.Fatalf("同一实例的 synthetic 会话应稳定: %q != %q", second, first)
	}
	if other := normalize(event, "inst-def").NativeSessionID; !strings.HasPrefix(other, "hermes-inst-def-") || other == first {
		t.Fatalf("不同实例应使用各自的 synthetic 会话: %q", other)
	}
}

// TestNativeIDs 断言原生工具/agent ID 只按契约映射，且 schema 版本留空。
func TestNativeIDs(t *testing.T) {
	pre := normalize(loadFixture(t, "pre_tool_call"), "inst")
	if pre.NativeToolID != fixtureToolCallID || pre.NativeAgentID != "" {
		t.Fatalf("pre_tool_call native ids = %q/%q", pre.NativeToolID, pre.NativeAgentID)
	}
	post := normalize(loadFixture(t, "post_tool_call"), "inst")
	if post.NativeToolID != fixtureToolCallID {
		t.Fatalf("post_tool_call NativeToolID = %q", post.NativeToolID)
	}
	start := normalize(loadFixture(t, "subagent_start"), "inst")
	if start.NativeAgentID != fixtureChildSessionID || start.NativeToolID != "" {
		t.Fatalf("subagent_start native ids = %q/%q", start.NativeAgentID, start.NativeToolID)
	}
	stop := normalize(loadFixture(t, "subagent_stop"), "inst")
	if stop.NativeAgentID != fixtureChildSessionID {
		t.Fatalf("subagent_stop NativeAgentID = %q", stop.NativeAgentID)
	}
	for _, name := range allFixtures {
		if got := normalize(loadFixture(t, name), "inst").NativeSchemaVersion; got != "" {
			t.Fatalf("%s NativeSchemaVersion = %q，期望空", name, got)
		}
	}
}

// TestNormalizeNonObjectToolInput 断言非对象 tool_input 按原始值写入 Fields，
// 不派生 command，也不污染 Fields 覆盖标记（R13）。
func TestNormalizeNonObjectToolInput(t *testing.T) {
	cases := []struct {
		raw  string
		want any
	}{
		{`["a","b"]`, []any{"a", "b"}},
		{`"text"`, "text"},
		{`42`, json.Number("42")},
		{`true`, true},
	}
	for _, tc := range cases {
		payload := fixturePayload(t, "pre_tool_call")
		payload["tool_input"] = json.RawMessage(tc.raw)
		e := decodeIdentity(t, payload)
		fields := normalize(e, "inst").Fields
		if !reflect.DeepEqual(fields["tool_input"], tc.want) {
			t.Fatalf("tool_input %s 未按原始值保留: %#v", tc.raw, fields["tool_input"])
		}
		if _, ok := fields["command"]; ok {
			t.Fatalf("非对象 tool_input 不应派生 command: %#v", fields)
		}
		for key := range fields {
			if strings.HasPrefix(key, "_axivow_") {
				t.Fatalf("normalize 不应发明覆盖标记字段 %q", key)
			}
		}
	}
	// null 与缺失都不产生 tool_input 字段。
	for _, raw := range []string{`null`, ``} {
		payload := fixturePayload(t, "pre_tool_call")
		if raw == "" {
			delete(payload, "tool_input")
		} else {
			payload["tool_input"] = nil
		}
		e := decodeIdentity(t, payload)
		if _, ok := normalize(e, "inst").Fields["tool_input"]; ok {
			t.Fatalf("tool_input=%q 不应产生字段", raw)
		}
	}
}

// TestNormalizeSurface 断言 extra.platform 的 messaging 证据优先于终端表面，
// 其他情况使用 runtime.DetectSurfaceFor("hermes")。
func TestNormalizeSurface(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	cases := []struct{ platform, want string }{
		{"telegram", "gateway"},
		{"gateway", "gateway"},
		{"Slack", "gateway"},
		{"cli", "cli"},
		{"", "cli"},
		{"unsupported-surface", "cli"},
	}
	for _, tc := range cases {
		e := HookEvent{HookEventName: "pre_llm_call", Extra: map[string]any{"platform": tc.platform}}
		if got := string(normalize(e, "inst").Surface); got != tc.want {
			t.Fatalf("platform=%q Surface=%q，期望 %q", tc.platform, got, tc.want)
		}
	}
	t.Setenv("TERM_PROGRAM", "vscode")
	e := HookEvent{HookEventName: "pre_llm_call", Extra: map[string]any{"platform": "cli"}}
	if got := string(normalize(e, "inst").Surface); got != "unknown" {
		t.Fatalf("未验证的 IDE 表面应为 unknown，得到 %q", got)
	}
}

// TestParseRejectsNonObjectTopLevel 断言顶层不是 JSON 对象时解析失败，错误
// 不包含载荷内容。
func TestParseRejectsNonObjectTopLevel(t *testing.T) {
	for _, payload := range []string{``, `   `, `[]`, `"text"`, `null`, `42`, `{"hook_event_name":`} {
		if _, err := parseHookEvent([]byte(payload)); err == nil {
			t.Fatalf("载荷 %q 应解析失败", payload)
		}
	}
}
