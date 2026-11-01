package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// brandReason 复用共享 ruleexec 的品牌规则，避免测试里手写前缀漂移。
func brandReason(reason string) string { return ruleexec.BrandReason(reason) }

const (
	fixtureSessionID = "0193f0c2-7c1a-7c3e-9d2a-3f6b1c8e4a10"
	fixtureTurnID    = "turn_01J9Y6X8Z3Q4R5S6T7V8W9X0Y1"
	fixtureAgentID   = "agent_01J9Y7A2B3C4D5E6F7G8H9J0K1"
	fixtureToolID    = "call_01J9Y7B4C5D6E7F8G9H0J1K2L3"
)

// allFixtures 是契约事件目录对应的夹具文件名（不含扩展名）。
var allFixtures = []string{
	"session_start", "session_end", "user_prompt_submit", "pre_tool_use",
	"permission_request", "post_tool_use", "pre_compact", "post_compact",
	"subagent_start", "subagent_stop", "stop", "interrupt",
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

// decodeOutput 解析 stdout 决策 JSON；空输出视为测试失败（调用方应显式断言空）。
func decodeOutput(t *testing.T, raw []byte) map[string]any {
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

func hookSpecific(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	hso, ok := out["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("输出缺少 hookSpecificOutput 对象: %v", out)
	}
	return hso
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

func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision, redacted json.RawMessage) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d, redacted); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

func assertEmptyOutput(t *testing.T, e HookEvent, d runtime.Decision) {
	t.Helper()
	if got := writeDecisionJSON(t, e, d, json.RawMessage(`{"command":"grep x"}`)); len(got) != 0 {
		t.Fatalf("%s 决策 %+v 应输出空，实际: %s", e.HookEventName, d, got)
	}
}

func TestNormalizeFixtures(t *testing.T) {
	known := map[string]bool{}
	for _, name := range runtime.KnownFieldNamesFor(productID) {
		known[name] = true
	}
	cases := []struct {
		file    string
		event   string
		agentID string
		toolID  string
		want    map[string]any
	}{
		{"session_start", "SessionStart", "", "", map[string]any{"source": "startup"}},
		{"session_end", "SessionEnd", "", "", map[string]any{"reason": "other"}},
		{"user_prompt_submit", "UserPromptSubmit", "", "", nil},
		{"pre_tool_use", "PreToolUse", "", fixtureToolID, map[string]any{"tool_name": "Bash"}},
		{"permission_request", "PermissionRequest", "", "", map[string]any{"tool_name": "Bash"}},
		{"post_tool_use", "PostToolUse", "", fixtureToolID, map[string]any{"tool_name": "Bash"}},
		{"pre_compact", "PreCompact", "", "", map[string]any{"trigger": "auto"}},
		{"post_compact", "PostCompact", "", "", map[string]any{"trigger": "auto"}},
		{"subagent_start", "SubagentStart", fixtureAgentID, "", map[string]any{"agent_type": "explorer"}},
		{"subagent_stop", "SubagentStop", fixtureAgentID, "", map[string]any{"agent_type": "explorer"}},
		{"stop", "Stop", "", "", nil},
		{"interrupt", "Interrupt", "", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			ev := normalize(loadFixture(t, tc.file))
			if ev.Product != adapter.ProductID(productID) || ev.AdapterVersion != adapterVersion {
				t.Fatalf("产品标识错误: %+v", ev)
			}
			if ev.Surface != adapter.Surface(runtime.DetectSurfaceFor(productID)) {
				t.Fatalf("Surface = %q", ev.Surface)
			}
			if ev.NativeEventName != tc.event || ev.NativeSessionID != fixtureSessionID {
				t.Fatalf("NativeEventName/SessionID 错误: %+v", ev)
			}
			if ev.NativeAgentID != tc.agentID || ev.NativeToolID != tc.toolID {
				t.Fatalf("NativeAgentID/ToolID = %q/%q，期望 %q/%q",
					ev.NativeAgentID, ev.NativeToolID, tc.agentID, tc.toolID)
			}
			for key, want := range map[string]any{
				"cwd": "/home/dev/acme-api", "model": "gpt-5.2-codex",
				"turn_id": fixtureTurnID, "permission_mode": "default",
			} {
				if got := ev.Fields[key]; got != want {
					t.Fatalf("公共字段 %q = %v，期望 %v", key, got, want)
				}
			}
			for key, want := range tc.want {
				if got := ev.Fields[key]; got != want {
					t.Fatalf("Fields[%q] = %v，期望 %v", key, got, want)
				}
			}
			// transcript_path 只作路径证据：不读取、不进入字段表。
			for _, excluded := range []string{"session_id", "hook_event_name", "transcript_path", "agent_transcript_path"} {
				if _, ok := ev.Fields[excluded]; ok {
					t.Fatalf("Fields 不应包含 %q", excluded)
				}
			}
			for key := range ev.Fields {
				if !known[key] {
					t.Fatalf("normalize 产生了 KnownFieldNamesFor 之外的字段 %q", key)
				}
			}
			switch tc.file {
			case "pre_tool_use":
				input, ok := ev.Fields["tool_input"].(map[string]any)
				if !ok || input["command"] != `grep -rn "sk-" src/` {
					t.Fatalf("tool_input 映射错误: %v", ev.Fields["tool_input"])
				}
			case "post_tool_use":
				response, ok := ev.Fields["tool_response"].(map[string]any)
				if !ok || response["stdout"] == "" {
					t.Fatalf("tool_response 映射错误: %v", ev.Fields["tool_response"])
				}
			case "permission_request":
				// PermissionRequest 没有 tool_use_id，normalize 必须容忍空值。
				if _, ok := ev.Fields["tool_use_id"]; ok {
					t.Fatal("PermissionRequest 不应产生 tool_use_id 字段")
				}
			case "stop", "subagent_stop":
				if active, ok := ev.Fields["stop_hook_active"].(bool); !ok || active {
					t.Fatalf("stop_hook_active = %v", ev.Fields["stop_hook_active"])
				}
				if msg, ok := ev.Fields["last_assistant_message"].(string); !ok || msg == "" {
					t.Fatal("last_assistant_message 未映射")
				}
			case "user_prompt_submit":
				if prompt, ok := ev.Fields["prompt"].(string); !ok || prompt == "" {
					t.Fatal("prompt 未映射")
				}
			}
		})
	}
}

// TestNormalizeCoversDeclaredFieldSet 断言夹具覆盖的字段集合与契约 §4.3 完全一致：
// 既没有遗漏，也没有永远 not_observed 的伪覆盖项。
func TestNormalizeCoversDeclaredFieldSet(t *testing.T) {
	produced := map[string]bool{}
	for _, file := range allFixtures {
		for key := range normalize(loadFixture(t, file)).Fields {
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

func TestPreToolUseDenyOutput(t *testing.T) {
	got := writeDecisionJSON(t, loadFixture(t, "pre_tool_use"),
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-1"}, nil)
	out := decodeOutput(t, got)
	assertOnlyKeys(t, out, "hookSpecificOutput")
	hso := hookSpecific(t, out)
	assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "permissionDecisionReason")
	if hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != "deny" {
		t.Fatalf("deny 输出错误: %v", hso)
	}
	if hso["permissionDecisionReason"] != brandReason("命中策略规则：rule-1") {
		t.Fatalf("reason = %v", hso["permissionDecisionReason"])
	}
	if _, ok := hso["updatedInput"]; ok {
		t.Fatal("deny 不应输出 updatedInput")
	}
}

func TestDenyWithoutPolicyReasonUsesFallback(t *testing.T) {
	hso := hookSpecific(t, decodeOutput(t, writeDecisionJSON(t, loadFixture(t, "pre_tool_use"),
		runtime.Decision{Action: runtime.ActionDeny}, nil)))
	if hso["permissionDecisionReason"] != brandReason("策略拒绝，无附加原因") {
		t.Fatalf("PreToolUse deny 缺少兜底 reason: %v", hso)
	}
	out := decodeOutput(t, writeDecisionJSON(t, loadFixture(t, "user_prompt_submit"),
		runtime.Decision{Action: runtime.ActionDeny}, nil))
	if out["reason"] != brandReason("策略阻止，无附加原因") {
		t.Fatalf("UserPromptSubmit block 缺少兜底 reason: %v", out)
	}
}

func TestPreToolUseAllowEmitsNothing(t *testing.T) {
	assertEmptyOutput(t, loadFixture(t, "pre_tool_use"), runtime.Decision{})
}

func TestPreToolUseRedactAllowsInApprovalFreeModes(t *testing.T) {
	for _, mode := range []string{permissionModeBypassPermissions, permissionModeAcceptEdits} {
		t.Run(mode, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = mode
			input := map[string]any{"command": `grep -rn "[已脱敏:api_key]" src/`, "timeout_ms": 120000}
			got := writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redactedToolInput(input, "***"))
			hso := hookSpecific(t, decodeOutput(t, got))
			// 官方 allow 示例只含 permissionDecision 与 updatedInput。
			assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "updatedInput")
			if hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != "allow" {
				t.Fatalf("allow 输出错误: %v", hso)
			}
			updated, _ := hso["updatedInput"].(map[string]any)
			if updated["command"] != `grep -rn "***" src/` {
				t.Fatalf("updatedInput = %v", hso["updatedInput"])
			}
		})
	}
}

func TestPreToolUseRedactDowngradesWithoutAutoApproval(t *testing.T) {
	for _, mode := range []string{"default", ""} {
		t.Run("mode="+mode, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = mode
			redacted := redactedToolInput(map[string]any{"command": "ls [已脱敏:api_key]"}, "***")
			hso := hookSpecific(t, decodeOutput(t,
				writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact, Reason: "rule-1"}, redacted)))
			if hso["permissionDecision"] != "deny" {
				t.Fatalf("permission_mode=%q 时 redact 必须降级为 deny: %v", mode, hso)
			}
			reason, _ := hso["permissionDecisionReason"].(string)
			if !strings.Contains(reason, "审批") || !strings.Contains(reason, "改写") {
				t.Fatalf("降级 deny 的 reason 应说明需要审批且无法自动改写: %q", reason)
			}
			if _, ok := hso["updatedInput"]; ok {
				t.Fatal("降级 deny 不应输出 updatedInput")
			}
		})
	}
}

func TestPreToolUseRedactRejectsUnsafeBashInput(t *testing.T) {
	cases := []struct {
		name   string
		tool   string
		input  any
		marker string
	}{
		{"bash-missing-command", toolBash, map[string]any{"timeout_ms": 120000}, "command"},
		{"bash-non-string-command", toolBash, map[string]any{"command": 42}, "command"},
		{"apply-patch-missing-command", toolApplyPatch, map[string]any{"patch": "***"}, "command"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = permissionModeBypassPermissions
			e.ToolName = tc.tool
			hso := hookSpecific(t, decodeOutput(t,
				writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redactedToolInput(tc.input, ""))))
			if hso["permissionDecision"] != "deny" {
				t.Fatalf("%s 必须 deny: %v", tc.tool, hso)
			}
			assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "permissionDecisionReason")
			if reason, _ := hso["permissionDecisionReason"].(string); !strings.Contains(reason, tc.marker) {
				t.Fatalf("reason 应说明无法安全改写 (%q): %q", tc.marker, reason)
			}
		})
	}
}

func TestPreToolUseRedactAllowsMCPObjectRewrite(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")
	e.PermissionMode = permissionModeBypassPermissions
	e.ToolName = "mcp__jira__create_issue"
	input := map[string]any{
		"summary": "token=[已脱敏:api_key]",
		"fields":  map[string]any{"labels": []any{"[已脱敏:api_key]"}},
	}
	hso := hookSpecific(t, decodeOutput(t,
		writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redactedToolInput(input, "***"))))
	if hso["permissionDecision"] != "allow" {
		t.Fatalf("MCP 对象改写应 allow: %v", hso)
	}
	want := `{"fields":{"labels":["***"]},"summary":"token=***"}`
	if got, _ := json.Marshal(hso["updatedInput"]); string(got) != want {
		t.Fatalf("updatedInput = %s，期望 %s", got, want)
	}
}

func TestPreToolUseRedactRejectsUnsafeInput(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		redacted json.RawMessage
		marker   string
	}{
		{"non-object-array", "mcp__jira__create_issue", json.RawMessage(`["a"]`), "JSON 对象"},
		{"non-object-string", "mcp__jira__create_issue", json.RawMessage(`"text"`), "JSON 对象"},
		{"unserializable", "mcp__jira__create_issue", nil, "序列化"},
		{"missing-tool-name", "", json.RawMessage(`{"command":"ls"}`), "tool_name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_use")
			e.PermissionMode = permissionModeBypassPermissions
			e.ToolName = tc.tool
			hso := hookSpecific(t, decodeOutput(t,
				writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, tc.redacted)))
			if hso["permissionDecision"] != "deny" {
				t.Fatalf("必须 deny: %v", hso)
			}
			assertOnlyKeys(t, hso, "hookEventName", "permissionDecision", "permissionDecisionReason")
			if reason, _ := hso["permissionDecisionReason"].(string); !strings.Contains(reason, tc.marker) {
				t.Fatalf("reason 应包含 %q: %q", tc.marker, reason)
			}
		})
	}
}

func TestPermissionRequestOnlyDenies(t *testing.T) {
	e := loadFixture(t, "permission_request")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-2"}, nil))
	assertOnlyKeys(t, out, "hookSpecificOutput")
	hso := hookSpecific(t, out)
	assertOnlyKeys(t, hso, "hookEventName", "decision")
	if hso["hookEventName"] != "PermissionRequest" {
		t.Fatalf("hookEventName = %v", hso["hookEventName"])
	}
	decision, ok := hso["decision"].(map[string]any)
	if !ok {
		t.Fatalf("decision 必须是对象: %v", hso["decision"])
	}
	assertOnlyKeys(t, decision, "behavior", "message")
	if decision["behavior"] != "deny" || decision["message"] != brandReason("命中策略规则：rule-2") {
		t.Fatalf("PermissionRequest deny 输出错误: %v", decision)
	}
	if _, ok := hso["permissionDecision"]; ok {
		t.Fatal("PermissionRequest 不应输出 permissionDecision")
	}
	assertEmptyOutput(t, e, runtime.Decision{})
	assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionRedact})
}

func TestUserPromptSubmitBlocksOnDeny(t *testing.T) {
	e := loadFixture(t, "user_prompt_submit")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-3"}, nil))
	assertOnlyKeys(t, out, "decision", "reason")
	if out["decision"] != "block" || out["reason"] != brandReason("命中策略规则：rule-3") {
		t.Fatalf("UserPromptSubmit block 输出错误: %v", out)
	}
	assertEmptyOutput(t, e, runtime.Decision{})
	assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionRedact})
}

func TestObserveOnlyEventsEmitNothing(t *testing.T) {
	decisions := []runtime.Decision{
		{},
		{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-4"},
		{Action: runtime.ActionRedact, Replacement: "***"},
	}
	for _, file := range []string{
		"session_start", "session_end", "post_tool_use", "pre_compact", "post_compact",
		"subagent_start", "subagent_stop", "stop", "interrupt",
	} {
		for _, d := range decisions {
			assertEmptyOutput(t, loadFixture(t, file), d)
		}
	}
}

func TestParseHookEventPreservesUnknownFields(t *testing.T) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(readFixture(t, "pre_tool_use"), &payload); err != nil {
		t.Fatal(err)
	}
	payload["x_axivow_unknown"] = json.RawMessage(`{"nested":[1,2,3]}`)
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("未知顶层字段不应导致解析失败: %v", err)
	}
	got, ok := e.Extra["x_axivow_unknown"]
	if !ok || string(got) != `{"nested":[1,2,3]}` {
		t.Fatalf("未知字段未按原值保留: %v", e.Extra)
	}
	if _, ok := e.Extra["tool_name"]; ok {
		t.Fatal("已知字段不应进入 Extra")
	}
	if e.ToolName != "Bash" {
		t.Fatalf("已知字段解析受影响: %q", e.ToolName)
	}
	// 未知字段只保留在 Extra/Raw 路径，不进入契约字段集。
	if _, ok := normalize(e).Fields["x_axivow_unknown"]; ok {
		t.Fatal("未知字段不应进入 RuntimeEvent.Fields")
	}
}

func TestParseHookEventRejectsMalformedInput(t *testing.T) {
	for _, payload := range []string{`{"hook_event_name":`, `[]`, `"text"`} {
		if _, err := parseHookEvent([]byte(payload)); err == nil {
			t.Fatalf("载荷 %q 应解析失败", payload)
		}
		// 解析失败后不得向 stdout 写任何内容（契约 §6 fail-open）：即使调用方
		// 误用零值事件，writeDecision 对未知事件名也保持空输出。
		var stdout bytes.Buffer
		if err := writeDecision(&stdout, HookEvent{}, runtime.Decision{Action: runtime.ActionDeny}, nil); err != nil {
			t.Fatal(err)
		}
		if stdout.Len() != 0 {
			t.Fatalf("解析失败后 stdout 应为空，实际 %q", stdout.String())
		}
	}
}

func TestRedactedToolInput(t *testing.T) {
	if got := redactedToolInput(nil, "***"); got != nil {
		t.Fatalf("nil 输入应返回 nil，得到 %s", got)
	}
	got := redactedToolInput(map[string]any{"command": "cat [已脱敏:api_key]"}, "***")
	var decoded map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil || decoded["command"] != "cat ***" {
		t.Fatalf("占位符未替换: %v (%v)", decoded, err)
	}
	if got := redactedToolInput(func() {}, ""); got != nil {
		t.Fatalf("无法序列化的值应返回 nil，得到 %s", got)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("写入失败") }

func TestWriteDecisionPropagatesWriteError(t *testing.T) {
	err := writeDecision(failingWriter{}, loadFixture(t, "pre_tool_use"),
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule-5"}, nil)
	if err == nil {
		t.Fatal("writer 失败时 writeDecision 应返回错误")
	}
}
