package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testSecret 会被内置 secret.api_key 规则命中；任何 stdout 出现它即视为泄漏。
const testSecret = "sk-ant-api0123456789abcdef"

// writeDecisionJSON 调用 writeDecision 并返回 stdout 原始字节。
func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision, args map[string]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d, args); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

// decodeDecision 解析 stdout 决策 JSON；空输出视为测试失败。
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

// assertOnlyKeys 断言输出对象只含指定键，避免夹带非契约字段。
func assertOnlyKeys(t *testing.T, out map[string]any, keys ...string) {
	t.Helper()
	if len(out) != len(keys) {
		t.Fatalf("输出键数量 %d，期望 %d: %v", len(out), len(keys), out)
	}
	for _, key := range keys {
		if _, ok := out[key]; !ok {
			t.Fatalf("输出缺少键 %q: %v", key, out)
		}
	}
}

// TestDecisionDeny 断言 pre_tool_call 的 deny 输出 Hermes 规范 block，且 message
// 永不为空。
func TestDecisionDeny(t *testing.T) {
	e := loadFixture(t, "pre_tool_call")
	out := decodeDecision(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-1"}, nil))
	assertOnlyKeys(t, out, "action", "message")
	if out["action"] != "block" || out["message"] != ruleexec.BrandReason("命中策略规则：rule-1") {
		t.Fatalf("deny 输出错误: %v", out)
	}

	emptyReason := decodeDecision(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}, nil))
	message, _ := emptyReason["message"].(string)
	if message == "" {
		t.Fatalf("空 reason 必须使用非空兜底文案: %v", emptyReason)
	}

	// 只有 pre_tool_call 输出 block；pre_verify 即使 deny 也保持空输出。
	if got := writeDecisionJSON(t, loadFixture(t, "pre_verify"),
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule-2"}, nil); len(got) != 0 {
		t.Fatalf("pre_verify 不得输出阻断 JSON: %q", got)
	}
}

// TestDecisionModifyUsesScrubbedArgs 断言 modify 输出基于脱敏后的完整对象，
// 不含测试密钥，且未改写的键原样保留。
func TestDecisionModifyUsesScrubbedArgs(t *testing.T) {
	e := loadFixture(t, "pre_tool_call")
	e.ToolInput = json.RawMessage(`{"command":"curl https://example.invalid?token=` + testSecret +
		`","timeout_ms":30,"offset":9007199254740993,"env":{"TOKEN":"` + testSecret + `"}}`)

	normalized := normalize(e, "inst-test")
	dlp := runtime.ScrubFieldsWithFor(runtime.DefaultDetectorSet(), productID, normalized.Fields)
	if _, ok := dlp.Fields["_axivow_dlp"]; ok {
		t.Fatal("DLP Fields 不应包含 _axivow_dlp；该元数据由 Task 5 的记录层添加")
	}
	args, ok := dlp.Fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("脱敏后的 tool_input 不是对象: %#v", dlp.Fields["tool_input"])
	}
	if offset, ok := args["offset"].(json.Number); !ok || offset.String() != "9007199254740993" {
		t.Fatalf("大整数未保留为 json.Number: %#v", args["offset"])
	}

	raw := writeDecisionJSON(t, e, runtime.Decision{
		Action: runtime.ActionRedact, RuleID: "redact-secrets", Replacement: "[REDACTED]",
	}, args)
	if strings.Contains(string(raw), testSecret) {
		t.Fatalf("stdout 泄漏测试密钥: %q", raw)
	}
	out := decodeDecision(t, raw)
	assertOnlyKeys(t, out, "action", "args")
	if out["action"] != "modify" {
		t.Fatalf("redact 应输出 modify: %v", out)
	}
	gotArgs, ok := out["args"].(map[string]any)
	if !ok {
		t.Fatalf("args 必须是对象: %#v", out["args"])
	}

	// 完整对象：未改写的键必须在输出中保留，不能只返回增量。
	if gotArgs["timeout_ms"] != float64(30) {
		t.Fatalf("modify 丢失未改写字段 timeout_ms: %#v", gotArgs)
	}
	env, ok := gotArgs["env"].(map[string]any)
	if !ok {
		t.Fatalf("env 必须是对象: %#v", gotArgs["env"])
	}
	token, ok := env["TOKEN"].(string)
	if !ok || !strings.Contains(token, "[已脱敏:secret.api_key]") {
		t.Fatalf("嵌套敏感字段未脱敏: %#v", gotArgs["env"])
	}
	command, _ := gotArgs["command"].(string)
	if !strings.Contains(command, "[已脱敏:secret.api_key]") {
		t.Fatalf("command 未脱敏: %q", command)
	}
	// 直接比较原始 stdout 中的 args JSON：经过 float64 解码再比较会掩盖精度丢失。
	wantArgs, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), string(wantArgs)) {
		t.Fatalf("modify args 应等于脱敏后的完整对象: %s", raw)
	}
	if !strings.Contains(string(raw), "9007199254740993") {
		t.Fatalf("大整数在 modify 输出中被改写: %s", raw)
	}

	// Task 5 会把 DLP 元数据以 Fields["_axivow_dlp"] 写入事件记录；这里验证该
	// 通道确实存在，同时 stdout 只输出工具参数，不夹带元数据。
	meta := dlp.Metadata(true)
	if meta == nil || meta["scrubbed"] != true {
		t.Fatalf("DLP 未产生 _axivow_dlp 元数据通道: %#v", meta)
	}
	categories, _ := meta["categories"].([]string)
	if !containsString(categories, "secret.api_key") {
		t.Fatalf("DLP 元数据缺少命中分类: %#v", meta)
	}
	if strings.Contains(string(raw), "_axivow_dlp") {
		t.Fatalf("stdout 不得夹带 Axivow 元数据字段: %q", raw)
	}
}

// TestDecisionModifyMissingTopLevelKeyDenies 断言调用方把增量误当完整对象时
// 降级为 block：原 tool_input 的顶层键必须全部出现在 args 中。
func TestDecisionModifyMissingTopLevelKeyDenies(t *testing.T) {
	e := loadFixture(t, "pre_tool_call")
	e.ToolInput = json.RawMessage(`{"command":"fixture-tool","timeout_ms":30}`)
	out := decodeDecision(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionRedact}, map[string]any{"command": "fixture-tool"}))
	assertOnlyKeys(t, out, "action", "message")
	if out["action"] != "block" || out["message"] != ruleexec.BrandReason(unsafeModifyMessage) {
		t.Fatalf("缺少顶层键的增量 args 必须降级为 block: %v", out)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestDecisionRedactNonObjectDenies 断言 redact 在 tool_input 非对象、为空或
// 无法生成合法 args 时一律输出非空 message 的 block。
func TestDecisionRedactNonObjectDenies(t *testing.T) {
	validArgs := map[string]any{"command": "fixture-tool"}
	cases := []struct {
		name      string
		toolInput json.RawMessage
		args      map[string]any
	}{
		{"array", json.RawMessage(`["a","b"]`), validArgs},
		{"string", json.RawMessage(`"text"`), validArgs},
		{"number", json.RawMessage(`42`), validArgs},
		{"null", json.RawMessage(`null`), validArgs},
		{"malformed-object", json.RawMessage(`{bad`), validArgs},
		{"missing-scrubbed-args", json.RawMessage(`{"command":"fixture-tool"}`), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := loadFixture(t, "pre_tool_call")
			e.ToolInput = tc.toolInput
			out := decodeDecision(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, tc.args))
			assertOnlyKeys(t, out, "action", "message")
			if out["action"] != "block" {
				t.Fatalf("无法安全改写时必须 block: %v", out)
			}
			message, _ := out["message"].(string)
			if message == "" {
				t.Fatalf("block.message 不能为空: %v", out)
			}
			if message != ruleexec.BrandReason(unsafeModifyMessage) {
				t.Fatalf("message = %q，期望固定文案 %q", message, ruleexec.BrandReason(unsafeModifyMessage))
			}
		})
	}
}

// TestObserveEmitsNothing 断言除 pre_tool_call 外的所有事件在任何决策下都输出
// 空，pre_tool_call 的 allow/无规则同样输出空。
func TestObserveEmitsNothing(t *testing.T) {
	decisions := []runtime.Decision{
		{},
		{Action: runtime.ActionAllow},
		{Action: runtime.ActionDeny, Reason: "rule-3"},
		{Action: runtime.ActionRedact, Replacement: "***"},
	}
	args := map[string]any{"command": "fixture-tool"}
	for _, name := range allFixtures {
		if name == eventPreToolCall {
			continue
		}
		e := loadFixture(t, name)
		for _, d := range decisions {
			if got := writeDecisionJSON(t, e, d, args); len(got) != 0 {
				t.Fatalf("%s 不得输出决策（decision=%+v），实际 %q", name, d, got)
			}
		}
	}
	pre := loadFixture(t, eventPreToolCall)
	for _, d := range []runtime.Decision{{}, {Action: runtime.ActionAllow}} {
		if got := writeDecisionJSON(t, pre, d, args); len(got) != 0 {
			t.Fatalf("pre_tool_call allow 应输出空，实际 %q", got)
		}
	}
}

// failingWriter 在写入时返回错误，用于确认 writeDecision 不吞掉 I/O 失败。
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestDecisionWriterError 断言 stdout 写入失败时返回错误，由调用方决定
// fail-open/fail-closed。
func TestDecisionWriterError(t *testing.T) {
	e := loadFixture(t, "pre_tool_call")
	if err := writeDecision(failingWriter{}, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule-4"}, nil); err == nil {
		t.Fatal("deny 写入失败时应返回错误")
	}
	if err := writeDecision(failingWriter{}, e,
		runtime.Decision{Action: runtime.ActionRedact}, map[string]any{"command": "ls"}); err == nil {
		t.Fatal("modify 写入失败时应返回错误")
	}
}
