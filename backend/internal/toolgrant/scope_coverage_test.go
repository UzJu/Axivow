package toolgrant

import (
	"context"
	"testing"
)

// S2：allow grant 的资源维度必须由同一条 grant 完整覆盖请求中的每一项。
// 任一维度出现未覆盖的请求值都不得 allow；多 grant 不自动拼接。

func scopeInput(scope ResourceScope) CreateInput {
	return CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__filesystem__*",
		AllowedActions: []Action{ActionRead},
		ResourceScope:  scope,
	}
}

func TestAuthorizeAllowRequiresEveryRequestValueCovered(t *testing.T) {
	cases := []struct {
		name     string
		scope    ResourceScope
		resource Resource
		want     DecisionEffect
		// reason 为空时期望 resource_scope_mismatch。
		reason string
	}{
		{
			name:     "两个路径都在范围内",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a", "/work/project/b"}},
			want:     DecisionAllow,
		},
		{
			name:     "越界路径在前",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/private/secret", "/work/project/a"}},
			want:     DecisionDeny,
		},
		{
			name:     "越界路径在后",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a", "/private/secret"}},
			want:     DecisionDeny,
		},
		{
			name:     "批准 host 与未批准 host",
			scope:    ResourceScope{Hosts: []string{"api.company.test"}},
			resource: Resource{Hosts: []string{"api.company.test", "collect.example"}},
			want:     DecisionDeny,
		},
		{
			name:     "host 大小写不敏感且全部覆盖",
			scope:    ResourceScope{Hosts: []string{"API.Company.Test"}},
			resource: Resource{Hosts: []string{"api.company.test", "API.COMPANY.TEST"}},
			want:     DecisionAllow,
		},
		{
			name:     "public 与 credential 只批准 public",
			scope:    ResourceScope{DataClasses: []string{"public"}},
			resource: Resource{DataClasses: []string{"public", "credential"}},
			want:     DecisionDeny,
		},
		{
			name:     "资产 ID 部分覆盖",
			scope:    ResourceScope{AssetIDs: []string{"asset-1"}},
			resource: Resource{AssetIDs: []string{"asset-1", "asset-2"}},
			want:     DecisionDeny,
		},
		{
			name:     "授权维度非空但请求缺失",
			scope:    ResourceScope{Paths: []string{"/work/project/"}},
			resource: Resource{Hosts: []string{"api.company.test"}},
			want:     DecisionDeny,
			reason:   ReasonPathIdentityUnverified,
		},
		{
			name:     "请求含空白值不能充当已提供资源",
			scope:    ResourceScope{Hosts: []string{"api.company.test"}},
			resource: Resource{Hosts: []string{"  ", "api.company.test"}},
			want:     DecisionDeny,
		},
		{
			name:     "请求只有空白值",
			scope:    ResourceScope{Hosts: []string{"api.company.test"}},
			resource: Resource{Hosts: []string{""}},
			want:     DecisionDeny,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := testService(newFakeStore())
			mustCreate(t, svc, scopeInput(tc.scope))
			decision := authorize(t, svc, AuthorizeRequest{
				ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
				Resource: tc.resource,
			})
			if decision.Effect != tc.want {
				t.Fatalf("decision = %#v，期望 %s", decision, tc.want)
			}
			if tc.want != DecisionAllow {
				expected := tc.reason
				if expected == "" {
					expected = ReasonScopeMismatch
				}
				if decision.ReasonCode != expected {
					t.Fatalf("reason = %q，期望 %q", decision.ReasonCode, expected)
				}
			}
		})
	}
}

// 多条 grant 各覆盖一部分也不能拼接放行：一条 grant 必须独立完整覆盖请求。
// 两条 grant 都收窄了 path 与 host，但各自只覆盖其中一项。
func TestAuthorizeDoesNotCombinePartialGrants(t *testing.T) {
	svc := testService(newFakeStore())
	mustCreate(t, svc, scopeInput(ResourceScope{
		Paths: []string{"/work/project/"},
		Hosts: []string{"other.example"},
	}))
	mustCreate(t, svc, scopeInput(ResourceScope{
		Paths: []string{"/elsewhere/"},
		Hosts: []string{"api.company.test"},
	}))

	decision := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
		Resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a"}, Hosts: []string{"api.company.test"}},
	})
	if decision.Effect == DecisionAllow {
		t.Fatalf("分属两条 grant 的部分能力不得拼接放行: %#v", decision)
	}
	if decision.ReasonCode != ReasonScopeMismatch {
		t.Fatalf("reason = %q，期望 resource_scope_mismatch", decision.ReasonCode)
	}
}

// 显式 deny 的优先语义保持不变。
func TestAuthorizeExplicitDenyStillWinsWithMixedResources(t *testing.T) {
	svc := testService(newFakeStore())
	mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{"/work/project/"}}))
	deny := mustCreate(t, svc, CreateInput{
		Principal:   agentPrincipal(),
		Product:     "claude-code",
		ToolPattern: "mcp__filesystem__*",
		Effect:      EffectDeny,
	})
	decision := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
		Resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: []string{"/work/project/a"}},
	})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonExplicitDeny || decision.GrantID != deny.ID {
		t.Fatalf("显式 deny 仍须优先: %#v", decision)
	}
}

// 请求侧资源条目超出数量/长度上限时显式报错，不静默当作已覆盖。
func TestAuthorizeRejectsOversizedRequestResource(t *testing.T) {
	svc := testService(newFakeStore())
	mustCreate(t, svc, scopeInput(ResourceScope{Paths: []string{"/work/project/"}}))
	paths := make([]string, MaxScopeEntries+1)
	for i := range paths {
		paths[i] = "/work/project/a"
	}
	if _, err := svc.Authorize(context.Background(), testOrg, agentPrincipal(), AuthorizeRequest{
		ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
		Resource: Resource{PathStyle: PathStylePosix, PathResolution: PathResolutionResolved, Paths: paths},
	}); err == nil {
		t.Fatal("超出条目上限的请求资源应显式报错")
	}
	long := make([]byte, MaxScopeEntryLength+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := svc.Authorize(context.Background(), testOrg, agentPrincipal(), AuthorizeRequest{
		ToolName: "mcp__filesystem__read", Action: ActionRead, Product: "claude-code",
		Resource: Resource{Hosts: []string{string(long)}},
	}); err == nil {
		t.Fatal("超出长度上限的请求资源应显式报错")
	}
}
