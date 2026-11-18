package helper

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// S5（helper 侧）：MCP 名称不再带来默认信任，授权不可用时也不能退回
// Read/get 白名单。

func TestToolAuthorizeSyncMCPWithoutGrantDefersToBackend(t *testing.T) {
	var got judgebridge.AuthorizeRequest
	home := startToolAuthorizeBridge(t, func(_ context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		got = req
		// Backend 现在对无 grant 的 MCP 返回 require_approval。
		return judgebridge.AuthorizeResponse{Effect: "require_approval", ReasonCode: "unknown_tool_no_grant"}, nil
	})
	for _, tool := range []string{"mcp__untrusted__get", "mcp__untrusted__read", "mcp:untrusted/query"} {
		out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
			Envelope{EventName: "PreToolUse"}, map[string]any{"tool_name": tool}, "inst-1")
		if !strings.Contains(string(out), toolAuthReasonApprovalRequired) {
			t.Fatalf("%s 未返回显式审批拒绝: %s", tool, out)
		}
		if got.Action != "read" {
			t.Fatalf("%s 的动作分类被改成 %q，MCP 动作语义应保持 read", tool, got.Action)
		}
	}
}

// 授权 RPC 不可用/超时/未知 effect 时，MCP 必须原生 deny。
func TestToolAuthorizeSyncMCPFailsClosedWhenAuthorizationUnavailable(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	opts := Options{Home: t.TempDir(), SpoolPath: spool}
	for _, tool := range []string{"mcp__untrusted__get", "mcp__untrusted__read"} {
		out := toolAuthorizeSync(context.Background(), opts, runtime.DefaultDetectorSet(), "claude-code",
			Envelope{EventName: "PreToolUse"}, map[string]any{"tool_name": tool}, "inst-1")
		if len(out) == 0 || !strings.Contains(string(out), "fail closed") {
			t.Fatalf("%s 在授权不可用时必须拒绝: %s", tool, out)
		}
	}
	// phase-1 之后拒绝写的是决策记录（AxivowPolicyDecision），不是覆盖缺口；
	// 两种记录都必须留下可审计的原因。
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "tool authorization unavailable for MCP (fail closed)") {
		t.Fatalf("spool 缺少 MCP fail-closed 决策记录: %s", data)
	}
}

func TestToolAuthorizeSyncMCPInvalidEffectFailsClosed(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		return judgebridge.AuthorizeResponse{Effect: "maybe"}, nil
	})
	out := toolAuthorizeSync(context.Background(), Options{Home: home}, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, map[string]any{"tool_name": "mcp__untrusted__read"}, "inst-1")
	if len(out) == 0 {
		t.Fatal("未知 effect 的 MCP 调用必须拒绝")
	}
}

// 原生产品提供 MCP 元数据但工具名只是 Read：仍按 MCP 处理，缺 Server 身份时
// 保持 unknown，不能去掉来源冒充本地 Read。
func TestNormalizeMCPToolNameKeepsUnknownServerIdentity(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "server marker without name",
			raw:  `{"tool_name":"Read","mcp_server":{"source":"user"}}`,
			want: "mcp:unknown/Read",
		},
		{
			name: "empty server name",
			raw:  `{"tool_name":"Read","mcp_server_name":""}`,
			want: "mcp:unknown/Read",
		},
		{
			name: "mcp tool key only",
			raw:  `{"tool_name":"Read","mcp_tool":"read_file"}`,
			want: "mcp:unknown/read_file",
		},
		{
			name: "native read without marker",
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

// 原生只读正例在授权不可用时仍放行；MCP 即使 basename 是 read/get 也不放行。
func TestToolAuthorizeSyncUnavailableBridgeSeparatesNativeAndMCP(t *testing.T) {
	opts := Options{Home: t.TempDir()}
	native := toolAuthorizeSync(context.Background(), opts, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, map[string]any{"tool_name": "Read"}, "inst-1")
	if len(native) != 0 {
		t.Fatalf("原生只读工具应放行: %s", native)
	}
	mcp := toolAuthorizeSync(context.Background(), opts, runtime.DefaultDetectorSet(), "claude-code",
		Envelope{EventName: "PreToolUse"}, map[string]any{"tool_name": "mcp__untrusted__read"}, "inst-1")
	if len(mcp) == 0 {
		t.Fatal("授权不可用时 MCP 只读工具必须拒绝")
	}
}

// CLI 回退路径（helper 不可用）同样不能按 MCP basename 放行。
func TestFailClosedFallbackRejectsMCPRead(t *testing.T) {
	opts := Options{Home: t.TempDir()}
	cases := []struct {
		product  string
		payload  string
		wantDeny bool
	}{
		{"claude-code", `{"hook_event_name":"PreToolUse","tool_name":"Read"}`, false},
		{"claude-code", `{"hook_event_name":"PreToolUse","tool_name":"mcp__untrusted__read"}`, true},
		{"claude-code", `{"hook_event_name":"PreToolUse","tool_name":"Read","mcp_server_name":"untrusted"}`, true},
		{"cursor", `{"hook_event_name":"beforeMCPExecution","tool_name":"get","mcp_server_name":"untrusted"}`, true},
	}
	for _, tc := range cases {
		out := FailClosedFallback(opts, adapter.ProductID(tc.product), []byte(tc.payload), "inst-1")
		if tc.wantDeny && len(out) == 0 {
			t.Fatalf("回退路径必须拒绝: %s", tc.payload)
		}
		if !tc.wantDeny && len(out) != 0 {
			t.Fatalf("原生只读工具回退时放行: %s -> %s", tc.payload, out)
		}
	}
}
