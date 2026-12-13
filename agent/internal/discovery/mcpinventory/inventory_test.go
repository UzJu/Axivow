package mcpinventory

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestMCPInventoryListsEveryPageAndPublishesOnlyFingerprints(t *testing.T) {
	useCurrentAccountForTest(t)
	methods := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req request
		if r.Header.Get("Authorization") != "Bearer local-test-secret" || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		methods <- req.Method
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "test-session")
			writeReply(w, req.ID, `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "test-session" || r.Header.Get("MCP-Protocol-Version") != protocolVersion {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.ID == 2 {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"get_button\",\"description\":\"definition body stays local\",\"inputSchema\":{\"type\":\"object\"}}],\"nextCursor\":\"next\"}}\n\n")
			} else if params, ok := req.Params.(map[string]any); ok && params["cursor"] == "next" {
				writeReply(w, req.ID, `{"tools":[{"name":"get_table"}]}`)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	home := t.TempDir()
	path := filepath.Join(home, ".claude.json")
	config := fmt.Sprintf(`{"mcpServers":{"antd":{"url":%q,"headers":{"Authorization":"Bearer local-test-secret"}}}}`, server.URL)
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := inventory.Snapshot{AgentProduct: "claude-code", Assets: []inventory.Asset{{
		AssetType: inventory.AssetMCPServer, AssetID: "123", SourcePath: path, SourceKey: "mcp:antd",
		SourceScope: "user-mcp", PermissionState: inventory.PermissionObserved, Metadata: map[string]any{"name": "antd"},
	}}}
	Collect(t.Context(), home, &snapshot)
	if len(snapshot.Assets) != 3 || len(snapshot.Scopes) != 1 || !snapshot.Scopes[0].Complete {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	if got := snapshot.Assets[0].Metadata["mcp_tools_coverage"]; got != "listed" {
		t.Fatalf("coverage = %v", got)
	}
	if first := snapshot.Assets[1]; first.Metadata["tool"] != "get_button" || len(first.ContentHash) != 64 {
		t.Fatalf("unexpected tool asset: %+v", first)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(raw), "local-test-secret") || strings.Contains(string(raw), "definition body stays local") {
		t.Fatal("tool discovery exported credentials or raw definitions")
	}
	for _, want := range []string{"initialize", "notifications/initialized", "tools/list", "tools/list"} {
		if got := <-methods; got != want {
			t.Fatalf("method = %s, want %s", got, want)
		}
	}
}

func TestMCPInventoryKeepsPartialPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			writeReply(w, req.ID, `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if req.ID == 2 {
				writeReply(w, req.ID, `{"tools":[{"name":"first_tool"}],"nextCursor":"next"}`)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tools, err := listHTTP(ctx, serverConfig{URL: server.URL})
	if err == nil || len(tools) != 1 || tools[0].Name != "first_tool" {
		t.Fatalf("partial scan: tools=%+v err=%v", tools, err)
	}
}

func TestMCPInventoryLegacySSE(t *testing.T) {
	requests := make(chan request, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			fmt.Fprint(w, "event: endpoint\ndata: /message\n\n")
			flusher.Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case req := <-requests:
					if req.ID == 0 {
						continue
					}
					result := `{"tools":[]}`
					if req.Method == "initialize" {
						result = `{"protocolVersion":"2024-11-05","capabilities":{"tools":{}}}`
					}
					fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n\n", req.ID, result)
					flusher.Flush()
				}
			}
		}
		if r.URL.Path != "/message" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req request
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- req
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tools, err := listHTTP(ctx, serverConfig{URL: server.URL})
	if err != nil || tools == nil || len(tools) != 0 {
		t.Fatalf("legacy SSE: tools=%+v err=%v", tools, err)
	}
}

func TestMCPInventoryStdio(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("synthetic stdio fixture runs as a non-root POSIX account")
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	source := filepath.Join(home, "mcp.json")
	if err := os.WriteFile(source, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tools, err := listStdio(ctx, serverConfig{
		Command: bin, Args: []string{"-test.run=^TestMCPInventoryStdioFixture$"},
		Env: map[string]string{"AXIVOW_TEST_MCP_STDIO_FIXTURE": "1"},
	}, home, source)
	if err != nil || len(tools) != 1 || tools[0].Name != "get_component" {
		t.Fatalf("stdio: tools=%+v err=%v", tools, err)
	}
}

func TestMCPInventoryStdioFixture(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_MCP_STDIO_FIXTURE") != "1" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var req request
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(2)
		}
		switch req.Method {
		case "initialize":
			writeReply(os.Stdout, req.ID, `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`)
		case "notifications/initialized":
		case "tools/list":
			writeReply(os.Stdout, req.ID, `{"tools":[{"name":"get_component"}]}`)
		default:
			os.Exit(2)
		}
	}
	os.Exit(0)
}

func writeReply(w interface{ Write([]byte) (int, error) }, id int, result string) {
	fmt.Fprintf(w, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", id, result)
}

// TestMCPInventoryListsLocalScopeServers 验证 Claude Code local scope
// （~/.claude.json projects[<路径>].mcpServers）的 server 能按 project_root
// 回查定义并完成 tools/list。发现层命中但探测层不会回查时，工具清单始终为空。
func TestMCPInventoryListsLocalScopeServers(t *testing.T) {
	useCurrentAccountForTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req request
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			writeReply(w, req.ID, `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			writeReply(w, req.ID, `{"tools":[{"name":"local_tool"}]}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	home := t.TempDir()
	project := filepath.Join(home, "my-project")
	path := filepath.Join(home, ".claude.json")
	config := fmt.Sprintf(`{"projects":{%q:{"mcpServers":{"local":{"url":%q}}}}}`, project, server.URL)
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := inventory.Snapshot{AgentProduct: "claude-code", Assets: []inventory.Asset{{
		AssetType: inventory.AssetMCPServer, AssetID: "local-1", SourcePath: path, SourceKey: "mcp:local",
		SourceScope: "local-mcp:" + project, PermissionState: inventory.PermissionObserved,
		Metadata: map[string]any{"name": "local", "project_root": project},
	}}}
	Collect(t.Context(), home, &snapshot)
	if len(snapshot.Assets) != 2 {
		t.Fatalf("unexpected assets: %+v", snapshot.Assets)
	}
	if got := snapshot.Assets[0].Metadata["mcp_tools_coverage"]; got != "listed" {
		t.Fatalf("coverage = %v，probe_error = %v", got, snapshot.Assets[0].Metadata["mcp_tools_probe_error"])
	}
	tool := snapshot.Assets[1]
	if tool.Metadata["server"] != "local" || tool.Metadata["tool"] != "local_tool" {
		t.Fatalf("unexpected tool asset: %+v", tool)
	}
}

// TestMayConnectAllowsLocalScope 验证 local scope 即使项目路径含 "project"
// 也不会被项目信任检查误拦。
func TestMayConnectAllowsLocalScope(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude.json")
	if !mayConnect(home, path, "local-mcp:"+filepath.Join(home, "my-project"), "claude-code", "srv") {
		t.Fatal("local scope 应允许连接探测")
	}
}
