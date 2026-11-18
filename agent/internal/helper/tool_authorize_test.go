package helper

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func startToolAuthorizeBridge(t *testing.T, handler judgebridge.AuthorizeHandler) string {
	t.Helper()
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{Verdict: "benign"}, nil
		},
		AuthorizeHandler: handler,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home),
		judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestClassifyToolAction(t *testing.T) {
	cases := map[string]string{
		"Read":                      "read",
		"glob":                      "read",
		"Grep":                      "read",
		"List":                      "read",
		"View":                      "read",
		"Write":                     "write",
		"Edit":                      "write",
		"NotebookEdit":              "write",
		"Bash":                      "execute",
		"Shell":                     "execute",
		"Exec":                      "execute",
		"Terminal":                  "execute",
		"WebFetch":                  "data:egress",
		"Http":                      "data:egress",
		"Network":                   "data:egress",
		"curl":                      "data:egress",
		"mcp__server__do":           "execute",
		"mcp__github__search_code":  "read",
		"mcp:filesystem/read_file":  "read",
		"mcp__github__create_issue": "execute",
		"":                          "execute",
	}
	for tool, want := range cases {
		if got := classifyToolAction(tool); got != want {
			t.Errorf("classifyToolAction(%q) = %q，期望 %q", tool, got, want)
		}
	}
}

func TestExtractToolCallAcrossEnvelopes(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantTool string
		wantPath string
	}{
		{
			name:     "claude",
			raw:      `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`,
			wantTool: "Read",
			wantPath: "/tmp/a",
		},
		{
			name:     "kilocode",
			raw:      `{"event":"tool.execute.before","tool":"bash","args":{"command":"echo hi"}}`,
			wantTool: "bash",
		},
		{
			name:     "openclaw",
			raw:      `{"event_name":"before_tool_call","event":{"toolName":"read","params":{"path":"/tmp/b"}}}`,
			wantTool: "read",
			wantPath: "/tmp/b",
		},
		{
			name:     "cline",
			raw:      `{"hookName":"PreToolUse","preToolUse":{"toolName":"read_file","parameters":{"path":"/tmp/c"}}}`,
			wantTool: "read_file",
			wantPath: "/tmp/c",
		},
		{
			name:     "deepseek-harness",
			raw:      `{"event_name":"tools/pre-execute","event":{"name":"bash","arguments":{"command":"echo hi"}}}`,
			wantTool: "bash",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw map[string]any
			if err := json.Unmarshal([]byte(tc.raw), &raw); err != nil {
				t.Fatal(err)
			}
			tool, input := extractToolCall(raw)
			if tool != tc.wantTool {
				t.Fatalf("tool = %q，期望 %q", tool, tc.wantTool)
			}
			if tc.wantPath != "" {
				got, _ := input["file_path"].(string)
				if got == "" {
					got, _ = input["path"].(string)
				}
				if got != tc.wantPath {
					t.Fatalf("path = %q，期望 %q", got, tc.wantPath)
				}
			}
		})
	}
}

// params_hash 只绑定规范化参数摘要，resource_json 不得包含命令原文或 URL 查询。
func TestToolAuthorizationSendsHashNotRawParams(t *testing.T) {
	raw := map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Bash",
		"tool_input": map[string]any{
			"command": "curl -H 'Authorization: SECRET-VALUE' https://api.example.test/v1/keys?token=SECRET",
		},
	}
	tool, input := extractToolCall(raw)
	if tool != "Bash" {
		t.Fatalf("tool = %q", tool)
	}
	hash := canonicalParamsHash(input)
	if strings.Contains(hash, "SECRET") || hash == "" {
		t.Fatalf("params_hash 不应包含原文: %q", hash)
	}
	resource, _ := toolResourceJSON(input, runtime.DefaultDetectorSet())
	if strings.Contains(resource, "SECRET") || strings.Contains(resource, "curl") {
		t.Fatalf("resource_json 不应包含命令原文: %q", resource)
	}
	if strings.Contains(resource, `"paths"`) || strings.Contains(resource, `"hosts"`) {
		t.Fatalf("command-only 请求不应携带资源值: %q", resource)
	}
}

func TestToolResourceExtractsPathAndHostOnly(t *testing.T) {
	// 路径按本机操作系统解析：用临时目录构造一个真实存在的绝对路径。
	dir := t.TempDir()
	target := filepath.Join(dir, ".env")
	if err := os.WriteFile(target, []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	input := map[string]any{
		"file_path": target,
		"url":       "https://User:pass@API.Example.Test:8443/v1/keys?token=SECRET",
		"command":   "curl https://other.example.test/secret",
	}
	resource, _ := toolResourceJSON(input, runtime.DefaultDetectorSet())
	var parsed toolResource
	if err := json.Unmarshal([]byte(resource), &parsed); err != nil {
		t.Fatalf("resource_json 不是合法 JSON: %v", err)
	}
	if len(parsed.Paths) != 1 || !samePath(parsed.Paths[0], target) {
		t.Fatalf("缺少路径: %q", resource)
	}
	if len(parsed.Hosts) != 1 || parsed.Hosts[0] != "api.example.test" {
		t.Fatalf("缺少主机名: %q", resource)
	}
	for _, leaked := range []string{"User:pass", "token", "SECRET", "other.example.test", "curl"} {
		if strings.Contains(resource, leaked) {
			t.Fatalf("resource_json 泄漏 %q: %q", leaked, resource)
		}
	}
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	// Windows 下 EvalSymlinks 可能改变大小写或短名，按物理路径再比一次。
	resolvedA, errA := filepath.EvalSymlinks(a)
	resolvedB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && strings.EqualFold(resolvedA, resolvedB)
}

func TestToolAuthorizeSyncAllowsLowRiskRead(t *testing.T) {
	var calls atomic.Int32
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		calls.Add(1)
		if req.Action != "read" {
			t.Fatalf("action = %q，期望 read", req.Action)
		}
		return judgebridge.AuthorizeResponse{Effect: "allow", ReasonCode: "grant_matched"}, nil
	})
	raw := map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/tmp/a"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("allow 不应产生 deny 输出: %s", out)
	}
	if calls.Load() != 1 {
		t.Fatalf("authorize 调用次数 = %d，期望 1", calls.Load())
	}
}

func TestToolAuthorizeSyncExplicitDenyUsesNativeShape(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "deny", ReasonCode: "explicit_deny"}, nil
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("deny 输出不是有效 JSON: %s", out)
	}
	hso, _ := parsed["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" {
		t.Fatalf("Claude deny 形状错误: %s", out)
	}
	if !strings.Contains(string(out), "explicit_deny") {
		t.Fatalf("deny 原因缺少 reason_code: %s", out)
	}
}

func TestToolAuthorizeSyncUsesProductNativeDenyShape(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "deny", ReasonCode: "explicit_deny"}, nil
	})
	cases := []struct {
		product adapter.ProductID
		event   string
		want    string
	}{
		{"openclaw", "before_tool_call", `"block":true`},
		{"kilocode", "tool.execute.before", `"decision":"deny"`},
		{"cline", "PreToolUse", `"cancel":true`},
		{"deepseek-harness", "tools/pre-execute", `"action":"deny"`},
	}
	for _, tc := range cases {
		t.Run(string(tc.product), func(t *testing.T) {
			raw := map[string]any{"tool_name": "bash", "tool_input": map[string]any{"command": "echo hi"}}
			out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), tc.product,
				Envelope{EventName: tc.event}, raw, "inst-1")
			if len(out) == 0 || !strings.Contains(string(out), tc.want) {
				t.Fatalf("%s deny 形状错误，期望 %s: %s", tc.product, tc.want, out)
			}
		})
	}
}

func TestToolAuthorizeSyncRequireApprovalDenies(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "require_approval", ReasonCode: "high_risk_no_grant"}, nil
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if !strings.Contains(string(out), toolAuthReasonApprovalRequired) {
		t.Fatalf("require_approval 必须显式拒绝并标注 approval_required: %s", out)
	}
}

func TestToolAuthorizeSyncUnknownEffectFollowsFailureMatrix(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{}, nil
	})
	raw := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/tmp/a"}}

	// observe：未知 effect 不得拒绝，只记录缺口。
	observeSpool := filepath.Join(t.TempDir(), "events.jsonl")
	out := toolAuthorizeSync(context.Background(), Options{Home: home, SpoolPath: observeSpool}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("observe 下未知 effect 不得拒绝: %s", out)
	}
	assertCoverageGap(t, observeSpool, "hook_fallback_observe")

	// block + 显式 fail_closed：才拒绝。
	denySpool := filepath.Join(t.TempDir(), "events.jsonl")
	out = toolAuthorizeSyncDecision(context.Background(),
		Options{Home: home, SpoolPath: denySpool, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond, blockPolicyForTest(), "")
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("显式 fail_closed 下未知 effect 必须拒绝: %s", out)
	}
}

func TestToolAuthorizeSyncTimeoutHighRiskDenies(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}

	// observe 下超时必须放行并记录缺口。
	observeSpool := filepath.Join(t.TempDir(), "events.jsonl")
	if out := toolAuthorizeSyncWithTimeout(context.Background(), Options{Home: home, SpoolPath: observeSpool},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond); len(out) != 0 {
		t.Fatalf("observe 下授权超时不得拒绝: %s", out)
	}
	assertCoverageGap(t, observeSpool, "hook_fallback_observe")

	// 显式 fail_closed + block 才拒绝。
	denySpool := filepath.Join(t.TempDir(), "events.jsonl")
	out := toolAuthorizeSyncDecision(context.Background(),
		Options{Home: home, SpoolPath: denySpool, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond, blockPolicyForTest(), "")
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("超时的高风险工具在 fail_closed 下必须拒绝: %s", out)
	}
}

func TestToolAuthorizeSyncTimeoutLowRiskAllowsWithGap(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/tmp/a"}}
	out := toolAuthorizeSyncWithTimeout(context.Background(), Options{Home: home, SpoolPath: spool}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1", 50*time.Millisecond)
	if len(out) != 0 {
		t.Fatalf("内置只读工具在授权不可用时应放行: %s", out)
	}
	assertCoverageGap(t, spool, "tool_authorization_timeout_read_only_allowed")
}

// blockPolicyForTest 是 enforce 且 active 的本地策略。
func blockPolicyForTest() runtime.PolicyBundle {
	return runtime.PolicyBundle{Runtime: runtime.Policy{Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive}}
}

func TestToolAuthorizeSyncSkipsWithoutToolName(t *testing.T) {
	var calls atomic.Int32
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		calls.Add(1)
		return judgebridge.AuthorizeResponse{Effect: "deny"}, nil
	})
	raw := map[string]any{"prompt": "hello"}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("无 tool_name 的事件只观察: %s", out)
	}
	if calls.Load() != 0 {
		t.Fatal("无 tool_name 时不得调用授权")
	}
}

// 无可用桥（状态文件缺失）时按不可用处理：只读放行，高风险拒绝。
func TestToolAuthorizeSyncUnavailableBridgeFollowsFailureMatrix(t *testing.T) {
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}

	// 无桥 + 默认 observe：放行并记录缺口，不 deny。
	observeSpool := filepath.Join(t.TempDir(), "events.jsonl")
	if out := toolAuthorizeSync(context.Background(), Options{Home: t.TempDir(), SpoolPath: observeSpool},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1"); len(out) != 0 {
		t.Fatalf("observe 下桥缺失不得拒绝: %s", out)
	}
	assertCoverageGap(t, observeSpool, "hook_fallback_observe")

	// 无桥 + block + 显式 fail_closed：拒绝。
	denySpool := filepath.Join(t.TempDir(), "events.jsonl")
	out := toolAuthorizeSyncDecision(context.Background(),
		Options{Home: t.TempDir(), SpoolPath: denySpool, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond, blockPolicyForTest(), "")
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("桥缺失时显式 fail_closed 必须拒绝: %s", out)
	}
}

func TestNormalizeMCPToolNameVariants(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "claude-mcp-prefix",
			raw:  `{"tool_name":"mcp__github__search_code"}`,
			want: "mcp:github/search_code",
		},
		{
			name: "claude-server-object",
			raw:  `{"tool_name":"mcp__memory__search","mcp_server":{"name":"memory","source":"user"}}`,
			want: "mcp:memory/search",
		},
		{
			name: "cursor-server-name",
			raw:  `{"tool_name":"search_code","mcp_server_name":"github"}`,
			want: "mcp:github/search_code",
		},
		{
			name: "explicit-mcp-tool",
			raw:  `{"tool":"run","server":"custom","mcp_tool":"do_thing"}`,
			want: "mcp:custom/do_thing",
		},
		{
			name: "nested-event-server",
			raw:  `{"event":{"name":"read_file","server_name":"files"}}`,
			want: "mcp:files/read_file",
		},
		{
			name: "non-mcp",
			raw:  `{"tool_name":"Read"}`,
			want: "Read",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw map[string]any
			if err := json.Unmarshal([]byte(tc.raw), &raw); err != nil {
				t.Fatal(err)
			}
			tool, input := extractToolCall(raw)
			if got := normalizeMCPToolName(raw, input, tool); got != tc.want {
				t.Fatalf("normalizeMCPToolName = %q，期望 %q", got, tc.want)
			}
		})
	}
}

// data_classes 只来自路径与参数键名，不能把参数值原文带进 resource_json。
func TestToolResourceDataClassesWithoutRawValues(t *testing.T) {
	input := map[string]any{
		"file_path": "/home/dev/.ssh/id_rsa",
		"paths":     []any{"/home/dev/repo/main.go"},
		"api_key":   "SUPER-SECRET-VALUE",
		"email":     "dev@example.test",
	}
	resource, _ := toolResourceJSON(input, runtime.DefaultDetectorSet())
	for _, want := range []string{`"credential"`, `"source_code"`, `"personal"`} {
		if !strings.Contains(resource, want) {
			t.Fatalf("缺少数据分类 %s: %s", want, resource)
		}
	}
	for _, leaked := range []string{"SUPER-SECRET-VALUE", "dev@example.test"} {
		if strings.Contains(resource, leaked) {
			t.Fatalf("resource_json 泄漏参数值 %q: %s", leaked, resource)
		}
	}
}

func TestToolAuthorizeSyncSendsNormalizedMCPIdentify(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		return judgebridge.AuthorizeResponse{Effect: "allow", ReasonCode: "low_risk_read_only"}, nil
	})
	raw := map[string]any{
		"hook_event_name": "beforeMCPExecution",
		"tool_name":       "mcp__github__search_code",
		"tool_input":      map[string]any{"query": "SECRET-QUERY"},
		"mcp_server_name": "github",
		"url":             "https://mcp.example.test/github",
	}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "cursor",
		Envelope{EventName: "beforeMCPExecution"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("allow 不应产生 deny 输出: %s", out)
	}
	if got.ToolName != "mcp:github/search_code" {
		t.Fatalf("tool_name = %q，期望规范化 MCP 标识", got.ToolName)
	}
	if got.Action != "read" {
		t.Fatalf("action = %q，期望 read", got.Action)
	}
	if !strings.Contains(got.ResourceJSON, "mcp.example.test") {
		t.Fatalf("resource_json 缺少 MCP host: %s", got.ResourceJSON)
	}
	for _, leaked := range []string{"SECRET-QUERY", "query"} {
		if strings.Contains(got.ResourceJSON, leaked) || got.ParamsHash == leaked {
			t.Fatalf("授权请求泄漏参数原文 %q: %s", leaked, got.ResourceJSON)
		}
	}
}

func TestToolAuthorizeSyncClassifiesNetworkAsEgress(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		return judgebridge.AuthorizeResponse{Effect: "allow"}, nil
	})
	raw := map[string]any{
		"tool_name":  "WebFetch",
		"tool_input": map[string]any{"url": "https://api.example.test/v1?token=SECRET"},
	}
	_ = toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if got.Action != "data:egress" {
		t.Fatalf("action = %q，期望 data:egress", got.Action)
	}
	if strings.Contains(got.ResourceJSON, "SECRET") || strings.Contains(got.ResourceJSON, "token") {
		t.Fatalf("resource_json 泄漏 URL 查询: %s", got.ResourceJSON)
	}
}

// 授权请求只携带 DLP 分类标签；命令、口令、邮箱等原值不得出现在
// params_hash 或 resource_json 中。
func TestToolAuthorizeSyncSendsDLPClassesWithoutRawValues(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		return judgebridge.AuthorizeResponse{Effect: "allow", ReasonCode: "grant_matched"}, nil
	})
	raw := map[string]any{
		"tool_name": "Bash",
		"tool_input": map[string]any{
			"command":   "export GITHUB_TOKEN=ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
			"notes":     "contact alice@example.com password=SuperSecret123",
			"file_path": "/home/dev/repo/main.go",
		},
	}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("allow 不应产生 deny 输出: %s", out)
	}
	for _, want := range []string{`"credential"`, `"secret"`, `"personal"`, `"pii"`, `"source_code"`} {
		if !strings.Contains(got.ResourceJSON, want) {
			t.Fatalf("resource_json 缺少分类 %s: %s", want, got.ResourceJSON)
		}
	}
	for _, leaked := range []string{
		"ghp_", "alice@example.com", "SuperSecret123", "GITHUB_TOKEN",
	} {
		if strings.Contains(got.ResourceJSON, leaked) {
			t.Fatalf("resource_json 泄漏原值 %q: %s", leaked, got.ResourceJSON)
		}
	}
	if got.ParamsHash == "" || len(got.ParamsHash) != 64 {
		t.Fatalf("params_hash 应为 SHA-256 十六进制: %q", got.ParamsHash)
	}
	for _, leaked := range []string{"ghp_", "alice@example.com", "SuperSecret123"} {
		if strings.Contains(got.ParamsHash, leaked) {
			t.Fatalf("params_hash 泄漏原值 %q: %s", leaked, got.ParamsHash)
		}
	}
}

// DLP 关闭时不能猜测：data_classes 为空，并记录明确的覆盖缺口。
func TestToolAuthorizeSyncDLPUnavailableSendsNoClassesWithGap(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		return judgebridge.AuthorizeResponse{Effect: "allow", ReasonCode: "grant_matched"}, nil
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{
		"tool_name": "Read",
		"tool_input": map[string]any{
			"file_path": "/home/dev/.ssh/id_rsa",
			"notes":     "contact alice@example.com",
		},
	}
	_ = toolAuthorizeSync(context.Background(), Options{Home: home, SpoolPath: spool}, runtime.DetectorSet{},
		"claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if strings.Contains(got.ResourceJSON, `"data_classes":[`) {
		t.Fatalf("DLP 关闭时不得发送 data_classes: %s", got.ResourceJSON)
	}
	if !strings.Contains(got.ResourceJSON, `"data_classes_coverage":"not_collected"`) {
		t.Fatalf("DLP 关闭时必须显式声明 not_collected: %s", got.ResourceJSON)
	}
	for _, leaked := range []string{"alice@example.com", "notes"} {
		if strings.Contains(got.ResourceJSON, leaked) {
			t.Fatalf("resource_json 泄漏参数值 %q: %s", leaked, got.ResourceJSON)
		}
	}
	assertCoverageGap(t, spool, toolAuthGapDataClassification)
}

// Backend 对 credential/secret 的读取返回 require_approval 时，Agent 必须
// 显式拒绝，不能自行放行。
func TestToolAuthorizeSyncSensitiveReadDoesNotSelfAllow(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		return judgebridge.AuthorizeResponse{Effect: "require_approval", ReasonCode: "sensitive_data_no_grant"}, nil
	})
	raw := map[string]any{
		"tool_name":  "Read",
		"tool_input": map[string]any{"file_path": "/home/dev/.ssh/id_rsa"},
	}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if !strings.Contains(got.ResourceJSON, `"credential"`) {
		t.Fatalf("敏感路径应产生 credential 分类: %s", got.ResourceJSON)
	}
	if !strings.Contains(string(out), toolAuthReasonApprovalRequired) {
		t.Fatalf("require_approval 必须显式拒绝: %s", out)
	}
}

// params_hash 基于 canonical tool_input：相同输入稳定，字段顺序无关，值变化
// 必须改变摘要。
func TestCanonicalParamsHashStableAndInputSensitive(t *testing.T) {
	base := canonicalParamsHash(map[string]any{"command": "echo hi", "count": 1})
	reordered := canonicalParamsHash(map[string]any{"count": 1, "command": "echo hi"})
	if base != reordered {
		t.Fatalf("字段顺序不应改变 params_hash: %s vs %s", base, reordered)
	}
	if base == "" || len(base) != 64 {
		t.Fatalf("params_hash 应为 SHA-256 十六进制: %q", base)
	}
	if changed := canonicalParamsHash(map[string]any{"command": "echo bye", "count": 1}); changed == base {
		t.Fatal("命令变化必须改变 params_hash")
	}
	if changed := canonicalParamsHash(map[string]any{"command": "echo hi", "count": 2}); changed == base {
		t.Fatal("参数值变化必须改变 params_hash")
	}
}

func assertCoverageGap(t *testing.T, spool, reason string) {
	t.Helper()
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowCoverageGap") || !strings.Contains(string(data), reason) {
		t.Fatalf("spool 缺少覆盖缺口 %s: %s", reason, data)
	}
}

func TestToolAuthorizeSyncRequireApprovalWithIDDeniesForClaude(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{
			Effect:            "require_approval",
			ReasonCode:        "high_risk_no_grant",
			ApprovalRequestID: "approval-req-42",
		}, nil
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("deny 输出不是有效 JSON: %s", out)
	}
	hso, _ := parsed["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" || hso["hookEventName"] != "PreToolUse" {
		t.Fatalf("Claude 必须 deny，不能本地 ask 绕过后端 grant: %s", out)
	}
	message, _ := hso["permissionDecisionReason"].(string)
	if !strings.Contains(message, "approval-req-42") || !strings.Contains(message, "控制台") {
		t.Fatalf("deny 文案缺少审批请求 id 或控制台指引: %q", message)
	}
}

func TestToolAuthorizeSyncRequireApprovalWithIDDeniesForCodex(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{
			Effect:            "require_approval",
			ReasonCode:        "high_risk_no_grant",
			ApprovalRequestID: "approval-req-43",
		}, nil
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "codex",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("codex 输出不是有效 JSON: %s", out)
	}
	hso, _ := parsed["hookSpecificOutput"].(map[string]any)
	if hso["permissionDecision"] != "deny" {
		t.Fatalf("Codex 不支持 ask，必须输出 deny: %s", out)
	}
	if !strings.Contains(string(out), "approval-req-43") {
		t.Fatalf("Codex deny 原因必须包含请求 id: %s", out)
	}
}

func TestToolAuthorizeSyncRequireApprovalWithoutIDDoesNotAsk(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "require_approval", ReasonCode: "high_risk_no_grant"}, nil
	})
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if strings.Contains(string(out), `"permissionDecision":"ask"`) {
		t.Fatalf("没有 approval_request_id 时不能 ask: %s", out)
	}
	if !strings.Contains(string(out), `"permissionDecision":"deny"`) {
		t.Fatalf("没有 approval_request_id 时必须 deny: %s", out)
	}
}

// offline 下授权失败必须放行 + 缺口，即使显式 fail_closed。
func TestToolAuthorizeSyncOfflineAllowsWithGap(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSyncDecision(context.Background(),
		Options{Home: home, SpoolPath: spool, Offline: true, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond, blockPolicyForTest(), "")
	if len(out) != 0 {
		t.Fatalf("backend.offline 下授权失败不得拒绝: %s", out)
	}
	assertCoverageGap(t, spool, "offline_no_control_plane")
}

// 未知 MCP 工具不得因 basename 被当作只读；fail_closed 下必须走拒绝路径。
func TestMCPToolIsNeverReadOnly(t *testing.T) {
	for _, name := range []string{"mcp__github__search_code", "mcp:filesystem/read_file", "mcp__fs__get"} {
		if isBuiltinReadOnlyTool(name) {
			t.Fatalf("%q 不得被当作只读", name)
		}
	}
	if !isBuiltinReadOnlyTool("Read") {
		t.Fatal("内置只读工具仍应命中白名单")
	}

	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "mcp__fs__get", "tool_input": map[string]any{"path": "/tmp/a"}}
	out := toolAuthorizeSyncDecision(context.Background(),
		Options{Home: home, SpoolPath: spool, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
		runtime.DefaultDetectorSet(), "claude-code", Envelope{EventName: "PreToolUse"}, raw, "inst-1",
		50*time.Millisecond, blockPolicyForTest(), "")
	if len(out) == 0 {
		t.Fatal("fail_closed 下未知 MCP 工具授权失败必须拒绝")
	}
}
