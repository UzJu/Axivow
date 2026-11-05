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
		"Read":            "read",
		"glob":            "read",
		"Grep":            "read",
		"List":            "read",
		"View":            "read",
		"Write":           "write",
		"Edit":            "write",
		"NotebookEdit":    "write",
		"Bash":            "execute",
		"Shell":           "execute",
		"Exec":            "execute",
		"Terminal":        "execute",
		"WebFetch":        "network",
		"Http":            "network",
		"Network":         "network",
		"curl":            "network",
		"mcp__server__do": "execute",
		"":                "execute",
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
	resource := toolResourceJSON(input)
	if strings.Contains(resource, "SECRET") || strings.Contains(resource, "curl") {
		t.Fatalf("resource_json 不应包含命令原文: %q", resource)
	}
	if resource != "{}" {
		t.Fatalf("command-only 请求不应携带资源值: %q", resource)
	}
}

func TestToolResourceExtractsPathAndHostOnly(t *testing.T) {
	input := map[string]any{
		"file_path": "/home/dev/project/.env",
		"url":       "https://User:pass@API.Example.Test:8443/v1/keys?token=SECRET",
		"command":   "curl https://other.example.test/secret",
	}
	resource := toolResourceJSON(input)
	if !strings.Contains(resource, "/home/dev/project/.env") {
		t.Fatalf("缺少路径: %q", resource)
	}
	if !strings.Contains(resource, `"api.example.test"`) {
		t.Fatalf("缺少主机名: %q", resource)
	}
	for _, leaked := range []string{"User", "pass", "token", "SECRET", "other.example.test", "curl"} {
		if strings.Contains(resource, leaked) {
			t.Fatalf("resource_json 泄漏 %q: %q", leaked, resource)
		}
	}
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
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, "claude-code",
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
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, "claude-code",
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
			out := toolAuthorizeSync(context.Background(), Options{Home: home}, tc.product,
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
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if !strings.Contains(string(out), toolAuthReasonApprovalRequired) {
		t.Fatalf("require_approval 必须显式拒绝并标注 approval_required: %s", out)
	}
}

func TestToolAuthorizeSyncUnknownEffectDeniesHighRisk(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{}, nil
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/tmp/a"}}
	out := toolAuthorizeSync(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("未知 effect 必须 fail-closed: %s", out)
	}
	assertCoverageGap(t, spool, toolAuthGapInvalidResponse)
}

func TestToolAuthorizeSyncTimeoutHighRiskDenies(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSyncWithTimeout(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1", 50*time.Millisecond)
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("超时的高风险工具必须拒绝: %s", out)
	}
	assertCoverageGap(t, spool, toolAuthGapUnavailable)
}

func TestToolAuthorizeSyncTimeoutLowRiskAllowsWithGap(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		<-ctx.Done()
		return judgebridge.AuthorizeResponse{}, ctx.Err()
	})
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	raw := map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/tmp/a"}}
	out := toolAuthorizeSyncWithTimeout(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1", 50*time.Millisecond)
	if len(out) != 0 {
		t.Fatalf("内置只读工具在授权不可用时应放行: %s", out)
	}
	assertCoverageGap(t, spool, toolAuthGapUnavailable)
}

func TestToolAuthorizeSyncSkipsWithoutToolName(t *testing.T) {
	var calls atomic.Int32
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		calls.Add(1)
		return judgebridge.AuthorizeResponse{Effect: "deny"}, nil
	})
	raw := map[string]any{"prompt": "hello"}
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) != 0 {
		t.Fatalf("无 tool_name 的事件只观察: %s", out)
	}
	if calls.Load() != 0 {
		t.Fatal("无 tool_name 时不得调用授权")
	}
}

// 无可用桥（状态文件缺失）时按不可用处理：只读放行，高风险拒绝。
func TestToolAuthorizeSyncUnavailableBridgeFailsClosed(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	opts := Options{Home: t.TempDir(), SpoolPath: spool}
	raw := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"}}
	out := toolAuthorizeSync(context.Background(), opts, "claude-code",
		Envelope{EventName: "PreToolUse"}, raw, "inst-1")
	if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
		t.Fatalf("桥缺失时高风险工具必须拒绝: %s", out)
	}
	assertCoverageGap(t, spool, toolAuthGapUnavailable)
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
