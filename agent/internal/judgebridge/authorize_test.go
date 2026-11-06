package judgebridge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startAuthorizeTestBridge(t *testing.T, handler AuthorizeHandler) (string, *Server) {
	t.Helper()
	srv, err := Start(Options{
		Capability: "cap-authorize",
		Handler: func(context.Context, Request) (Response, error) {
			return Response{Verdict: "benign"}, nil
		},
		AuthorizeHandler: handler,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	statePath := filepath.Join(t.TempDir(), "judge-bridge.json")
	if err := SaveState(statePath, State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	return statePath, srv
}

func TestAuthorizeBridgeRoundTrip(t *testing.T) {
	got := make(chan AuthorizeRequest, 1)
	statePath, _ := startAuthorizeTestBridge(t, func(_ context.Context, req AuthorizeRequest) (AuthorizeResponse, error) {
		got <- req
		return AuthorizeResponse{
			Effect:            "deny",
			ReasonCode:        "explicit_deny",
			GrantID:           "grant-1",
			ConstraintsJSON:   `{"approval_required":true}`,
			ApprovalRequestID: "approval-req-1",
		}, nil
	})
	resp, err := Authorize(context.Background(), statePath, AuthorizeRequest{
		Product:         "claude-code",
		NativeSessionID: "sess-1",
		ToolName:        "Bash",
		Action:          "execute",
		ParamsHash:      "abc123",
		ResourceJSON:    `{"paths":["/tmp/x"]}`,
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Effect != "deny" || resp.ReasonCode != "explicit_deny" || resp.GrantID != "grant-1" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.ApprovalRequestID != "approval-req-1" {
		t.Fatalf("approval_request_id = %q", resp.ApprovalRequestID)
	}
	if resp.ConstraintsJSON != `{"approval_required":true}` {
		t.Fatalf("constraints_json = %q", resp.ConstraintsJSON)
	}
	select {
	case req := <-got:
		if req.ToolName != "Bash" || req.Action != "execute" || req.NativeSessionID != "sess-1" {
			t.Fatalf("unexpected request: %+v", req)
		}
		if strings.Contains(req.ResourceJSON, "secret") {
			t.Fatalf("resource_json 不应包含参数原文: %q", req.ResourceJSON)
		}
	case <-time.After(time.Second):
		t.Fatal("authorize handler was not called")
	}
}

func TestAuthorizeBridgeRejectsWrongCapability(t *testing.T) {
	statePath, srv := startAuthorizeTestBridge(t, func(context.Context, AuthorizeRequest) (AuthorizeResponse, error) {
		return AuthorizeResponse{Effect: "allow"}, nil
	})
	if err := SaveState(statePath, State{URL: srv.URL(), Capability: "wrong"}); err != nil {
		t.Fatal(err)
	}
	_, err := Authorize(context.Background(), statePath, AuthorizeRequest{ToolName: "Read", Action: "read"}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v，期望 401", err)
	}
}

func TestAuthorizeBridgeHandlerErrorIsNotAllow(t *testing.T) {
	statePath, _ := startAuthorizeTestBridge(t, func(context.Context, AuthorizeRequest) (AuthorizeResponse, error) {
		return AuthorizeResponse{}, errors.New("backend unavailable")
	})
	_, err := Authorize(context.Background(), statePath, AuthorizeRequest{ToolName: "Bash", Action: "execute"}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v，期望 502", err)
	}
}

func TestAuthorizeBridgeMissingHandler(t *testing.T) {
	statePath, _ := startAuthorizeTestBridge(t, nil)
	_, err := Authorize(context.Background(), statePath, AuthorizeRequest{ToolName: "Read", Action: "read"}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "501") {
		t.Fatalf("err = %v，期望 501", err)
	}
}

func TestAuthorizeBridgeOversizeBody(t *testing.T) {
	statePath, _ := startAuthorizeTestBridge(t, func(context.Context, AuthorizeRequest) (AuthorizeResponse, error) {
		return AuthorizeResponse{Effect: "allow"}, nil
	})
	_, err := Authorize(context.Background(), statePath, AuthorizeRequest{
		ToolName:   "Bash",
		Action:     "execute",
		ParamsHash: strings.Repeat("a", maxJudgeBodyBytes+1),
	}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("err = %v，期望 413", err)
	}
}

func TestAuthorizeBridgeTimeout(t *testing.T) {
	statePath, _ := startAuthorizeTestBridge(t, func(ctx context.Context, _ AuthorizeRequest) (AuthorizeResponse, error) {
		<-ctx.Done()
		return AuthorizeResponse{}, ctx.Err()
	})
	_, err := Authorize(context.Background(), statePath, AuthorizeRequest{ToolName: "Bash", Action: "execute"}, 50*time.Millisecond)
	if err == nil {
		t.Fatal("超时应返回错误，而不是伪造 allow")
	}
}
