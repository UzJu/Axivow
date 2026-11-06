package authorization

import "fmt"

// ResourceType 是授权目标的通用领域类型。它刻意不包含 Claude Code 专属概念：
// adapter 负责把产品对象映射到这些类型。
type ResourceType string

const (
	ResourceEndpoint          ResourceType = "endpoint"
	ResourceSession           ResourceType = "session"
	ResourceAgentInstallation ResourceType = "agent_installation"
	ResourceAsset             ResourceType = "asset"
	ResourceAssetVersion      ResourceType = "asset_version"
	ResourcePolicy            ResourceType = "policy"
	ResourceControlAction     ResourceType = "control_action"
	ResourceTool              ResourceType = "tool"
	ResourceModelEndpoint     ResourceType = "model_endpoint"
)

// Resource 是被操作的目标。OwnerOrgID 必须由调用方从已认证的存储读取后填入，
// 不能取自请求参数；授权层会用 lookup 结果再次校验归属。
//
// Type 为空表示动作不绑定具体目标（如审计读取、审批授予），此时只校验组织边界。
type Resource struct {
	Type       ResourceType
	ID         string
	OwnerOrgID string
	// Paths/Hosts/DataClasses 是目标资源的可选属性，只用于委派 scope 的收窄
	// 检查；普通 RBAC、目标归属与能力门禁不使用这些字段。请求未提供属性而
	// 委派限制了对应维度时，委派检查按不覆盖处理（fail closed）。
	Paths       []string
	Hosts       []string
	DataClasses []string
}

// scopeFor 把目标转成审批/grant 的义务范围。审计和授权日志只保存该标识，
// 不保存目标工作负载内容。
func scopeFor(resource Resource) []string {
	if resource.Type == "" && resource.ID == "" {
		return nil
	}
	return []string{fmt.Sprintf("%s:%s", resource.Type, resource.ID)}
}
