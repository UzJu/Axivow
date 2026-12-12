package cline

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

const (
	fixtureTaskID    = "1761900000000_k3f9qx"
	fixtureULID      = "01J9Y6X8Z3Q4R5S6T7V8W9X0Y1"
	fixtureWorkspace = "/home/dev/acme-api"
	fixtureSDKTaskID = "run_01J9Y6X8Z3Q4R5S6T7V8W9X0Y"
)

// allHookFixtures 是契约事件目录对应的夹具文件名（不含扩展名）。
var allHookFixtures = []string{
	"task_start", "user_prompt_submit", "pre_tool_use",
	"post_tool_use", "task_complete", "task_cancel", "sdk_tool_call",
}

func readHookFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hooks", name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

func loadHookFixture(t *testing.T, name string) HookEvent {
	t.Helper()
	e, err := parseHookEvent(readHookFixture(t, name))
	if err != nil {
		t.Fatalf("解析夹具 %s 失败: %v", name, err)
	}
	return e
}

func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

func decodeDecision(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	if len(raw) == 0 {
		t.Fatal("期望有决策输出，实际 stdout 为空")
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("决策输出不是有效 JSON: %v (%s)", err, raw)
	}
	return out
}

// assertOnlyKeys 断言对象只包含给定键，防止输出非官方字段。
func assertOnlyKeys(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	for k := range m {
		if !allowed[k] {
			t.Fatalf("输出包含非预期字段 %q: %v", k, m)
		}
	}
}

func TestHookParseCommonFields(t *testing.T) {
	e := loadHookFixture(t, "pre_tool_use")
	if e.ClineVersion != "4.1.26" || e.HookName != "PreToolUse" {
		t.Fatalf("clineVersion/hookName 解析错误: %+v", e)
	}
	if e.Timestamp != "1761900002400" {
		t.Fatalf("timestamp = %q", e.Timestamp)
	}
	if e.TaskID != fixtureTaskID {
		t.Fatalf("taskId = %q", e.TaskID)
	}
	if e.UserID == "" {
		t.Fatal("userId 不应为空")
	}
	if len(e.WorkspaceRoots) != 1 || e.WorkspaceRoots[0] != fixtureWorkspace {
		t.Fatalf("workspaceRoots = %v", e.WorkspaceRoots)
	}
	if e.Model == nil || e.Model.Provider != "anthropic" || e.Model.Slug != "claude-sonnet-4-5" {
		t.Fatalf("model 解析错误: %+v", e.Model)
	}
	if e.PreToolUse == nil || e.PreToolUse.ToolName != "execute_command" {
		t.Fatalf("preToolUse 解析错误: %+v", e.PreToolUse)
	}
	want := map[string]string{
		"command":           `grep -rn "sk-" src/`,
		"requires_approval": "false",
	}
	for key, value := range want {
		if got := e.PreToolUse.Parameters[key]; got != value {
			t.Fatalf("parameters[%q] = %q，期望 %q", key, got, value)
		}
	}
	if e.PostToolUse != nil || e.UserPromptSubmit != nil || e.TaskStart != nil ||
		e.TaskComplete != nil || e.TaskCancel != nil {
		t.Fatal("未出现的事件子对象必须为 nil")
	}
	if len(e.Extra) != 0 {
		t.Fatalf("夹具不含未知字段，Extra 应为空: %v", e.Extra)
	}
}

// TestHookParsePreservesTimestampFormat 断言两种时间格式都按原始字符串保留。
func TestHookParsePreservesTimestampFormat(t *testing.T) {
	e := loadHookFixture(t, "sdk_tool_call")
	if e.Timestamp != "2025-10-31T09:12:44.000Z" {
		t.Fatalf("SDK timestamp = %q", e.Timestamp)
	}
}

func TestHookParseMissingHookName(t *testing.T) {
	cases := []string{
		`{"clineVersion":"4.1.26","taskId":"t-1"}`,
		`{}`,
	}
	for _, raw := range cases {
		if _, err := parseHookEvent([]byte(raw)); err == nil {
			t.Fatalf("缺少 hookName 必须返回明确错误: %s", raw)
		} else if !strings.Contains(err.Error(), "hookName") {
			t.Fatalf("错误信息应说明缺少 hookName，实际: %v", err)
		}
	}
}

func TestHookParseInvalidJSON(t *testing.T) {
	if _, err := parseHookEvent([]byte(`{"hookName":`)); err == nil {
		t.Fatal("畸形 JSON 必须返回错误")
	}
	if _, err := parseHookEvent(nil); err == nil {
		t.Fatal("空输入必须返回错误")
	}
}

// TestHookParseUnknownFieldsPreserved 断言未知顶层字段（含已废弃的 shouldContinue）
// 进入 Extra，已知字段照常解析。
func TestHookParseUnknownFieldsPreserved(t *testing.T) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(readHookFixture(t, "pre_tool_use"), &payload); err != nil {
		t.Fatalf("反序列化夹具失败: %v", err)
	}
	payload["futureField"] = json.RawMessage(`{"nested":[1,2]}`)
	payload["unknownFlag"] = json.RawMessage(`true`)
	payload["shouldContinue"] = json.RawMessage(`false`)
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化测试载荷失败: %v", err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("含未知字段的载荷应可解析: %v", err)
	}
	for _, key := range []string{"futureField", "unknownFlag", "shouldContinue"} {
		if _, ok := e.Extra[key]; !ok {
			t.Fatalf("Extra 未保留未知字段 %q: %v", key, e.Extra)
		}
	}
	if string(e.Extra["futureField"]) != `{"nested":[1,2]}` {
		t.Fatalf("Extra[futureField] 原值未保留: %s", e.Extra["futureField"])
	}
	for _, known := range []string{"hookName", "preToolUse", "model", "workspaceRoots"} {
		if _, ok := e.Extra[known]; ok {
			t.Fatalf("Extra 不应包含已声明字段 %q", known)
		}
	}
	if e.HookName != "PreToolUse" || e.PreToolUse == nil {
		t.Fatalf("已知字段解析被破坏: %+v", e)
	}
}

// TestHookParseNonStringParameters 断言非字符串 parameters 值不会让整个事件解析失败，
// 并按 Cline JSON.stringify 的语义压成字符串。
func TestHookParseNonStringParameters(t *testing.T) {
	var payload map[string]any
	if err := json.Unmarshal(readHookFixture(t, "pre_tool_use"), &payload); err != nil {
		t.Fatalf("反序列化夹具失败: %v", err)
	}
	payload["preToolUse"].(map[string]any)["parameters"] = map[string]any{
		"text":  "keep",
		"flag":  false,
		"count": 42,
		"obj":   map[string]any{"a": 1},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化测试载荷失败: %v", err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("非字符串 parameters 应被防御性处理: %v", err)
	}
	want := map[string]string{
		"text":  "keep",
		"flag":  "false",
		"count": "42",
		"obj":   `{"a":1}`,
	}
	for key, value := range want {
		if got := e.PreToolUse.Parameters[key]; got != value {
			t.Fatalf("parameters[%q] = %q，期望 %q", key, got, value)
		}
	}
}

func TestHookNormalizeEvents(t *testing.T) {
	known := map[string]bool{}
	for _, name := range runtime.KnownFieldNamesFor(productID) {
		known[name] = true
	}
	cases := []struct {
		file       string
		nativeName string
		surface    string
		want       map[string]any
	}{
		{"task_start", "TaskStart", "vs-code", map[string]any{
			"task_ulid":    fixtureULID,
			"initial_task": "Review the auth module and list any hardcoded credentials.",
		}},
		{"user_prompt_submit", "UserPromptSubmit", "vs-code", map[string]any{
			"prompt": "Review the auth module and list any hardcoded credentials.",
		}},
		{"pre_tool_use", "PreToolUse", "vs-code", map[string]any{
			"tool_name": "execute_command",
		}},
		{"post_tool_use", "PostToolUse", "vs-code", map[string]any{
			"tool_name":         "execute_command",
			"tool_response":     `src/config.ts:12:const key = "[redacted]"`,
			"success":           true,
			"execution_time_ms": int64(142),
		}},
		{"task_complete", "TaskComplete", "vs-code", map[string]any{
			"task_ulid":   fixtureULID,
			"task_result": "Found one hardcoded key in src/config.ts and replaced it with an environment lookup.",
		}},
		{"task_cancel", "TaskCancel", "vs-code", map[string]any{
			"task_ulid":         fixtureULID,
			"completion_status": "aborted",
		}},
		// SDK 契约：事件名映射只用于展示/策略匹配，payload 不变。
		{"sdk_tool_call", "PreToolUse", "cli", nil},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			e := loadHookFixture(t, tc.file)
			ev := normalize(e)
			if ev.Product != adapter.ProductID(productID) || ev.AdapterVersion != adapterVersion {
				t.Fatalf("产品标识错误: %+v", ev)
			}
			if ev.NativeEventName != tc.nativeName {
				t.Fatalf("NativeEventName = %q，期望 %q", ev.NativeEventName, tc.nativeName)
			}
			if string(ev.Surface) != tc.surface {
				t.Fatalf("Surface = %q，期望 %q", ev.Surface, tc.surface)
			}
			wantSession := fixtureTaskID
			if tc.file == "sdk_tool_call" {
				wantSession = fixtureSDKTaskID
			}
			if ev.NativeSessionID != wantSession {
				t.Fatalf("NativeSessionID = %q，期望 %q", ev.NativeSessionID, wantSession)
			}
			if ev.NativeAgentID != "" || ev.NativeToolID != "" {
				t.Fatalf("Cline 不应产生 NativeAgentID/NativeToolID: %q/%q", ev.NativeAgentID, ev.NativeToolID)
			}
			for key, want := range map[string]any{
				"cline_version":   e.ClineVersion,
				"event_timestamp": e.Timestamp,
				"model_provider":  "anthropic",
				"model_slug":      "claude-sonnet-4-5",
			} {
				if got := ev.Fields[key]; got != want {
					t.Fatalf("公共字段 %q = %v，期望 %v", key, got, want)
				}
			}
			roots, ok := ev.Fields["workspace_roots"].([]any)
			if !ok || len(roots) != 1 || roots[0] != fixtureWorkspace {
				t.Fatalf("workspace_roots = %v", ev.Fields["workspace_roots"])
			}
			for key, want := range tc.want {
				if got := ev.Fields[key]; got != want {
					t.Fatalf("Fields[%q] = %v，期望 %v", key, got, want)
				}
			}
			for key := range ev.Fields {
				if !known[key] {
					t.Fatalf("normalize 产生了 KnownFieldNamesFor 之外的字段 %q", key)
				}
			}
			if tc.file == "pre_tool_use" || tc.file == "post_tool_use" {
				input, ok := ev.Fields["tool_input"].(map[string]any)
				if !ok || input["command"] != `grep -rn "sk-" src/` {
					t.Fatalf("tool_input 映射错误: %v", ev.Fields["tool_input"])
				}
			}
		})
	}
}

// TestHookNormalizeSDKPayloadUntouched 断言 SDK 事件不借用扩展契约的事件字段，
// 原始 tool_call 子对象只保留在 Extra 中。
func TestHookNormalizeSDKPayloadUntouched(t *testing.T) {
	e := loadHookFixture(t, "sdk_tool_call")
	if _, ok := e.Extra["tool_call"]; !ok {
		t.Fatalf("SDK tool_call 子对象应保留在 Extra: %v", e.Extra)
	}
	ev := normalize(e)
	for _, excluded := range []string{"tool_name", "tool_input", "prompt"} {
		if _, ok := ev.Fields[excluded]; ok {
			t.Fatalf("SDK 事件不应产生 %q 字段", excluded)
		}
	}
}

// TestHookNormalizeFieldSetMatchesKnown 断言夹具并集产生的字段集合与
// KnownFieldNamesFor("cline") 完全一致，既无遗漏也无伪覆盖项。
func TestHookNormalizeFieldSetMatchesKnown(t *testing.T) {
	produced := map[string]bool{}
	for _, file := range allHookFixtures {
		for key := range normalize(loadHookFixture(t, file)).Fields {
			produced[key] = true
		}
	}
	got := make([]string, 0, len(produced))
	for key := range produced {
		got = append(got, key)
	}
	sort.Strings(got)
	want := runtime.KnownFieldNamesFor(productID)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("normalize 字段集合 = %v，契约 KnownFieldNamesFor = %v", got, want)
	}
}

// TestHookSurfaceInference 覆盖契约 §8.1 的表面推断：扩展 PascalCase → vs-code，
// SDK 契约事件 → cli，其余 → unknown。
func TestHookSurfaceInference(t *testing.T) {
	cases := map[string]string{
		"TaskStart":        "vs-code",
		"TaskComplete":     "vs-code",
		"PreToolUse":       "vs-code",
		"tool_call":        "cli",
		"agent_start":      "cli",
		"agent_end":        "cli",
		"agent_abort":      "cli",
		"agent_error":      "cli",
		"session_shutdown": "cli",
		"TaskResume":       "unknown",
		"Notification":     "unknown",
		"totally-unknown":  "unknown",
	}
	for name, want := range cases {
		if got := string(normalize(HookEvent{HookName: name}).Surface); got != want {
			t.Fatalf("surface(%q) = %q，期望 %q", name, got, want)
		}
	}
}

// TestHookNormalizeMissingOptionalFields 断言缺失/空的公共字段按契约降级：
// workspaceRoots 缺失按空数组处理，model 空值填 "unknown"，未发送的字段不伪造观察值。
func TestHookNormalizeMissingOptionalFields(t *testing.T) {
	e, err := parseHookEvent([]byte(`{"hookName":"PreToolUse","model":{"provider":"","slug":""},"preToolUse":{"toolName":"read_file"}}`))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	ev := normalize(e)
	roots, ok := ev.Fields["workspace_roots"].([]any)
	if !ok || len(roots) != 0 {
		t.Fatalf("缺失的 workspaceRoots 应按空数组处理: %v", ev.Fields["workspace_roots"])
	}
	if ev.Fields["model_provider"] != "unknown" || ev.Fields["model_slug"] != "unknown" {
		t.Fatalf("空 model 字段应填 unknown: %v/%v", ev.Fields["model_provider"], ev.Fields["model_slug"])
	}
	for _, absent := range []string{"cline_version", "event_timestamp", "tool_input"} {
		if _, ok := ev.Fields[absent]; ok {
			t.Fatalf("未发送的字段 %q 不应产生观察值", absent)
		}
	}
}

// TestHookDecisionTable 逐行覆盖契约 §5.2：扩展的三个同步事件与 CLI 的
// tool_call 在 deny 时输出 cancel。
func TestHookDecisionTable(t *testing.T) {
	synchronous := map[string]bool{
		"PreToolUse": true, "UserPromptSubmit": true, "TaskStart": true,
		// CLI 文件式 hook：真实 3.0.76 的 tool_call cancel:true 会阻止工具执行。
		"tool_call": true,
	}
	decisions := []runtime.Decision{
		{},
		{Action: runtime.ActionAllow},
		{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-1"},
	}
	for _, file := range allHookFixtures {
		e := loadHookFixture(t, file)
		for _, d := range decisions {
			out := writeDecisionJSON(t, e, d)
			if d.Action == runtime.ActionDeny && synchronous[e.HookName] {
				decoded := decodeDecision(t, out)
				assertOnlyKeys(t, decoded, "cancel", "errorMessage")
				if decoded["cancel"] != true {
					t.Fatalf("%s deny 输出缺少 cancel:true: %v", e.HookName, decoded)
				}
				if decoded["errorMessage"] != "Axivow Security blocked: "+d.Reason {
					t.Fatalf("%s errorMessage = %v，期望品牌前缀 + %q", e.HookName, decoded["errorMessage"], d.Reason)
				}
				continue
			}
			if len(out) != 0 {
				t.Fatalf("%s（原始 hookName）决策 %+v 必须输出空，实际: %s", file, d, out)
			}
		}
	}
}

// TestHookDecisionUnknownEventsEmpty 断言未知/未接线事件即使 deny 也不输出。
func TestHookDecisionUnknownEventsEmpty(t *testing.T) {
	for _, name := range []string{"TaskResume", "Notification", "PreCompact", "agent_error", "session_shutdown", ""} {
		e := HookEvent{HookName: name}
		if out := writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"}); len(out) != 0 {
			t.Fatalf("事件 %q 的 deny 必须输出空，实际: %s", name, out)
		}
	}
}

// TestHookDecisionDenyFallback 断言策略没有附加原因时使用非空兜底文案。
func TestHookDecisionDenyFallback(t *testing.T) {
	for _, file := range []string{"task_start", "user_prompt_submit", "pre_tool_use"} {
		out := decodeDecision(t, writeDecisionJSON(t, loadHookFixture(t, file),
			runtime.Decision{Action: runtime.ActionDeny}))
		message, ok := out["errorMessage"].(string)
		if !ok || message == "" {
			t.Fatalf("%s deny 缺少兜底 errorMessage: %v", file, out)
		}
		if out["cancel"] != true {
			t.Fatalf("%s deny 缺少 cancel:true: %v", file, out)
		}
	}
}

// TestHookDecisionCLISurface 断言 CLI 真实载荷（clineVersion 为空）的
// tool_call 输出 cancel:true（3.0.76 实测会阻止工具执行），而
// prompt_submit/agent_start 的输出被同版本忽略，必须保持为空。
func TestHookDecisionCLISurface(t *testing.T) {
	decoded := decodeDecision(t, writeDecisionJSON(t, HookEvent{HookName: "tool_call"},
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"}))
	if decoded["cancel"] != true {
		t.Fatalf("CLI tool_call deny 缺少 cancel:true: %v", decoded)
	}
	if !decisionSupported(HookEvent{HookName: "tool_call"}) {
		t.Fatal("CLI tool_call 应是已验证的同步控制点")
	}
	for _, name := range []string{"prompt_submit", "agent_start"} {
		if out := writeDecisionJSON(t, HookEvent{HookName: name}, runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"}); len(out) != 0 {
			t.Fatalf("CLI 事件 %q 的决策输出会被忽略，deny 必须输出空，实际: %s", name, out)
		}
		if decisionSupported(HookEvent{HookName: name}) {
			t.Fatalf("CLI 事件 %q 未验证阻断，不得声明同步能力", name)
		}
	}
}

// TestHookDecisionNeverInjectsContext 断言输出永不包含 contextModification /
// shouldContinue / overrideInput / review（契约 §5.3）。
func TestHookDecisionNeverInjectsContext(t *testing.T) {
	for _, file := range []string{"task_start", "user_prompt_submit", "pre_tool_use"} {
		raw := writeDecisionJSON(t, loadHookFixture(t, file),
			runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"})
		for _, forbidden := range []string{"contextModification", "shouldContinue", "overrideInput", "review"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatalf("%s 输出不应包含 %q: %s", file, forbidden, raw)
			}
		}
	}
}
