package modsbridge

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func startTestBridge(t *testing.T, sink func(event string, payload []byte)) *Server {
	t.Helper()
	return startTestBridgeWithOptions(t, Options{Sink: sink})
}

func startTestBridgeWithOptions(t *testing.T, opts Options) *Server {
	t.Helper()
	srv, err := Start(opts)
	if err != nil {
		t.Fatalf("启动桥接失败: %v", err)
	}
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Errorf("关闭桥接失败: %v", err)
		}
	})
	return srv
}

func postEvent(t *testing.T, srv *Server, event string, body []byte, setAuth func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/"+event, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if setAuth != nil {
		setAuth(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求桥接失败: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func withCapability(srv *Server) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(capabilityHeader, srv.Capability()) }
}

func withBearer(srv *Server) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(authorizationHeader, "Bearer "+srv.Capability()) }
}

func TestStartBindsLoopbackAndReportsActualURL(t *testing.T) {
	srv := startTestBridge(t, nil)
	u, err := url.Parse(srv.URL())
	if err != nil {
		t.Fatalf("URL 无效: %v", err)
	}
	if u.Scheme != "http" {
		t.Fatalf("期望 http，得到 %q", u.Scheme)
	}
	if u.Path != ModsPath {
		t.Fatalf("期望路径 %s，得到 %q", ModsPath, u.Path)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		t.Fatalf("桥接必须绑定 loopback，得到 %q", host)
	}
	if u.Port() == "" || u.Port() == "0" {
		t.Fatalf("URL 应返回系统分配的实际端口，得到 %q", u.Port())
	}
	if strings.TrimSpace(srv.Capability()) == "" {
		t.Fatal("空 capability 应自动生成")
	}
}

func TestStartRejectsNonLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "192.0.2.1:0", "[::]:0"} {
		if _, err := Start(Options{Addr: addr}); err == nil {
			t.Fatalf("地址 %q 应被拒绝", addr)
		}
	}
}

func TestRequestWithCapabilityHeaderReachesSink(t *testing.T) {
	received := make(chan event, 1)
	srv := startTestBridge(t, func(name string, payload []byte) {
		received <- event{name: name, payload: payload}
	})
	body := []byte(`{"session_id":"s-1","hook":"session.start"}`)
	resp := postEvent(t, srv, "session.start", body, withCapability(srv))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("期望 202，得到 %d", resp.StatusCode)
	}
	select {
	case ev := <-received:
		if ev.name != "session.start" {
			t.Fatalf("事件名不符: %q", ev.name)
		}
		if !json.Valid(ev.payload) || !strings.Contains(string(ev.payload), "s-1") {
			t.Fatalf("payload 不符: %s", ev.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Sink 未在超时内收到事件")
	}
}

func TestRequestWithBearerAuthorizationReachesSink(t *testing.T) {
	received := make(chan event, 1)
	srv := startTestBridge(t, func(name string, payload []byte) {
		received <- event{name: name, payload: payload}
	})
	resp := postEvent(t, srv, "turn.start", []byte(`{}`), withBearer(srv))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("期望 202，得到 %d", resp.StatusCode)
	}
	select {
	case ev := <-received:
		if ev.name != "turn.start" {
			t.Fatalf("事件名不符: %q", ev.name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Sink 未在超时内收到事件")
	}
}

func TestMissingOrWrongCapabilityRejected(t *testing.T) {
	var calls int
	srv := startTestBridge(t, func(string, []byte) { calls++ })

	for name, auth := range map[string]func(*http.Request){
		"missing":            nil,
		"wrong header":       func(r *http.Request) { r.Header.Set(capabilityHeader, "mods-wrong") },
		"wrong bearer":       func(r *http.Request) { r.Header.Set(authorizationHeader, "Bearer mods-wrong") },
		"malformed auth":     func(r *http.Request) { r.Header.Set(authorizationHeader, "Basic abc") },
		"empty bearer token": func(r *http.Request) { r.Header.Set(authorizationHeader, "Bearer ") },
	} {
		resp := postEvent(t, srv, "session.start", []byte(`{}`), auth)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s: 期望 401，得到 %d", name, resp.StatusCode)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("未认证请求不应进入 Sink，实际调用 %d 次", calls)
	}
}

func TestUnknownEventRejected(t *testing.T) {
	var calls int
	srv := startTestBridge(t, func(string, []byte) { calls++ })
	resp := postEvent(t, srv, "agent.hacked", []byte(`{}`), withCapability(srv))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知事件期望 404，得到 %d", resp.StatusCode)
	}
	resp = postEvent(t, srv, "session/start", []byte(`{}`), withCapability(srv))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("多段路径期望 404，得到 %d", resp.StatusCode)
	}
	time.Sleep(50 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("未知事件不应进入 Sink，实际调用 %d 次", calls)
	}
}

func TestPlannedEventAccepted(t *testing.T) {
	received := make(chan string, 1)
	srv := startTestBridge(t, func(name string, _ []byte) { received <- name })
	resp := postEvent(t, srv, "agent.spawn", []byte(`{}`), withCapability(srv))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("planned 事件应被接受，得到 %d", resp.StatusCode)
	}
	select {
	case name := <-received:
		if name != "agent.spawn" {
			t.Fatalf("事件名不符: %q", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Sink 未收到 planned 事件")
	}
}

func TestOversizedBodyRejected(t *testing.T) {
	var calls int
	srv := startTestBridge(t, func(string, []byte) { calls++ })
	body := bytes.Repeat([]byte("a"), int(MaxModsBodyBytes)+1)
	resp := postEvent(t, srv, "session.start", body, withCapability(srv))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限 body 期望 413，得到 %d", resp.StatusCode)
	}
	time.Sleep(50 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("超限 body 不应进入 Sink，实际调用 %d 次", calls)
	}
}

func TestInvalidJSONRejected(t *testing.T) {
	srv := startTestBridge(t, nil)
	resp := postEvent(t, srv, "session.start", []byte("not-json"), withCapability(srv))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 JSON 期望 400，得到 %d", resp.StatusCode)
	}
}

func TestNonPostRejected(t *testing.T) {
	srv := startTestBridge(t, nil)
	req, err := http.NewRequest(http.MethodGet, srv.URL()+"/session.start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(capabilityHeader, srv.Capability())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET 期望 405，得到 %d", resp.StatusCode)
	}
	if resp.Header.Get("Allow") != http.MethodPost {
		t.Fatalf("Allow 头不符: %q", resp.Header.Get("Allow"))
	}
}

func TestQueueBackpressureReturns503(t *testing.T) {
	block := make(chan struct{})
	srv := startTestBridge(t, func(string, []byte) { <-block })
	t.Cleanup(func() { close(block) })

	var got503 bool
	for i := 0; i < eventQueueSize+8; i++ {
		resp := postEvent(t, srv, "session.start", []byte(`{}`), withCapability(srv))
		if resp.StatusCode == http.StatusServiceUnavailable {
			got503 = true
			break
		}
	}
	if !got503 {
		t.Fatal("Sink 阻塞且队列满时应返回 503")
	}
	if stats := srv.Stats(); stats.RejectedQueueFull == 0 {
		t.Fatalf("队列满丢弃计数应可观察: %+v", stats)
	}
}

func TestQueueByteBudgetReturns503(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := startTestBridgeWithOptions(t, Options{
		Sink:          func(string, []byte) { started <- struct{}{}; <-release },
		QueueMaxBytes: 1 << 20,
	})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	// 合法 JSON，约 700 KiB；总量超过 1 MiB 预算时第二条必须被拒绝。
	body := []byte(`{"pad":"` + strings.Repeat("x", 700<<10) + `"}`)
	if resp := postEvent(t, srv, "session.start", body, withCapability(srv)); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("第一条: %d", resp.StatusCode)
	}
	<-started
	resp := postEvent(t, srv, "session.start", body, withCapability(srv))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("超出字节预算应 503，实际 %d", resp.StatusCode)
	}
	stats := srv.Stats()
	if stats.RejectedQueueBytes == 0 {
		t.Fatalf("RejectedQueueBytes 未计数: %+v", stats)
	}
	if stats.RejectedQueueFull == 0 {
		t.Fatalf("RejectedQueueFull 也应计数: %+v", stats)
	}
}

func TestQueueByteBudgetReleasesBytesAfterSink(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := startTestBridgeWithOptions(t, Options{
		Sink:          func(string, []byte) { started <- struct{}{}; <-release },
		QueueMaxBytes: 1 << 20,
	})
	body := []byte(`{"pad":"` + strings.Repeat("x", 700<<10) + `"}`)
	if resp := postEvent(t, srv, "session.start", body, withCapability(srv)); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("第一条: %d", resp.StatusCode)
	}
	<-started
	close(release)
	// Sink 返回并释放字节后，同一大小的下一条应重新被接受。
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp := postEvent(t, srv, "turn.start", body, withCapability(srv))
		if resp.StatusCode == http.StatusAccepted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Sink 释放后仍被拒绝: %d", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStatsCountsAcceptedAndRejected(t *testing.T) {
	srv := startTestBridge(t, nil)
	resp := postEvent(t, srv, "session.start", []byte(`{}`), withCapability(srv))
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("期望 202，得到 %d", resp.StatusCode)
	}
	postEvent(t, srv, "session.start", []byte(`{}`), nil)
	postEvent(t, srv, "not.an.event", []byte(`{}`), withCapability(srv))
	stats := srv.Stats()
	if stats.Accepted == 0 {
		t.Fatalf("Accepted 计数应为正: %+v", stats)
	}
	if stats.RejectedUnauthorised == 0 || stats.RejectedUnknownEvent == 0 {
		t.Fatalf("拒绝计数应可观察: %+v", stats)
	}
}

func TestSaveStateRoundTripsServerURL(t *testing.T) {
	srv := startTestBridge(t, nil)
	path := t.TempDir() + "/mods-state.json"
	if err := srv.SaveState(path); err != nil {
		t.Fatalf("保存 state 失败: %v", err)
	}
	state, err := LoadState(path)
	if err != nil {
		t.Fatalf("读取 state 失败: %v", err)
	}
	if state.URL != srv.URL() || state.Capability != srv.Capability() {
		t.Fatalf("state 与运行中桥接不一致: %+v", state)
	}
}

func explainRequest(t *testing.T, srv *Server, body []byte, auth func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+"/explain", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != nil {
		auth(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求归因失败: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestExplainReturnsMatchedBlockRule(t *testing.T) {
	var got ExplainRequest
	srv := startTestBridgeWithOptions(t, Options{
		Explain: func(req ExplainRequest) ExplainResult {
			got = req
			return ExplainResult{
				Blocked: true, Enforced: true,
				RuleID:  "block-api-deepseek-com-443",
				Message: "请求已被 Axivow 模型访问策略拦截：api.deepseek.com:443（规则 block-api-deepseek-com-443）。",
			}
		},
	})
	body, err := json.Marshal(ExplainRequest{Host: "api.deepseek.com", Port: 443, Product: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	resp := explainRequest(t, srv, body, withCapability(srv))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d", resp.StatusCode)
	}
	var result ExplainResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if !result.Blocked || !result.Enforced || result.RuleID != "block-api-deepseek-com-443" {
		t.Fatalf("归因结果 = %+v", result)
	}
	if result.Message != "请求已被 Axivow 模型访问策略拦截：api.deepseek.com:443（规则 block-api-deepseek-com-443）。" {
		t.Fatalf("拦截文案未透传: %q", result.Message)
	}
	if got.Host != "api.deepseek.com" || got.Port != 443 || got.Product != "claude-code" {
		t.Fatalf("请求未原样传入: %+v", got)
	}
}

func TestExplainRequiresCapability(t *testing.T) {
	srv := startTestBridgeWithOptions(t, Options{
		Explain: func(ExplainRequest) ExplainResult { return ExplainResult{Blocked: true} },
	})
	resp := explainRequest(t, srv, []byte(`{"host":"api.deepseek.com"}`), nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺少 capability 时应 401，得到 %d", resp.StatusCode)
	}
}

func TestExplainUnavailableWithoutWiring(t *testing.T) {
	srv := startTestBridge(t, nil)
	body, _ := json.Marshal(ExplainRequest{Host: "api.deepseek.com"})
	resp := explainRequest(t, srv, body, withCapability(srv))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未装配 Explain 时应 404，得到 %d", resp.StatusCode)
	}
}
