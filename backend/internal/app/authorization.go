package app

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// inventoryEndpointReader 是授权适配器需要的最小 inventory 能力。使用窄接口
// 便于测试注入 fake，不把整个 inventory.Store 绑定进授权装配。
type inventoryEndpointReader interface {
	GetEndpoint(ctx context.Context, orgID, endpointID string) (inventory.Endpoint, error)
	GetAgentInstallation(ctx context.Context, installationID string) (inventory.AgentInstallation, error)
}

// runtimeAuthorizationReader 是授权适配器需要的运行时读取能力。
type runtimeAuthorizationReader interface {
	GetAgentSession(ctx context.Context, orgID, sessionID string) (runtime.Session, error)
	GetAction(ctx context.Context, orgID, actionID string) (runtime.Action, error)
}

// authorizationLookups 把 inventory/runtime 存储适配成 authorization 的
// EndpointLookup/SessionLookup/ActionLookup。所有查询都以构造时固定的组织
// 作用域执行；跨组织或不存在的目标返回 authorization.ErrNotFound。
type authorizationLookups struct {
	orgID     string
	endpoints inventoryEndpointReader
	runtime   runtimeAuthorizationReader
}

// newAuthorizationEvaluator 构造带存储适配的授权判定器。orgID 是当前部署的
// 组织作用域；空组织不会被判定器放行。
func newAuthorizationEvaluator(orgID string, endpoints inventoryEndpointReader, runtimeStore runtimeAuthorizationReader) *authorization.Evaluator {
	lookups := &authorizationLookups{orgID: orgID, endpoints: endpoints, runtime: runtimeStore}
	return authorization.NewEvaluator(lookups, lookups, lookups)
}

// LookupEndpoint 返回端点的组织归属与能力矩阵。
func (l *authorizationLookups) LookupEndpoint(ctx context.Context, endpointID string) (authorization.EndpointInfo, error) {
	if l.endpoints == nil {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	endpoint, err := l.endpoints.GetEndpoint(ctx, l.orgID, endpointID)
	if err != nil {
		return authorization.EndpointInfo{}, authorizationLookupError(err)
	}
	if endpoint.OrganizationID != l.orgID {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	return authorization.EndpointInfo{
		OrgID:        endpoint.OrganizationID,
		Capabilities: capabilityStates(endpoint.Capabilities),
	}, nil
}

// LookupInstallation 返回安装实例归属。installation 查询本身不带组织参数，
// 这里读取端点能力并在组织不匹配时按不存在处理。
func (l *authorizationLookups) LookupInstallation(ctx context.Context, installationID string) (authorization.InstallationInfo, error) {
	if l.endpoints == nil {
		return authorization.InstallationInfo{}, authorization.ErrNotFound
	}
	installation, err := l.endpoints.GetAgentInstallation(ctx, installationID)
	if err != nil {
		return authorization.InstallationInfo{}, authorizationLookupError(err)
	}
	if installation.OrganizationID != l.orgID {
		return authorization.InstallationInfo{}, authorization.ErrNotFound
	}
	endpoint, err := l.endpoints.GetEndpoint(ctx, l.orgID, installation.EndpointID)
	if err != nil {
		return authorization.InstallationInfo{}, authorizationLookupError(err)
	}
	return authorization.InstallationInfo{
		OrgID:        installation.OrganizationID,
		EndpointID:   installation.EndpointID,
		Capabilities: capabilityStates(endpoint.Capabilities),
	}, nil
}

// LookupSession 返回会话所属端点。
func (l *authorizationLookups) LookupSession(ctx context.Context, sessionID string) (authorization.SessionInfo, error) {
	if l.runtime == nil {
		return authorization.SessionInfo{}, authorization.ErrNotFound
	}
	session, err := l.runtime.GetAgentSession(ctx, l.orgID, sessionID)
	if err != nil {
		return authorization.SessionInfo{}, authorizationLookupError(err)
	}
	if session.OrganizationID != l.orgID {
		return authorization.SessionInfo{}, authorization.ErrNotFound
	}
	return authorization.SessionInfo{OrgID: session.OrganizationID, EndpointID: session.EndpointID}, nil
}

// LookupAction 返回既有控制动作的归属与原始目标，供 recover 的能力解析。
func (l *authorizationLookups) LookupAction(ctx context.Context, actionID string) (authorization.ActionInfo, error) {
	if l.runtime == nil {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	action, err := l.runtime.GetAction(ctx, l.orgID, actionID)
	if err != nil {
		return authorization.ActionInfo{}, authorizationLookupError(err)
	}
	if action.OrganizationID != l.orgID {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	return authorization.ActionInfo{
		OrgID:      action.OrganizationID,
		TargetType: runtimeTargetType(action.TargetType),
		TargetID:   action.TargetID,
	}, nil
}

// capabilityStates 把 capability 列表转换成 authorization 需要的
// capability -> state 映射。同一能力键出现多次时，supported 优先，避免因为
// 产品无关的重复上报把可用能力降级为 unknown。
func capabilityStates(capabilities []inventory.Capability) map[string]string {
	states := make(map[string]string, len(capabilities))
	for _, capability := range capabilities {
		key := capability.Capability
		if key == "" {
			continue
		}
		existing, ok := states[key]
		if !ok || existing != "supported" || capability.State == "supported" {
			states[key] = capability.State
		}
	}
	return states
}

// runtimeTargetType 把 runtime 动作目标类型映射为授权资源类型。未知值保持原样，
// 判定器不会把它当作可解析的端点能力目标。
func runtimeTargetType(targetType string) authorization.ResourceType {
	switch targetType {
	case "endpoint":
		return authorization.ResourceEndpoint
	case "agent":
		return authorization.ResourceAgentInstallation
	case "session":
		return authorization.ResourceSession
	case "action":
		return authorization.ResourceControlAction
	default:
		return authorization.ResourceType(targetType)
	}
}

// authorizationLookupError 把存储的 not-found 统一成 authorization.ErrNotFound；
// 其他错误原样返回，由判定器 fail closed。
func authorizationLookupError(err error) error {
	if errors.Is(err, inventory.ErrNotFound) || errors.Is(err, runtime.ErrNotFound) {
		return authorization.ErrNotFound
	}
	return err
}
