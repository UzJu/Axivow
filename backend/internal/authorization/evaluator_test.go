package authorization

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeEndpointLookup struct {
	endpoints     map[string]EndpointInfo
	installations map[string]InstallationInfo
	endpointErr   error
	installErr    error
}

func (f *fakeEndpointLookup) LookupEndpoint(_ context.Context, endpointID string) (EndpointInfo, error) {
	if f.endpointErr != nil {
		return EndpointInfo{}, f.endpointErr
	}
	info, ok := f.endpoints[endpointID]
	if !ok {
		return EndpointInfo{}, ErrNotFound
	}
	return info, nil
}

func (f *fakeEndpointLookup) LookupInstallation(_ context.Context, installationID string) (InstallationInfo, error) {
	if f.installErr != nil {
		return InstallationInfo{}, f.installErr
	}
	info, ok := f.installations[installationID]
	if !ok {
		return InstallationInfo{}, ErrNotFound
	}
	return info, nil
}

type fakeSessionLookup struct {
	sessions map[string]SessionInfo
	err      error
}

func (f *fakeSessionLookup) LookupSession(_ context.Context, sessionID string) (SessionInfo, error) {
	if f.err != nil {
		return SessionInfo{}, f.err
	}
	info, ok := f.sessions[sessionID]
	if !ok {
		return SessionInfo{}, ErrNotFound
	}
	return info, nil
}

type fakeActionLookup struct {
	actions map[string]ActionInfo
	err     error
}

func (f *fakeActionLookup) LookupAction(_ context.Context, actionID string) (ActionInfo, error) {
	if f.err != nil {
		return ActionInfo{}, f.err
	}
	info, ok := f.actions[actionID]
	if !ok {
		return ActionInfo{}, ErrNotFound
	}
	return info, nil
}

const (
	testOrg  = "org-1"
	otherOrg = "org-2"
)

func testEvaluator() *Evaluator {
	return NewEvaluator(
		&fakeEndpointLookup{
			endpoints: map[string]EndpointInfo{
				"ep-1": {
					OrgID: testOrg,
					Capabilities: map[string]string{
						"kill:session":         "supported",
						"os:process:enumerate": "supported",
						"agent:uninstall":      "supported",
						"agent:scan":           "supported",
					},
				},
				"ep-unsupported": {
					OrgID:        testOrg,
					Capabilities: map[string]string{"os:process:enumerate": "unsupported"},
				},
				"ep-pending": {
					OrgID:        testOrg,
					Capabilities: map[string]string{"os:process:enumerate": "pending_review"},
				},
				"ep-missing-cap": {
					OrgID:        testOrg,
					Capabilities: map[string]string{},
				},
				"ep-otherorg": {
					OrgID:        otherOrg,
					Capabilities: map[string]string{"os:process:enumerate": "supported"},
				},
			},
			installations: map[string]InstallationInfo{
				"inst-1": {
					OrgID:        testOrg,
					EndpointID:   "ep-1",
					Capabilities: map[string]string{"os:process:enumerate": "supported"},
				},
				"inst-otherorg": {
					OrgID:        otherOrg,
					EndpointID:   "ep-otherorg",
					Capabilities: map[string]string{"os:process:enumerate": "supported"},
				},
			},
		},
		&fakeSessionLookup{
			sessions: map[string]SessionInfo{
				"sess-1":        {OrgID: testOrg, EndpointID: "ep-1"},
				"sess-otherorg": {OrgID: otherOrg, EndpointID: "ep-otherorg"},
			},
		},
		&fakeActionLookup{
			actions: map[string]ActionInfo{
				"act-1":        {OrgID: testOrg, TargetType: ResourceEndpoint, TargetID: "ep-1"},
				"act-otherorg": {OrgID: otherOrg, TargetType: ResourceEndpoint, TargetID: "ep-otherorg"},
			},
		},
	)
}

func TestEvaluate(t *testing.T) {
	admin := Principal{Kind: PrincipalUser, OrgID: testOrg, UserID: "u-admin", Role: identity.RolePlatformAdmin}
	viewer := Principal{Kind: PrincipalUser, OrgID: testOrg, UserID: "u-viewer", Role: identity.RoleViewer}
	secAdmin := Principal{Kind: PrincipalUser, OrgID: testOrg, UserID: "u-sec", Role: identity.RoleSecurityAdmin}
	analyst := Principal{Kind: PrincipalUser, OrgID: testOrg, UserID: "u-analyst", Role: identity.RoleSecurityAnalyst}
	system := Principal{Kind: PrincipalSystem, OrgID: testOrg}
	agent := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		Scopes: []string{"runtime:kill_session"},
	}
	agentTool := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		Scopes: []string{"tool:execute"},
	}
	agentEgress := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		Scopes: []string{"data:egress"},
	}
	agentRead := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		Scopes: []string{"data:read"},
	}

	endpoint := func(id string) Resource {
		return Resource{Type: ResourceEndpoint, ID: id, OwnerOrgID: testOrg}
	}
	session := func(id string) Resource {
		return Resource{Type: ResourceSession, ID: id, OwnerOrgID: testOrg}
	}
	controlAction := func(id string) Resource {
		return Resource{Type: ResourceControlAction, ID: id, OwnerOrgID: testOrg}
	}
	orgResource := Resource{OwnerOrgID: testOrg}

	cases := []struct {
		name       string
		principal  Principal
		action     Action
		resource   Resource
		wantEffect Effect
		wantReason string
		wantScope  []string
	}{
		{
			name:       "空组织直接拒绝",
			principal:  Principal{Kind: PrincipalUser, OrgID: "", Role: identity.RolePlatformAdmin},
			action:     ActionAuditRead,
			resource:   Resource{OwnerOrgID: ""},
			wantEffect: EffectDeny,
			wantReason: ReasonOrgMissing,
		},
		{
			name:       "跨组织直接拒绝",
			principal:  admin,
			action:     ActionAuditRead,
			resource:   Resource{OwnerOrgID: otherOrg},
			wantEffect: EffectDeny,
			wantReason: ReasonOrgMismatch,
		},
		{
			name:       "人类缺少权限拒绝",
			principal:  viewer,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonPermissionDenied,
		},
		{
			name:       "人类具备权限允许",
			principal:  admin,
			action:     ActionAuditRead,
			resource:   orgResource,
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "安全管理员可以取消动作",
			principal:  secAdmin,
			action:     ActionCancel,
			resource:   controlAction("act-1"),
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "安全分析员不能取消动作",
			principal:  analyst,
			action:     ActionCancel,
			resource:   controlAction("act-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonPermissionDenied,
		},
		{
			name:       "Agent 空 scope 拒绝",
			principal:  agentWithScopes(nil),
			action:     ActionRuntimeKillSession,
			resource:   session("sess-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonAgentScopeMissing,
		},
		{
			name:       "Agent scope 不匹配拒绝",
			principal:  agentWithScopes([]string{"tool:execute"}),
			action:     ActionRuntimeKillSession,
			resource:   session("sess-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonAgentScopeDenied,
		},
		{
			name:       "Agent 目标不存在拒绝",
			principal:  agent,
			action:     ActionRuntimeKillSession,
			resource:   session("sess-missing"),
			wantEffect: EffectDeny,
			wantReason: ReasonResourceNotFound,
		},
		{
			name:       "Agent 目标跨组织拒绝",
			principal:  agent,
			action:     ActionRuntimeKillSession,
			resource:   session("sess-otherorg"),
			wantEffect: EffectDeny,
			wantReason: ReasonResourceCrossOrg,
		},
		{
			name:       "Agent 不能操作其他端点",
			principal:  agentWithEndpoint("ep-2"),
			action:     ActionRuntimeKillSession,
			resource:   session("sess-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonAgentEndpointMismatch,
		},
		{
			name:       "目标不存在拒绝",
			principal:  admin,
			action:     ActionEndpointScan,
			resource:   endpoint("ep-missing"),
			wantEffect: EffectDeny,
			wantReason: ReasonResourceNotFound,
		},
		{
			name:       "目标跨组织拒绝",
			principal:  admin,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-otherorg"),
			wantEffect: EffectDeny,
			wantReason: ReasonResourceCrossOrg,
		},
		{
			name:       "能力 unsupported 拒绝",
			principal:  admin,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-unsupported"),
			wantEffect: EffectDeny,
			wantReason: ReasonCapabilityUnsupported,
		},
		{
			name:       "能力 pending_review 拒绝",
			principal:  admin,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-pending"),
			wantEffect: EffectDeny,
			wantReason: ReasonCapabilityPendingReview,
		},
		{
			name:       "能力缺失拒绝",
			principal:  admin,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-missing-cap"),
			wantEffect: EffectDeny,
			wantReason: ReasonCapabilityUnknown,
		},
		{
			name:       "Kill Switch 会话直接允许",
			principal:  admin,
			action:     ActionRuntimeKillSession,
			resource:   session("sess-1"),
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
			wantScope:  []string{"session:sess-1"},
		},
		{
			name:       "Kill Switch Agent 直接允许",
			principal:  admin,
			action:     ActionRuntimeKillAgent,
			resource:   Resource{Type: ResourceAgentInstallation, ID: "inst-1", OwnerOrgID: testOrg},
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "Kill Switch 端点直接允许",
			principal:  admin,
			action:     ActionRuntimeKillEndpoint,
			resource:   endpoint("ep-1"),
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
			wantScope:  []string{"endpoint:ep-1"},
		},
		{
			name:       "卸载直接允许",
			principal:  admin,
			action:     ActionEndpointUninstall,
			resource:   endpoint("ep-1"),
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "恢复直接允许",
			principal:  admin,
			action:     ActionRecover,
			resource:   controlAction("act-1"),
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "未知动作拒绝",
			principal:  admin,
			action:     Action("runtime:destroy"),
			resource:   orgResource,
			wantEffect: EffectDeny,
			wantReason: ReasonUnknownAction,
		},
		{
			name:       "资源类型不匹配拒绝",
			principal:  admin,
			action:     ActionRuntimeKillSession,
			resource:   endpoint("ep-1"),
			wantEffect: EffectDeny,
			wantReason: ReasonResourceTypeMismatch,
		},
		{
			name:       "系统主体跳过 RBAC",
			principal:  system,
			action:     ActionAuditRead,
			resource:   orgResource,
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "系统主体仍受组织边界约束",
			principal:  system,
			action:     ActionAuditRead,
			resource:   Resource{OwnerOrgID: otherOrg},
			wantEffect: EffectDeny,
			wantReason: ReasonOrgMismatch,
		},
		{
			name:       "Agent 工具执行允许",
			principal:  agentTool,
			action:     ActionToolExecute,
			resource:   Resource{Type: ResourceTool, ID: "tool-1", OwnerOrgID: testOrg},
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
			wantScope:  []string{"tool:tool-1"},
		},
		{
			name:       "Agent 数据外传允许",
			principal:  agentEgress,
			action:     ActionDataEgress,
			resource:   orgResource,
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
		{
			name:       "Agent 数据读取允许",
			principal:  agentRead,
			action:     ActionDataRead,
			resource:   orgResource,
			wantEffect: EffectAllow,
			wantReason: ReasonAllowed,
		},
	}

	evaluator := testEvaluator()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluator.Evaluate(context.Background(), tc.principal, tc.action, tc.resource)
			if got.Effect != tc.wantEffect || got.ReasonCode != tc.wantReason {
				t.Fatalf("判定 = (%s, %s)，期望 (%s, %s)", got.Effect, got.ReasonCode, tc.wantEffect, tc.wantReason)
			}
		})
	}
}

func agentWithScopes(scopes []string) Principal {
	return Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		Scopes: scopes,
	}
}

func agentWithEndpoint(endpointID string) Principal {
	return Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: endpointID, Product: "claude-code",
		Scopes: []string{string(ActionRuntimeKillSession)},
	}
}
