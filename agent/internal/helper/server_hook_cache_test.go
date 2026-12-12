package helper

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// countingAdapter returns a decision that embeds the payload, so the test can
// tell whether a cached decision was reused for a different body.
type countingAdapter struct {
	stubAdapter
	calls *int32
}

func (a countingAdapter) HandleHook(stdin io.Reader, stdout io.Writer, _ runtime.PolicySource, _, _ string) error {
	atomic.AddInt32(a.calls, 1)
	body, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	_, err = stdout.Write([]byte(`{"decision":"allow","body":` + string(body) + `}`))
	return err
}

func postWithRequestID(t *testing.T, srv *Server, requestID, body string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/v1/hook", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-axivow-capability", srv.Capability())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-request-id", requestID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// 同一 request-id 只有载荷完全相同才复用决策：客户端复用 id 发送不同 body
// 时必须重新处理，不能把旧结论套用到新事件上。
func TestHookDecisionCacheBindsRequestBody(t *testing.T) {
	var calls int32
	ad := countingAdapter{stubAdapter: stubAdapter{id: "claude-code"}, calls: &calls}
	srv, _ := startTestHelper(t, Options{Adapter: ad})

	requestID := fmt.Sprintf("cache-test-%d", time.Now().UnixNano())
	first := postWithRequestID(t, srv, requestID, `{"hook_event_name":"PreToolUse","n":1}`)
	if !strings.Contains(first, `"n":1`) {
		t.Fatalf("首次响应 = %q", first)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("首次请求调用次数 = %d，期望 1", got)
	}

	// 完全相同的重放才允许命中缓存。
	replay := postWithRequestID(t, srv, requestID, `{"hook_event_name":"PreToolUse","n":1}`)
	if replay != first {
		t.Fatalf("相同载荷重放应返回缓存决策: %q / %q", replay, first)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("相同载荷重放不应重算，调用次数 = %d", got)
	}

	// 相同 id、不同 body 必须重新处理并返回新决策。
	second := postWithRequestID(t, srv, requestID, `{"hook_event_name":"PreToolUse","n":2}`)
	if !strings.Contains(second, `"n":2`) {
		t.Fatalf("不同载荷不得复用旧决策: %q", second)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("不同载荷应重新处理，调用次数 = %d", got)
	}
}
