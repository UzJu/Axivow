package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// Manager 未配置时接口必须明确返回 503，而不是 404 或空响应。
func TestSandboxEndpointsReturn503WithoutManager(t *testing.T) {
	s := &server{}
	cases := map[string]http.HandlerFunc{
		"sandboxes":       s.handleListSandboxes,
		"workers":         s.handleSandboxWorkers,
		"egress-policies": s.handleListSandboxEgressPolicies,
	}
	for name, handler := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
		handler(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: 期望 503，实际 %d", name, rec.Code)
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: 响应不是 JSON: %v", name, err)
		}
		if body.Code != "sandbox_manager_unavailable" {
			t.Fatalf("%s: 期望 sandbox_manager_unavailable，实际 %q", name, body.Code)
		}
	}
}

// pagedSandboxAPI 只实现控制台子资源列表，其余方法由内嵌接口占位。
type pagedSandboxAPI struct {
	SandboxAPI
	err error

	executions  protocol.Page[protocol.Execution]
	events      protocol.Page[protocol.LifecycleEvent]
	network     protocol.Page[protocol.NetworkEvent]
	files       protocol.FilePage
	cursor      string
	limit       int
	filesPath   string
	filesOffset int
	filesLimit  int
}

func (f *pagedSandboxAPI) ListExecutions(_ context.Context, _, _ string, cursor string, limit int) (protocol.Page[protocol.Execution], error) {
	f.cursor, f.limit = cursor, limit
	return f.executions, f.err
}

func (f *pagedSandboxAPI) ListEvents(_ context.Context, _, _ string, cursor string, limit int) (protocol.Page[protocol.LifecycleEvent], error) {
	f.cursor, f.limit = cursor, limit
	return f.events, f.err
}

func (f *pagedSandboxAPI) ListNetworkEvents(_ context.Context, _, _ string, cursor string, limit int) (protocol.Page[protocol.NetworkEvent], error) {
	f.cursor, f.limit = cursor, limit
	return f.network, f.err
}

func (f *pagedSandboxAPI) ListFiles(_ context.Context, _, _, dir string, offset, limit int) (protocol.FilePage, error) {
	f.filesPath, f.filesOffset, f.filesLimit = dir, offset, limit
	return f.files, f.err
}

func decodeListBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	return body
}

func TestSandboxExecutionsForwardCursorAndReturnEnvelope(t *testing.T) {
	api := &pagedSandboxAPI{executions: protocol.Page[protocol.Execution]{
		Items:      []protocol.Execution{{ID: "exec-1"}},
		NextCursor: "next-token",
	}}
	s := &server{sandboxes: api}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sb-1/executions?limit=10&cursor=abc", nil)
	req.SetPathValue("id", "sb-1")
	rec := httptest.NewRecorder()
	s.handleSandboxExecutions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rec.Code)
	}
	if api.cursor != "abc" || api.limit != 10 {
		t.Fatalf("游标/limit 未透传：cursor=%q limit=%d", api.cursor, api.limit)
	}
	body := decodeListBody(t, rec)
	if body["next_cursor"] != "next-token" {
		t.Fatalf("next_cursor 未返回：%v", body["next_cursor"])
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items 不符合预期：%v", body["items"])
	}
}

func TestSandboxSubresourceListsReturnCursorEnvelope(t *testing.T) {
	api := &pagedSandboxAPI{
		events:  protocol.Page[protocol.LifecycleEvent]{Items: []protocol.LifecycleEvent{{ID: 3, Event: "started"}}},
		network: protocol.Page[protocol.NetworkEvent]{Items: []protocol.NetworkEvent{{ID: 4, Host: "example.com"}}, NextCursor: "net-next"},
	}
	cases := []struct {
		name    string
		handler http.HandlerFunc
		next    any
	}{
		{"events", (&server{sandboxes: api}).handleSandboxEvents, nil},
		{"network-events", (&server{sandboxes: api}).handleSandboxNetworkEvents, "net-next"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sb-1/"+tc.name, nil)
		req.SetPathValue("id", "sb-1")
		rec := httptest.NewRecorder()
		tc.handler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: 期望 200，实际 %d", tc.name, rec.Code)
		}
		body := decodeListBody(t, rec)
		if _, ok := body["items"]; !ok {
			t.Fatalf("%s: 缺少 items", tc.name)
		}
		// 没有下一页时 writeList 输出 null，保持与其它 cursor 列表一致。
		if got, ok := body["next_cursor"]; !ok || got != tc.next {
			t.Fatalf("%s: next_cursor 期望 %v，实际 %v", tc.name, tc.next, got)
		}
	}
}

func TestSandboxListInvalidCursorMaps400(t *testing.T) {
	api := &pagedSandboxAPI{err: protocol.ErrInvalidCursor}
	s := &server{sandboxes: api}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sb-1/executions?cursor=broken", nil)
	req.SetPathValue("id", "sb-1")
	rec := httptest.NewRecorder()
	s.handleSandboxExecutions(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d", rec.Code)
	}
	if body := decodeListBody(t, rec); body["code"] != "invalid_cursor" {
		t.Fatalf("期望 invalid_cursor，实际 %v", body["code"])
	}
}

func TestSandboxFilesForwardOffsetAndReturnTotal(t *testing.T) {
	api := &pagedSandboxAPI{files: protocol.FilePage{
		Items: []protocol.FileEntry{{Path: "/workspace/a.txt", Name: "a.txt"}},
		Total: 42,
	}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sb-1/files?path=/workspace&offset=20&limit=10", nil)
	req.SetPathValue("id", "sb-1")
	rec := httptest.NewRecorder()
	(&server{sandboxes: api}).handleSandboxFiles(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rec.Code)
	}
	if api.filesPath != "/workspace" || api.filesOffset != 20 || api.filesLimit != 10 {
		t.Fatalf("文件分页参数未透传：path=%q offset=%d limit=%d", api.filesPath, api.filesOffset, api.filesLimit)
	}
	body := decodeListBody(t, rec)
	if body["total"] != float64(42) {
		t.Fatalf("total 应为 42，实际 %v", body["total"])
	}
}

func TestSandboxListLimitDefaultsAndCaps(t *testing.T) {
	api := &pagedSandboxAPI{}
	cases := []struct {
		target string
		want   int
	}{
		{"/api/v1/sandboxes/sb-1/executions", 50},
		{"/api/v1/sandboxes/sb-1/events?limit=1000", 200},
		{"/api/v1/sandboxes/sb-1/network-events?limit=0", 50},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		req.SetPathValue("id", "sb-1")
		rec := httptest.NewRecorder()
		(&server{sandboxes: api}).handleSandboxNetworkEvents(rec, req)
		if api.limit != tc.want {
			t.Fatalf("%s: limit 期望 %d，实际 %d", tc.target, tc.want, api.limit)
		}
	}
}
