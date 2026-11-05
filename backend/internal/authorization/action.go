package authorization

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// Action 是受授权判定的运行时保护动作。动作名使用 "领域:操作" 格式，
// 与 HTTP/API/gRPC 契约中的 action 字符串保持一致。
type Action string

const (
	// Kill Switch：终止会话、Agent 实例或端点上的全部 Agent 活动。
	ActionRuntimeKillSession  Action = "runtime:kill_session"
	ActionRuntimeKillAgent    Action = "runtime:kill_agent"
	ActionRuntimeKillEndpoint Action = "runtime:kill_endpoint"

	// 端点生命周期。
	ActionEndpointUninstall Action = "endpoint:uninstall"
	ActionEndpointScan      Action = "endpoint:scan"

	// 控制动作生命周期。
	ActionCancel  Action = "action:cancel"
	ActionRecover Action = "action:recover"

	// 审批注册表。
	ActionApprovalGrant  Action = "approval:grant"
	ActionApprovalRevoke Action = "approval:revoke"

	// 审计账本。
	ActionAuditRead   Action = "audit:read"
	ActionAuditVerify Action = "audit:verify"
	ActionAuditExport Action = "audit:export"

	// 工具与数据授权（见计划 4.1.1）。
	ActionToolExecute Action = "tool:execute"
	ActionDataRead    Action = "data:read"
	ActionDataEgress  Action = "data:egress"

	// 资产与策略。
	ActionAssetReadContent     Action = "asset:read_content"
	ActionPolicyPublishBlock   Action = "policy:publish_block"
	ActionPolicyPublishObserve Action = "policy:publish_observe"
)

// ApprovalGrantTTL 是审批 grant 的最长有效期：默认 15 分钟、单次消费。
// 授权层只声明约束，不创建或消费 grant（P2.2 Approval service 负责）。
const ApprovalGrantTTL = 15 * time.Minute

// actionSpec 是动作的静态授权元数据。它不包含不变量之外的任何动态输入：
// 检测结论、风险分数或模型建议都不能改变这里的结果。
type actionSpec struct {
	// permission 是人类 principal 必须具备的 identity 权限码。
	permission string
	// resourceType 是动作要求的目标资源类型；空字符串表示动作不绑定具体目标
	// （如审计读取、审批授予），只要求组织边界。
	resourceType ResourceType
	// requiredCapability 是端点必须上报为 supported 的能力键；空字符串表示
	// 该动作不经过能力门禁。
	requiredCapability string
	// requiredApprovals 大于 0 时，判定为 require_approval。
	requiredApprovals int
	// approverRole 是允许审批的角色（审批人还必须具备 approvals:grant）。
	approverRole string
	// issueGrant 表示动作本身签发短期 grant，allow 时附带 TTL 义务。
	issueGrant bool
	// auditRequired 表示无论 allow/require_approval 都必须写审计。
	auditRequired bool
}

// actionSpecs 是唯一的动作注册表。未在此表出现的 Action 一律 deny。
//
// 人类 RBAC 映射（action -> identity permission）：
//
//	runtime:kill_*          -> actions:issue
//	endpoint:uninstall      -> endpoints:revoke
//	endpoint:scan           -> assessments:run
//	action:cancel           -> actions:cancel
//	action:recover          -> actions:recover
//	approval:grant          -> approvals:grant
//	approval:revoke         -> approvals:revoke
//	audit:read/verify/export-> audit:read / audit:verify / audit:export
//	tool:execute            -> actions:issue
//	data:read               -> runtime:read_sensitive
//	data:egress             -> actions:issue
//	asset:read_content      -> assets:content_read
//	policy:publish_*        -> policies:publish_block / policies:publish_observe
var actionSpecs = map[Action]actionSpec{
	ActionRuntimeKillSession: {
		permission:         identity.PermActionsIssue,
		resourceType:       ResourceSession,
		requiredCapability: "kill:session",
		requiredApprovals:  1,
		approverRole:       identity.RoleSecurityAdmin,
		auditRequired:      true,
	},
	ActionRuntimeKillAgent: {
		permission:         identity.PermActionsIssue,
		resourceType:       ResourceAgentInstallation,
		requiredCapability: "os:process:enumerate",
		requiredApprovals:  1,
		approverRole:       identity.RoleSecurityAdmin,
		auditRequired:      true,
	},
	ActionRuntimeKillEndpoint: {
		permission:         identity.PermActionsIssue,
		resourceType:       ResourceEndpoint,
		requiredCapability: "os:process:enumerate",
		requiredApprovals:  1,
		approverRole:       identity.RoleSecurityAdmin,
		auditRequired:      true,
	},
	ActionEndpointUninstall: {
		permission:         identity.PermEndpointsRevoke,
		resourceType:       ResourceEndpoint,
		requiredCapability: "agent:uninstall",
		requiredApprovals:  2,
		approverRole:       identity.RoleSecurityAdmin,
		auditRequired:      true,
	},
	ActionEndpointScan: {
		permission:         identity.PermAssessmentsRun,
		resourceType:       ResourceEndpoint,
		requiredCapability: "agent:scan",
		auditRequired:      true,
	},
	ActionCancel: {
		permission:    identity.PermActionsCancel,
		resourceType:  ResourceControlAction,
		auditRequired: true,
	},
	ActionRecover: {
		permission:        identity.PermActionsRecover,
		resourceType:      ResourceControlAction,
		requiredApprovals: 2,
		approverRole:      identity.RoleSecurityAdmin,
		auditRequired:     true,
	},
	ActionApprovalGrant: {
		permission:    identity.PermApprovalsGrant,
		issueGrant:    true,
		auditRequired: true,
	},
	ActionApprovalRevoke: {
		permission:    identity.PermApprovalsRevoke,
		auditRequired: true,
	},
	ActionAuditRead: {
		permission: identity.PermAuditRead,
	},
	ActionAuditVerify: {
		permission:    identity.PermAuditVerify,
		auditRequired: true,
	},
	ActionAuditExport: {
		permission:    identity.PermAuditExport,
		auditRequired: true,
	},
	ActionToolExecute: {
		permission:        identity.PermActionsIssue,
		resourceType:      ResourceTool,
		requiredApprovals: 1,
		approverRole:      identity.RoleSecurityAdmin,
		auditRequired:     true,
	},
	ActionDataRead: {
		permission: identity.PermRuntimeReadSensitive,
	},
	ActionDataEgress: {
		permission:        identity.PermActionsIssue,
		requiredApprovals: 1,
		approverRole:      identity.RoleSecurityAdmin,
		auditRequired:     true,
	},
	ActionAssetReadContent: {
		permission:   identity.PermAssetsContentRead,
		resourceType: ResourceAssetVersion,
	},
	ActionPolicyPublishBlock: {
		permission:    identity.PermPoliciesPublishBlock,
		resourceType:  ResourcePolicy,
		auditRequired: true,
	},
	ActionPolicyPublishObserve: {
		permission:   identity.PermPoliciesPublishObserve,
		resourceType: ResourcePolicy,
	},
}

// KnownAction reports whether action 已在授权注册表中定义。
func KnownAction(action Action) bool {
	_, ok := actionSpecs[action]
	return ok
}
