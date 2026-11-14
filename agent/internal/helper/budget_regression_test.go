package helper

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
)

// TestSlowAuthorizationWithinClientBudgetStillAllows 是 200ms 倒挂的真实回归：
// 300ms 的授权后端在 1500ms 客户端预算内必须成功放行。
func TestSlowAuthorizationWithinClientBudgetStillAllows(t *testing.T) {
	home := startToolAuthorizeBridge(t, func(ctx context.Context, _ judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
		select {
		case <-time.After(300 * time.Millisecond):
			return judgebridge.AuthorizeResponse{Effect: "allow"}, nil
		case <-ctx.Done():
			return judgebridge.AuthorizeResponse{}, ctx.Err()
		}
	})
	// hookTestAdapter 不写确定性决策，确保测试真正走到授权路径。
	handled := []string{}
	ad := &hookTestAdapter{testAdapter: testAdapter{id: "claude-code"}, handled: &handled}
	_, statePath := startTestHelper(t, Options{
		Home:     home,
		Adapter:  ad,
		Adapters: map[adapter.ProductID]integration.Adapter{"claude-code": ad},
	})
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	out, err := EvaluateBudget(statePath, "claude-code", payload, DeriveBudget(1500))
	if err != nil {
		t.Fatalf("300ms 授权后端在 1500ms 客户端预算内必须成功: %v", err)
	}
	if deterministicOutputHeld(out) {
		t.Fatalf("健康授权被误拒: %s", out)
	}
}

func TestEvaluateWithoutBudgetHeaderKeepsLegacyPath(t *testing.T) {
	_, statePath := startTestHelper(t, Options{})
	if _, err := Evaluate(statePath, "claude-code", []byte(`{"hook_event_name":"PreToolUse"}`), time.Second); err != nil {
		t.Fatalf("旧签名 Evaluate 必须继续可用: %v", err)
	}
}

var _ = adapter.ProductID("claude-code")
