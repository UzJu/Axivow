package agentgrpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

const (
	// toolApprovalRequestTTL 是 require_approval 创建的审批请求有效期。审批是
	// 短时能力：Agent 不应阻塞等待，用户需要在 15 分钟内完成审批并重试。
	toolApprovalRequestTTL = 15 * time.Minute
	// toolApprovalApproverRole 是工具动作审批的默认审批角色。
	toolApprovalApproverRole = "security_admin"
	// toolApprovalAction 是审批注册表中工具动作请求的稳定 action_type。
	toolApprovalAction = "tool:authorize"
)

// AuthorizeRuntimeAction evaluates one tool/data action for the authenticated
// installation. The organization and installation come from the Bearer-token
// binding, never from the request alone: a request that names a different
// organization or installation is rejected. Detection findings are not read;
// authorization only consults ToolGrant records.
func (s *Server) AuthorizeRuntimeAction(ctx context.Context, req *agentv1.AuthorizeRuntimeActionRequest) (*agentv1.AuthorizeRuntimeActionResponse, error) {
	auth, ok := authContextFrom(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "缺少 Agent 身份")
	}
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "授权请求不能为空")
	}
	orgID := strings.TrimSpace(req.OrganizationId)
	if orgID != "" && orgID != auth.Installation.OrganizationID {
		return nil, status.Error(codes.PermissionDenied, "授权请求的组织与 Agent 身份不一致")
	}
	installationID := strings.TrimSpace(req.InstallationId)
	if installationID != "" && installationID != auth.Installation.InstallationID {
		return nil, status.Error(codes.PermissionDenied, "授权请求的安装实例与 Agent 身份不一致")
	}
	toolName := strings.TrimSpace(req.ToolName)
	action := toolgrant.Action(strings.TrimSpace(req.Action))
	if toolName == "" || !action.Valid() {
		return nil, status.Error(codes.InvalidArgument, "tool_name 与 action 不能为空，action 需要为 execute、read、write 或 network")
	}
	resource := toolgrant.Resource{}
	if raw := strings.TrimSpace(req.ResourceJson); raw != "" {
		if err := json.Unmarshal([]byte(raw), &resource); err != nil {
			return nil, status.Error(codes.InvalidArgument, "resource_json 需要是合法 JSON 对象")
		}
	}
	if s.toolGrants == nil {
		// Fail safe: without a wired authorization service the Agent must not
		// silently allow a high-risk action.
		return &agentv1.AuthorizeRuntimeActionResponse{
			Effect:     string(toolgrant.DecisionRequireApproval),
			ReasonCode: toolgrant.ReasonAuthorizationUnavailable,
		}, nil
	}
	decision, err := s.toolGrants.Authorize(ctx, auth.Installation.OrganizationID, toolgrant.Principal{
		Type: toolgrant.PrincipalAgent,
		ID:   auth.Installation.InstallationID,
	}, toolgrant.AuthorizeRequest{
		ToolName:        toolName,
		Action:          action,
		ParamsHash:      strings.TrimSpace(req.ParamsHash),
		Resource:        resource,
		NativeSessionID: strings.TrimSpace(req.NativeSessionId),
		Product:         strings.TrimSpace(req.Product),
	})
	if err != nil {
		if errors.Is(err, toolgrant.ErrInvalidInput) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, status.Error(codes.Internal, "工具授权判定失败")
	}
	constraintsJSON := "{}"
	if data, marshalErr := json.Marshal(decision.Constraints); marshalErr == nil {
		constraintsJSON = string(data)
	}
	approvalRequestID := ""
	if decision.Effect == toolgrant.DecisionRequireApproval {
		id, approvalErr := s.ensureToolApproval(ctx, auth.Installation, req, action, decision)
		if approvalErr != nil {
			// 审批通道不可用时不能伪造 request id，也不能把 require_approval
			// 降级为 allow；显式失败让 Agent 按 fail-closed 拒绝执行。
			return nil, status.Error(codes.Internal, "创建工具审批请求失败")
		}
		approvalRequestID = id
	}
	return &agentv1.AuthorizeRuntimeActionResponse{
		Effect:            string(decision.Effect),
		ReasonCode:        decision.ReasonCode,
		GrantId:           decision.GrantID,
		ConstraintsJson:   constraintsJSON,
		ApprovalRequestId: approvalRequestID,
	}, nil
}

// ensureToolApproval creates (or reuses) the real ApprovalRequest backing a
// require_approval decision. It stores only identifiers and the params hash in
// tool_context; full tool parameters never enter the approval registry.
func (s *Server) ensureToolApproval(ctx context.Context, installation inventory.AgentInstallation, req *agentv1.AuthorizeRuntimeActionRequest, action toolgrant.Action, decision toolgrant.Decision) (string, error) {
	ensurer, ok := s.approvals.(approval.ToolRequestEnsurer)
	if s.approvals == nil || !ok {
		// Legacy/test setups without a tool-approval registry still answer
		// require_approval without an id; the Agent then denies locally.
		return "", nil
	}
	product := strings.TrimSpace(req.Product)
	toolName := strings.TrimSpace(req.ToolName)
	paramsHash := toolgrant.EffectiveParamsHash(product, toolName, action, req.ParamsHash)
	var resource json.RawMessage
	if raw := strings.TrimSpace(req.ResourceJson); raw != "" && json.Valid([]byte(raw)) {
		resource = json.RawMessage(raw)
	}
	reason := "工具动作需要审批: " + decision.NormalizedTool + " / " + string(action)
	if decision.ReasonCode != "" {
		reason += " (" + decision.ReasonCode + ")"
	}
	if runes := []rune(reason); len(runes) > approval.MaxReasonLength {
		reason = string(runes[:approval.MaxReasonLength])
	}
	toolReq, err := ensurer.EnsureToolRequest(ctx, installation.OrganizationID, installation.InstallationID, approval.CreateInput{
		Action:            toolApprovalAction,
		TargetType:        "agent",
		TargetID:          installation.InstallationID,
		ParamsHash:        paramsHash,
		RequiredApprovals: 1,
		ApproverRole:      toolApprovalApproverRole,
		Reason:            reason,
		ExpiresIn:         toolApprovalRequestTTL,
		ToolContext: &approval.ToolContext{
			PrincipalType: string(toolgrant.PrincipalAgent),
			PrincipalID:   installation.InstallationID,
			Product:       product,
			Tool:          toolgrant.NormalizeToolName(toolName),
			Action:        string(action),
			Resource:      resource,
			ParamsHash:    paramsHash,
		},
	})
	if err != nil {
		return "", err
	}
	return toolReq.ID, nil
}
