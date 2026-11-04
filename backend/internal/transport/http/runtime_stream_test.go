package httptransport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// TestSessionStreamCursorValidation 覆盖 Last-Event-ID 优先级与游标校验：
// 浏览器重连的旧数字 ID 仍可续传，畸形或跨会话游标必须 400，不能被当成
// “没有新事件”。
func TestSessionStreamCursorValidation(t *testing.T) {
	handler, store, _ := newTestServer(t)
	ctx := context.Background()
	orgID, endpointID := seedAlertTestData(t, store)
	t0 := time.Now().UTC().Add(-time.Hour)
	base := runtime.Event{
		InstallationID: "inst-stream", EndpointID: endpointID, AgentProduct: "deepseek-harness",
		Surface: "unknown", OSUserID: "1000", AgentInstanceID: "dsh-stream",
		NativeSessionID: "sess-stream", SessionIDSource: "native",
	}
	first := base
	first.EventID, first.Sequence, first.NativeEventName, first.ObservedAt = "s1", 1, "tool/call", t0
	second := base
	second.EventID, second.Sequence, second.NativeEventName, second.ObservedAt = "s2", 2, "tool/result", t0.Add(time.Second)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{first, second}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	sessionID := sessions[0].ID

	cookie, _ := loginForTest(t, handler, "admin", "123456")
	do := func(query, lastEventID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/stream"+query, nil)
		req.AddCookie(cookie)
		if lastEventID != "" {
			req.Header.Set("Last-Event-ID", lastEventID)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("", "not-a-cursor"); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed cursor status=%d body=%s", rec.Code, rec.Body.String())
	}
	foreign, err := runtime.EncodeSessionCursor("00000000-0000-4000-8000-0000000000aa", time.Now(), 1, "00000000-0000-4000-8000-0000000000bb")
	if err != nil {
		t.Fatal(err)
	}
	if rec := do("?cursor="+foreign, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("foreign cursor status=%d body=%s", rec.Code, rec.Body.String())
	}

	// active Session 的 SSE 会持续轮询；用真实服务器 + 有界读取，避免测试
	// 阻塞在 handler 的 ticker 上。
	server := httptest.NewServer(handler)
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/v1/sessions/"+sessionID+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	req.Header.Set("Last-Event-ID", "0")
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy numeric cursor status=%d", resp.StatusCode)
	}
	data, _ := io.ReadAll(resp.Body)
	body := string(data)
	if !strings.Contains(body, "event: runtime-event") {
		t.Fatalf("legacy cursor did not continue the stream: %s", body)
	}
	// 新发出的 SSE id 必须是可以再次解析的游标，而不是裸 sequence。
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "id: ") {
			continue
		}
		token := strings.TrimSpace(strings.TrimPrefix(line, "id: "))
		var cursor runtime.SessionCursor
		decoded, err := runtime.DecodeSessionCursor(token, sessionID)
		if err != nil {
			t.Fatalf("emitted id is not a cursor: %q (%v)", token, err)
		}
		cursor = decoded
		if cursor.Seq == 0 {
			t.Fatalf("cursor seq missing: %+v", cursor)
		}
	}
}
