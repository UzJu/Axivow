package agentgrpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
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
	return &agentv1.AuthorizeRuntimeActionResponse{
		Effect:          string(decision.Effect),
		ReasonCode:      decision.ReasonCode,
		GrantId:         decision.GrantID,
		ConstraintsJson: constraintsJSON,
	}, nil
}
