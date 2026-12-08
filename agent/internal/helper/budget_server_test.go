package helper

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestHandleHookHonorsRequestBudget(t *testing.T) {
	home := t.TempDir()
	srv, _ := startTestHelper(t, Options{Home: home, Adapter: &hookTestAdapter{handled: new([]string)}})
	req := httptest.NewRequest(http.MethodPost, "/v1/hook",
		strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`))
	req.Header.Set("x-axivow-capability", srv.Capability())
	req.Header.Set("x-axivow-budget-ms", "400")
	start := time.Now()
	rec := httptest.NewRecorder()
	srv.http.Handler.ServeHTTP(rec, req)
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("helper 必须在请求预算内返回，实际 %v", elapsed)
	}
}

func TestJudgeBudgetClampRecordsGap(t *testing.T) {
	b := DeriveBudget(1500)
	judge, clamped := judgeBudgetFor(runtime.JudgmentSync{Enabled: true, TimeoutMS: 5000}, b)
	if !clamped || judge > b.JudgeDuration() {
		t.Fatalf("policy 5000ms 研判必须被截断到 %v，实际 %v clamped=%v", b.JudgeDuration(), judge, clamped)
	}
}

// Claude Code 预算按策略对齐后（15000ms 等待上限），策略声明的研判超时不再
// 被裁剪，慢模型研判可以完整执行并产生可执行的阻断决策。
func TestJudgeBudgetKeepsPolicyWhenAligned(t *testing.T) {
	b := DeriveBudget(16000)
	timeout, clamped := judgeBudgetFor(runtime.JudgmentSync{Enabled: true, TimeoutMS: 14950}, b)
	if clamped || timeout != b.JudgeDuration() {
		t.Fatalf("策略 14950ms 应完整生效，实际 %v clamped=%v budget=%+v", timeout, clamped, b)
	}
}

// slowHookAdapter 模拟大 payload 的 DLP/落盘耗时，用于验证预算从请求开始计时。
type slowHookAdapter struct {
	testAdapter
	delay time.Duration
}

func (a *slowHookAdapter) HandleHook(stdin io.Reader, _ io.Writer, _ runtime.PolicySource, _, _ string) error {
	_, _ = io.Copy(io.Discard, stdin)
	time.Sleep(a.delay)
	return nil
}

// 客户端预算已耗尽时不得继续写“已执行”决策：observe 下放行并记缺口。
func TestSlowHandlerAfterBudgetWritesNoDecision(t *testing.T) {
	ad := &slowHookAdapter{testAdapter: testAdapter{id: "claude-code"}, delay: 300 * time.Millisecond}
	srv, statePath := startTestHelper(t, Options{Adapter: ad})
	req := httptest.NewRequest(http.MethodPost, "/v1/hook",
		strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`))
	req.Header.Set("x-axivow-capability", srv.Capability())
	req.Header.Set("x-axivow-budget-ms", "200")
	rec := httptest.NewRecorder()
	srv.http.Handler.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "deny") {
		t.Fatalf("observe 下预算耗尽不得拒绝: %s", rec.Body.String())
	}
	records, _, err := runtime.ReadEventRecords(filepath.Join(filepath.Dir(statePath), "events.jsonl"), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" {
			t.Fatalf("客户端预算耗尽后不得写决策: %+v", rec)
		}
	}
}
