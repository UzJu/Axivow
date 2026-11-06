package agentgrpc

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

const (
	toolAuthOrg          = "00000000-0000-4000-8000-0000000000f1"
	toolAuthInstallation = "install-tool-auth-1"
)

type fakeToolGrantService struct {
	authorizeFn func(ctx context.Context, orgID string, principal toolgrant.Principal, req toolgrant.AuthorizeRequest) (toolgrant.Decision, error)
	lastReq     toolgrant.AuthorizeRequest
	lastOrg     string
	lastP       toolgrant.Principal
}

func (f *fakeToolGrantService) Authorize(ctx context.Context, orgID string, principal toolgrant.Principal, req toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
	f.lastOrg = orgID
	f.lastP = principal
	f.lastReq = req
	if f.authorizeFn != nil {
		return f.authorizeFn(ctx, orgID, principal, req)
	}
	return toolgrant.Decision{Effect: toolgrant.DecisionRequireApproval, ReasonCode: toolgrant.ReasonHighRiskNoGrant}, nil
}

func (f *fakeToolGrantService) CreateFromApproval(_ context.Context, _ string, in toolgrant.ApprovalGrantInput) (toolgrant.Grant, error) {
	return toolgrant.Grant{ID: "grant-from-approval", ToolPattern: in.Tool, ParamsHash: in.ParamsHash}, nil
}

func (f *fakeToolGrantService) Create(context.Context, string, string, toolgrant.CreateInput) (toolgrant.Grant, error) {
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantService) Get(context.Context, string, string) (toolgrant.Grant, error) {
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func (f *fakeToolGrantService) List(context.Context, string, toolgrant.ListFilter) ([]toolgrant.Grant, string, error) {
	return nil, "", nil
}

func (f *fakeToolGrantService) Revoke(context.Context, string, string) (toolgrant.Grant, error) {
	return toolgrant.Grant{}, toolgrant.ErrNotFound
}

func toolAuthContext() context.Context {
	return withAuthContext(context.Background(), authContext{Installation: inventory.AgentInstallation{
		InstallationID: toolAuthInstallation,
		OrganizationID: toolAuthOrg,
		EndpointID:     "endpoint-tool-auth-1",
	}})
}

func toolAuthRequest() *agentv1.AuthorizeRuntimeActionRequest {
	return &agentv1.AuthorizeRuntimeActionRequest{
		OrganizationId:  toolAuthOrg,
		InstallationId:  toolAuthInstallation,
		Product:         "claude-code",
		NativeSessionId: "native-1",
		ToolName:        "mcp__github__create_issue",
		Action:          "execute",
		ParamsHash:      "sha256-abc",
		ResourceJson:    `{"paths":["/workspace/a.txt"],"hosts":["api.example.com"]}`,
	}
}

func TestAuthorizeRuntimeActionUsesAuthenticatedInstallation(t *testing.T) {
	svc := &fakeToolGrantService{authorizeFn: func(_ context.Context, _ string, _ toolgrant.Principal, req toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
		return toolgrant.Decision{
			Effect: toolgrant.DecisionAllow, ReasonCode: toolgrant.ReasonGrantMatched, GrantID: "grant-1",
			Constraints: toolgrant.Constraints{MaxBytes: 1024},
		}, nil
	}}
	server := &Server{toolGrants: svc}
	resp, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil {
		t.Fatalf("AuthorizeRuntimeAction: %v", err)
	}
	if resp.Effect != "allow" || resp.GrantId != "grant-1" || resp.ReasonCode != toolgrant.ReasonGrantMatched {
		t.Fatalf("resp = %#v", resp)
	}
	if svc.lastOrg != toolAuthOrg || svc.lastP.Type != toolgrant.PrincipalAgent || svc.lastP.ID != toolAuthInstallation {
		t.Fatalf("principal = %#v / org %s", svc.lastP, svc.lastOrg)
	}
	if svc.lastReq.ToolName != "mcp__github__create_issue" || svc.lastReq.Action != toolgrant.ActionExecute ||
		svc.lastReq.NativeSessionID != "native-1" || len(svc.lastReq.Resource.Paths) != 1 ||
		svc.lastReq.Resource.Hosts[0] != "api.example.com" || svc.lastReq.ParamsHash != "sha256-abc" {
		t.Fatalf("request 未正确传递: %#v", svc.lastReq)
	}
	if resp.ConstraintsJson != `{"max_bytes":1024}` {
		t.Fatalf("constraints = %s", resp.ConstraintsJson)
	}
}

func TestAuthorizeRuntimeActionDenyAndRequireApproval(t *testing.T) {
	svc := &fakeToolGrantService{authorizeFn: func(context.Context, string, toolgrant.Principal, toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
		return toolgrant.Decision{Effect: toolgrant.DecisionDeny, ReasonCode: toolgrant.ReasonExplicitDeny, GrantID: "grant-deny"}, nil
	}}
	server := &Server{toolGrants: svc}
	resp, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil || resp.Effect != "deny" || resp.ReasonCode != toolgrant.ReasonExplicitDeny {
		t.Fatalf("deny resp = %#v, %v", resp, err)
	}

	noGrant := &Server{toolGrants: &fakeToolGrantService{}}
	resp, err = noGrant.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil || resp.Effect != "require_approval" {
		t.Fatalf("require_approval resp = %#v, %v", resp, err)
	}
}

func TestAuthorizeRuntimeActionRejectsCrossOrganizationOrInstallation(t *testing.T) {
	server := &Server{toolGrants: &fakeToolGrantService{}}
	req := toolAuthRequest()
	req.OrganizationId = "00000000-0000-4000-8000-0000000000f2"
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("跨组织 err = %v，期望 PermissionDenied", err)
	}
	req = toolAuthRequest()
	req.InstallationId = "install-other"
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("跨安装 err = %v，期望 PermissionDenied", err)
	}
}

func TestAuthorizeRuntimeActionValidationAndUnavailable(t *testing.T) {
	server := &Server{}
	resp, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil || resp.Effect != "require_approval" || resp.ReasonCode != toolgrant.ReasonAuthorizationUnavailable {
		t.Fatalf("未装配 service resp = %#v, %v", resp, err)
	}
	bad := toolAuthRequest()
	bad.Action = "delete"
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), bad); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("非法 action err = %v", err)
	}
	bad = toolAuthRequest()
	bad.ResourceJson = "{not-json"
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), bad); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("非法 resource err = %v", err)
	}
	if _, err := server.AuthorizeRuntimeAction(context.Background(), toolAuthRequest()); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("缺少认证 err = %v", err)
	}
}

type fakeToolApprovalService struct {
	approval.Service
	ensured  []approval.CreateInput
	lastOrg  string
	lastBy   string
	response approval.Request
	err      error
}

func (f *fakeToolApprovalService) EnsureToolRequest(_ context.Context, orgID, requestedBy string, in approval.CreateInput) (approval.Request, error) {
	f.lastOrg, f.lastBy = orgID, requestedBy
	f.ensured = append(f.ensured, in)
	if f.err != nil {
		return approval.Request{}, f.err
	}
	if f.response.ID == "" {
		return approval.Request{ID: "approval-req-1"}, nil
	}
	return f.response, nil
}

func TestAuthorizeRuntimeActionCreatesApprovalForRequireApproval(t *testing.T) {
	grants := &fakeToolGrantService{authorizeFn: func(context.Context, string, toolgrant.Principal, toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
		return toolgrant.Decision{
			Effect:         toolgrant.DecisionRequireApproval,
			ReasonCode:     toolgrant.ReasonHighRiskNoGrant,
			NormalizedTool: "mcp:github/create_issue",
		}, nil
	}}
	approvals := &fakeToolApprovalService{}
	server := &Server{toolGrants: grants, approvals: approvals}

	resp, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil {
		t.Fatalf("AuthorizeRuntimeAction: %v", err)
	}
	if resp.Effect != "require_approval" || resp.ApprovalRequestId != "approval-req-1" {
		t.Fatalf("resp = %#v，期望 approval_request_id", resp)
	}
	if len(approvals.ensured) != 1 {
		t.Fatalf("审批请求创建次数 = %d", len(approvals.ensured))
	}
	in := approvals.ensured[0]
	if approvals.lastOrg != toolAuthOrg || approvals.lastBy != toolAuthInstallation {
		t.Fatalf("审批组织/发起人 = %s/%s", approvals.lastOrg, approvals.lastBy)
	}
	wantHash := toolgrant.EffectiveParamsHash("claude-code", "mcp__github__create_issue", toolgrant.ActionExecute, "sha256-abc")
	if in.ParamsHash != wantHash || in.RequiredApprovals != 1 || in.ApproverRole != "security_admin" ||
		in.ExpiresIn != toolApprovalRequestTTL || in.Action != toolApprovalAction {
		t.Fatalf("CreateInput = %#v", in)
	}
	if in.ToolContext == nil || in.ToolContext.PrincipalType != "agent" ||
		in.ToolContext.PrincipalID != toolAuthInstallation || in.ToolContext.Product != "claude-code" ||
		in.ToolContext.Tool != "mcp:github/create_issue" || in.ToolContext.Action != "execute" ||
		in.ToolContext.ParamsHash != wantHash {
		t.Fatalf("ToolContext = %#v", in.ToolContext)
	}
	if string(in.ToolContext.Resource) != `{"paths":["/workspace/a.txt"],"hosts":["api.example.com"]}` {
		t.Fatalf("Resource = %s", in.ToolContext.Resource)
	}

	// 重试时由审批服务复用同一 pending 请求，响应仍返回同一个 id。
	resp, err = server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil || resp.ApprovalRequestId != "approval-req-1" {
		t.Fatalf("重试 resp = %#v, %v", resp, err)
	}

	// deny/allow 不创建审批。
	grants.authorizeFn = func(context.Context, string, toolgrant.Principal, toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
		return toolgrant.Decision{Effect: toolgrant.DecisionDeny, ReasonCode: toolgrant.ReasonExplicitDeny}, nil
	}
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest()); err != nil {
		t.Fatalf("deny: %v", err)
	}
	if len(approvals.ensured) != 2 {
		t.Fatalf("deny 不应创建审批，实际 %d", len(approvals.ensured))
	}
}

func TestAuthorizeRuntimeActionApprovalFailureIsExplicit(t *testing.T) {
	grants := &fakeToolGrantService{authorizeFn: func(context.Context, string, toolgrant.Principal, toolgrant.AuthorizeRequest) (toolgrant.Decision, error) {
		return toolgrant.Decision{Effect: toolgrant.DecisionRequireApproval, ReasonCode: toolgrant.ReasonHighRiskNoGrant}, nil
	}}
	server := &Server{toolGrants: grants, approvals: &fakeToolApprovalService{err: errors.New("store down")}}
	if _, err := server.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest()); status.Code(err) != codes.Internal {
		t.Fatalf("审批创建失败 err = %v，期望 Internal", err)
	}

	// 未装配审批服务时保持旧行为：require_approval 且没有 request id。
	legacy := &Server{toolGrants: grants}
	resp, err := legacy.AuthorizeRuntimeAction(toolAuthContext(), toolAuthRequest())
	if err != nil || resp.Effect != "require_approval" || resp.ApprovalRequestId != "" {
		t.Fatalf("legacy resp = %#v, %v", resp, err)
	}
}
