package authorization

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

type fakeDelegationStore struct {
	delegations map[string]Delegation
	nextID      int
	err         error
	created     []Delegation
}

func newFakeDelegationStore() *fakeDelegationStore {
	return &fakeDelegationStore{delegations: map[string]Delegation{}}
}

func (f *fakeDelegationStore) CreateDelegation(_ context.Context, delegation Delegation) (Delegation, error) {
	if f.err != nil {
		return Delegation{}, f.err
	}
	f.nextID++
	delegation.ID = fmt.Sprintf("del-%d", f.nextID)
	f.delegations[delegation.ID] = delegation
	f.created = append(f.created, delegation)
	return delegation, nil
}

func (f *fakeDelegationStore) GetDelegation(_ context.Context, orgID, delegationID string) (Delegation, error) {
	if f.err != nil {
		return Delegation{}, f.err
	}
	delegation, ok := f.delegations[delegationID]
	if !ok || delegation.OrganizationID != orgID {
		return Delegation{}, ErrDelegationNotFound
	}
	return delegation, nil
}

func (f *fakeDelegationStore) ListDelegations(_ context.Context, orgID string, filter DelegationListFilter) ([]Delegation, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	out := make([]Delegation, 0, len(f.delegations))
	for _, delegation := range f.delegations {
		if delegation.OrganizationID != orgID {
			continue
		}
		if filter.ChildAgentID != "" && delegation.ChildAgentID != filter.ChildAgentID {
			continue
		}
		out = append(out, delegation)
	}
	return out, "", nil
}

func (f *fakeDelegationStore) RevokeDelegation(_ context.Context, orgID, delegationID string, now time.Time) (Delegation, error) {
	if f.err != nil {
		return Delegation{}, f.err
	}
	delegation, ok := f.delegations[delegationID]
	if !ok || delegation.OrganizationID != orgID {
		return Delegation{}, ErrDelegationNotFound
	}
	if delegation.RevokedAt != nil {
		return delegation, nil
	}
	if !delegation.ExpiresAt.After(now) {
		return Delegation{}, ErrDelegationExpired
	}
	delegation.RevokedAt = &now
	f.delegations[delegationID] = delegation
	return delegation, nil
}

func testDelegationService(now *time.Time) (*delegationService, *fakeDelegationStore) {
	store := newFakeDelegationStore()
	svc := newDelegationService(store, func() time.Time { return *now })
	return svc, store
}

func createTestRootDelegation(t *testing.T, svc *delegationService) Delegation {
	t.Helper()
	root, err := svc.Create(context.Background(), "org-1", "user-admin", identity.RoleSecurityAdmin, CreateDelegationInput{
		ParentAgentID:  "parent-1",
		ChildAgentID:   "child-1",
		Product:        "claude-code",
		AllowedActions: []DelegatedAction{DelegatedAction("tool:execute"), DelegatedActionDataEgress},
		ResourceScope:  DelegationScope{Paths: []string{"/workspace/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"}},
		TTL:            time.Hour,
	})
	if err != nil {
		t.Fatalf("Create root: %v", err)
	}
	return root
}

func TestDelegationCreateAndValidateParentToChild(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc, _ := testDelegationService(&now)
	root := createTestRootDelegation(t, svc)

	if len(root.AllowedActions) != 2 || root.MaxTTL != time.Hour || root.ChildAgentID != "child-1" {
		t.Fatalf("root = %#v", root)
	}

	child := Principal{
		Kind: PrincipalAgent, OrgID: "org-1", AgentID: "child-1", InstallationID: "child-1",
		Product: "claude-code", ParentAgentID: "parent-1", DelegationID: root.ID,
		Scopes: []string{"tool:execute"},
	}
	resource := Resource{
		Type: ResourceTool, ID: "tool-1", OwnerOrgID: "org-1",
		Paths: []string{"/workspace/project/main.go"}, Hosts: []string{"API.example.com"}, DataClasses: []string{"credential"},
	}
	if err := svc.Validate(context.Background(), child, ActionToolExecute, resource); err != nil {
		t.Fatalf("Validate child: %v", err)
	}

	// 链式委派：子 Agent 再向下委派，动作/范围/TTL 必须继续收窄。
	grandchild, err := svc.Create(context.Background(), "org-1", "child-1", "", CreateDelegationInput{
		ParentAgentID:      "child-1",
		ChildAgentID:       "child-2",
		Product:            "claude-code",
		AllowedActions:     []DelegatedAction{DelegatedAction("tool:execute")},
		ResourceScope:      DelegationScope{Paths: []string{"/workspace/project/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"}},
		TTL:                30 * time.Minute,
		ParentDelegationID: root.ID,
	})
	if err != nil {
		t.Fatalf("Create chained: %v", err)
	}
	grandchildPrincipal := Principal{
		Kind: PrincipalAgent, OrgID: "org-1", AgentID: "child-2", InstallationID: "child-2",
		Product: "claude-code", ParentAgentID: "child-1", DelegationID: grandchild.ID,
	}
	if err := svc.Validate(context.Background(), grandchildPrincipal, ActionToolExecute,
		Resource{
			Type: ResourceTool, OwnerOrgID: "org-1",
			Paths: []string{"/workspace/project/x"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"},
		}); err != nil {
		t.Fatalf("Validate grandchild: %v", err)
	}

	// 撤销祖先（root）后，整条子委派链立即失效。
	if _, err := svc.Revoke(context.Background(), "org-1", root.ID); err != nil {
		t.Fatalf("Revoke root: %v", err)
	}
	if err := svc.Validate(context.Background(), grandchildPrincipal, ActionToolExecute,
		Resource{
			Type: ResourceTool, OwnerOrgID: "org-1",
			Paths: []string{"/workspace/project/x"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"},
		}); !errors.Is(err, ErrDelegationRevoked) {
		t.Fatalf("祖先撤销后 Validate err = %v，期望 ErrDelegationRevoked", err)
	}
}

func TestDelegationCreateRejectsEscalation(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc, _ := testDelegationService(&now)
	root := createTestRootDelegation(t, svc)
	// 先建立一条更窄的链式父委派，后续用例只能继续收窄。
	narrow, err := svc.Create(context.Background(), "org-1", "child-1", "", CreateDelegationInput{
		ParentAgentID:      "child-1",
		ChildAgentID:       "child-3",
		Product:            "claude-code",
		AllowedActions:     []DelegatedAction{DelegatedAction("tool:execute")},
		ResourceScope:      DelegationScope{Paths: []string{"/workspace/project/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"}},
		TTL:                30 * time.Minute,
		ParentDelegationID: root.ID,
	})
	if err != nil {
		t.Fatalf("Create narrow parent: %v", err)
	}

	base := CreateDelegationInput{
		ParentAgentID:      "child-3",
		ChildAgentID:       "child-4",
		Product:            "claude-code",
		AllowedActions:     []DelegatedAction{DelegatedAction("tool:execute")},
		ResourceScope:      DelegationScope{Paths: []string{"/workspace/project/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"}},
		TTL:                30 * time.Minute,
		ParentDelegationID: narrow.ID,
	}
	cases := []struct {
		name string
		edit func(*CreateDelegationInput)
		want error
	}{
		{
			name: "动作超出父委派",
			edit: func(in *CreateDelegationInput) {
				in.AllowedActions = []DelegatedAction{DelegatedAction("tool:execute"), DelegatedActionDataEgress}
			},
			want: ErrDelegationScopeExceeded,
		},
		{
			name: "路径超出父委派",
			edit: func(in *CreateDelegationInput) {
				in.ResourceScope.Paths = []string{"/etc/"}
			},
			want: ErrDelegationScopeExceeded,
		},
		{
			name: "丢失父级受限维度",
			edit: func(in *CreateDelegationInput) {
				in.ResourceScope.Hosts = nil
			},
			want: ErrDelegationScopeExceeded,
		},
		{
			name: "数据分类超出父委派",
			edit: func(in *CreateDelegationInput) {
				in.ResourceScope.DataClasses = []string{"credential", "secret"}
			},
			want: ErrDelegationScopeExceeded,
		},
		{
			name: "TTL 超过父剩余有效期",
			edit: func(in *CreateDelegationInput) {
				in.TTL = 2 * time.Hour
			},
			want: ErrDelegationScopeExceeded,
		},
		{
			name: "未知数据分类",
			edit: func(in *CreateDelegationInput) {
				in.ResourceScope.DataClasses = []string{"bogus"}
			},
			want: ErrDelegationInvalid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			in.AllowedActions = append([]DelegatedAction(nil), base.AllowedActions...)
			in.ResourceScope.Paths = append([]string(nil), base.ResourceScope.Paths...)
			in.ResourceScope.Hosts = append([]string(nil), base.ResourceScope.Hosts...)
			in.ResourceScope.DataClasses = append([]string(nil), base.ResourceScope.DataClasses...)
			tc.edit(&in)
			if _, err := svc.Create(context.Background(), "org-1", "child-1", "", in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v，期望 %v", err, tc.want)
			}
		})
	}
}

func TestDelegationCreateRequiresDelegatePermission(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc, _ := testDelegationService(&now)
	_, err := svc.Create(context.Background(), "org-1", "user-viewer", identity.RoleViewer, CreateDelegationInput{
		ParentAgentID:  "parent-1",
		ChildAgentID:   "child-1",
		AllowedActions: []DelegatedAction{DelegatedActionExecute},
		TTL:            time.Hour,
	})
	if !errors.Is(err, ErrDelegationPermissionDenied) {
		t.Fatalf("err = %v，期望 ErrDelegationPermissionDenied", err)
	}
}

func TestDelegationValidateRejectsInvalidStateAndScope(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc, store := testDelegationService(&now)
	root := createTestRootDelegation(t, svc)

	valid := Principal{
		Kind: PrincipalAgent, OrgID: "org-1", AgentID: "child-1", InstallationID: "child-1",
		Product: "claude-code", ParentAgentID: "parent-1", DelegationID: root.ID,
	}
	resource := Resource{Type: ResourceTool, OwnerOrgID: "org-1", Paths: []string{"/workspace/x"}}

	cases := []struct {
		name      string
		mutate    func(*Delegation)
		principal Principal
		action    Action
		resource  Resource
		want      error
	}{
		{
			name:      "已过期",
			mutate:    func(d *Delegation) { d.ExpiresAt = now.Add(-time.Minute) },
			principal: valid, action: ActionToolExecute, resource: resource,
			want: ErrDelegationExpired,
		},
		{
			name:      "已撤销",
			mutate:    func(d *Delegation) { revoked := now.Add(-time.Minute); d.RevokedAt = &revoked },
			principal: valid, action: ActionToolExecute, resource: resource,
			want: ErrDelegationRevoked,
		},
		{
			name:      "子 Agent 不匹配",
			mutate:    func(*Delegation) {},
			principal: Principal{Kind: PrincipalAgent, OrgID: "org-1", AgentID: "other", DelegationID: root.ID},
			action:    ActionToolExecute, resource: resource,
			want: ErrDelegationInvalid,
		},
		{
			name:      "父 Agent 不匹配",
			mutate:    func(*Delegation) {},
			principal: Principal{Kind: PrincipalAgent, OrgID: "org-1", AgentID: "child-1", ParentAgentID: "other-parent", DelegationID: root.ID},
			action:    ActionToolExecute, resource: resource,
			want: ErrDelegationInvalid,
		},
		{
			name:      "跨组织",
			mutate:    func(*Delegation) {},
			principal: Principal{Kind: PrincipalAgent, OrgID: "org-2", AgentID: "child-1", DelegationID: root.ID},
			action:    ActionToolExecute, resource: Resource{Type: ResourceTool, OwnerOrgID: "org-2", Paths: []string{"/workspace/x"}},
			// 跨组织按不存在处理（fail closed），与 Evaluator 的 delegation_invalid 一致。
			want: ErrDelegationNotFound,
		},
		{
			name:      "动作未覆盖",
			mutate:    func(*Delegation) {},
			principal: valid, action: ActionRuntimeKillSession, resource: resource,
			want: ErrDelegationScopeExceeded,
		},
		{
			name:      "资源路径未覆盖",
			mutate:    func(*Delegation) {},
			principal: valid, action: ActionToolExecute,
			resource: Resource{Type: ResourceTool, OwnerOrgID: "org-1", Paths: []string{"/etc/passwd"}},
			want:     ErrDelegationScopeExceeded,
		},
		{
			name:      "资源维度缺失",
			mutate:    func(*Delegation) {},
			principal: valid, action: ActionToolExecute,
			resource: Resource{Type: ResourceTool, OwnerOrgID: "org-1", Paths: []string{"/workspace/x"}},
			want:     ErrDelegationScopeExceeded,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			delegation := store.delegations[root.ID]
			tc.mutate(&delegation)
			store.delegations[root.ID] = delegation
			err := svc.Validate(context.Background(), tc.principal, tc.action, tc.resource)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v，期望 %v", err, tc.want)
			}
			// 恢复基线，避免用例之间互相影响。
			store.delegations[root.ID] = root
		})
	}
}

func TestDelegationRevokeIdempotent(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	svc, _ := testDelegationService(&now)
	root := createTestRootDelegation(t, svc)

	revoked, err := svc.Revoke(context.Background(), "org-1", root.ID)
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("Revoke = %#v, %v", revoked, err)
	}
	again, err := svc.Revoke(context.Background(), "org-1", root.ID)
	if err != nil || again.RevokedAt == nil {
		t.Fatalf("重复 Revoke = %#v, %v", again, err)
	}
	if _, err := svc.Revoke(context.Background(), "org-2", root.ID); !errors.Is(err, ErrDelegationNotFound) {
		t.Fatalf("跨组织 Revoke err = %v，期望 ErrDelegationNotFound", err)
	}
}

type fakeDelegationLookup struct {
	delegations map[string]Delegation
	err         error
}

func (f *fakeDelegationLookup) LookupDelegation(_ context.Context, orgID, delegationID string) (Delegation, error) {
	if f.err != nil {
		return Delegation{}, f.err
	}
	delegation, ok := f.delegations[delegationID]
	if !ok || delegation.OrganizationID != orgID {
		return Delegation{}, ErrDelegationNotFound
	}
	return delegation, nil
}

func TestEvaluatorDelegationIntegration(t *testing.T) {
	now := time.Now()
	agent := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		ParentAgentID: "parent-1", DelegationID: "del-1",
		Scopes: []string{string(ActionRuntimeKillSession)},
	}
	delegation := Delegation{
		ID: "del-1", OrganizationID: testOrg, ParentAgentID: "parent-1", ChildAgentID: "agent-1",
		AllowedActions: []DelegatedAction{DelegatedAction(ActionRuntimeKillSession)},
		ExpiresAt:      now.Add(time.Hour),
	}
	lookup := &fakeDelegationLookup{delegations: map[string]Delegation{"del-1": delegation}}
	evaluator := testEvaluator().WithDelegations(lookup)
	session := Resource{Type: ResourceSession, ID: "sess-1", OwnerOrgID: testOrg}

	if got := evaluator.Evaluate(context.Background(), agent, ActionRuntimeKillSession, session); got.Effect != EffectRequireApproval {
		t.Fatalf("合法委派判定 = (%s, %s)，期望 require_approval", got.Effect, got.ReasonCode)
	}

	// 无委派 principal 路径不变。
	noDelegation := agent
	noDelegation.DelegationID = ""
	noDelegation.ParentAgentID = ""
	if got := evaluator.Evaluate(context.Background(), noDelegation, ActionRuntimeKillSession, session); got.Effect != EffectRequireApproval {
		t.Fatalf("无委派判定 = (%s, %s)，期望 require_approval", got.Effect, got.ReasonCode)
	}

	cases := []struct {
		name      string
		mutate    func(*Delegation)
		lookupErr error
		want      string
	}{
		{
			name:   "动作超出委派",
			mutate: func(d *Delegation) { d.AllowedActions = []DelegatedAction{DelegatedActionDataEgress} },
			want:   ReasonDelegationScopeExceeded,
		},
		{
			name:   "委派已过期",
			mutate: func(d *Delegation) { d.ExpiresAt = now.Add(-time.Minute) },
			want:   ReasonDelegationExpired,
		},
		{
			name:   "委派已撤销",
			mutate: func(d *Delegation) { revoked := now.Add(-time.Minute); d.RevokedAt = &revoked },
			want:   ReasonDelegationRevoked,
		},
		{
			name:   "子 Agent 不匹配",
			mutate: func(d *Delegation) { d.ChildAgentID = "agent-2" },
			want:   ReasonDelegationInvalid,
		},
		{
			name:      "查询失败按无效处理",
			mutate:    func(*Delegation) {},
			lookupErr: errors.New("db down"),
			want:      ReasonDelegationInvalid,
		},
		{
			name:   "跨组织委派无效",
			mutate: func(d *Delegation) { d.OrganizationID = otherOrg },
			want:   ReasonDelegationInvalid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := delegation
			tc.mutate(&candidate)
			lookup.delegations["del-1"] = candidate
			lookup.err = tc.lookupErr
			defer func() { lookup.err = nil; lookup.delegations["del-1"] = delegation }()
			got := evaluator.Evaluate(context.Background(), agent, ActionRuntimeKillSession, session)
			if got.Effect != EffectDeny || got.ReasonCode != tc.want {
				t.Fatalf("判定 = (%s, %s)，期望 deny/%s", got.Effect, got.ReasonCode, tc.want)
			}
		})
	}
}

func TestEvaluatorDelegationChainAncestorRevoked(t *testing.T) {
	now := time.Now()
	parent := Delegation{
		ID: "del-parent", OrganizationID: testOrg, ParentAgentID: "root", ChildAgentID: "parent-1",
		AllowedActions: []DelegatedAction{DelegatedAction(ActionRuntimeKillSession)},
		ExpiresAt:      now.Add(2 * time.Hour),
	}
	child := Delegation{
		ID: "del-1", OrganizationID: testOrg, ParentAgentID: "parent-1", ChildAgentID: "agent-1",
		ParentDelegationID: "del-parent",
		AllowedActions:     []DelegatedAction{DelegatedAction(ActionRuntimeKillSession)},
		ExpiresAt:          now.Add(time.Hour),
	}
	lookup := &fakeDelegationLookup{delegations: map[string]Delegation{"del-1": child, "del-parent": parent}}
	evaluator := testEvaluator().WithDelegations(lookup)
	agent := Principal{
		Kind: PrincipalAgent, OrgID: testOrg, AgentID: "agent-1",
		InstallationID: "inst-1", EndpointID: "ep-1", Product: "claude-code",
		ParentAgentID: "parent-1", DelegationID: "del-1",
		Scopes: []string{string(ActionRuntimeKillSession)},
	}
	session := Resource{Type: ResourceSession, ID: "sess-1", OwnerOrgID: testOrg}
	if got := evaluator.Evaluate(context.Background(), agent, ActionRuntimeKillSession, session); got.Effect != EffectRequireApproval {
		t.Fatalf("合法链判定 = (%s, %s)，期望 require_approval", got.Effect, got.ReasonCode)
	}

	revoked := now.Add(-time.Minute)
	parent.RevokedAt = &revoked
	lookup.delegations["del-parent"] = parent
	got := evaluator.Evaluate(context.Background(), agent, ActionRuntimeKillSession, session)
	if got.Effect != EffectDeny || got.ReasonCode != ReasonDelegationRevoked {
		t.Fatalf("祖先撤销后判定 = (%s, %s)，期望 deny/%s", got.Effect, got.ReasonCode, ReasonDelegationRevoked)
	}
}
