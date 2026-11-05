package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testSecret 会被 DLP 的 secret.api_key 规则命中；任何 stdout 出现它即视为泄漏。
const testSecret = "sk-ant-api0123456789abcdef"

// writeDecisionJSON 调用 writeDecision 并返回 stdout 原始字节。
func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d); err != nil {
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
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：rule-1"}))
	assertOnlyKeys(t, out, "action", "message")
	if out["action"] != "block" || out["message"] != runtime.BrandReason("命中策略规则：rule-1") {
		t.Fatalf("deny 输出错误: %v", out)
	}

	emptyReason := decodeDecision(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}))
	message, _ := emptyReason["message"].(string)
	if message == "" {
		t.Fatalf("空 reason 必须使用非空兜底文案: %v", emptyReason)
	}

	// 只有 pre_tool_call 输出 block；pre_verify 即使 deny 也保持空输出。
	if got := writeDecisionJSON(t, loadFixture(t, "pre_verify"),
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule-2"}); len(got) != 0 {
		t.Fatalf("pre_verify 不得输出阻断 JSON: %q", got)
	}
}

// TestObserveEmitsNothing 断言除 pre_tool_call 外的所有事件在任何决策下都输出
// 空，pre_tool_call 的 allow 同样输出空。
func TestObserveEmitsNothing(t *testing.T) {
	decisions := []runtime.Decision{
		{},
		{Action: runtime.ActionAllow},
		{Action: runtime.ActionDeny, Reason: "rule-3"},
	}
	for _, name := range allFixtures {
		if name == eventPreToolCall {
			continue
		}
		e := loadFixture(t, name)
		for _, d := range decisions {
			if got := writeDecisionJSON(t, e, d); len(got) != 0 {
				t.Fatalf("%s 不得输出决策（decision=%+v），实际 %q", name, d, got)
			}
		}
	}
	pre := loadFixture(t, eventPreToolCall)
	for _, d := range []runtime.Decision{{}, {Action: runtime.ActionAllow}} {
		if got := writeDecisionJSON(t, pre, d); len(got) != 0 {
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
		runtime.Decision{Action: runtime.ActionDeny, Reason: "rule-4"}); err == nil {
		t.Fatal("deny 写入失败时应返回错误")
	}
}
