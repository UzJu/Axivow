package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00081 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只要求编译，不在开发机执行。

const (
	delegationTestOrg      = "00000000-0000-4000-8000-0000000000f1"
	delegationTestOtherOrg = "00000000-0000-4000-8000-0000000000f2"
)

func TestAgentDelegationLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, delegationTestOrg, "org-delegation", "admin")
	bootstrapOrg(ctx, t, store, delegationTestOtherOrg, "org-delegation-other", "admin")
	svc := authorization.NewDelegationService(store)

	root, err := svc.Create(ctx, delegationTestOrg, "user-admin", identity.RolePlatformAdmin, authorization.CreateDelegationInput{
		ParentAgentID:  "parent-1",
		ChildAgentID:   "child-1",
		Product:        "claude-code",
		AllowedActions: []authorization.DelegatedAction{authorization.DelegatedAction("tool:execute"), authorization.DelegatedActionDataEgress},
		ResourceScope: authorization.DelegationScope{
			Paths:       []string{"/workspace/"},
			Hosts:       []string{"api.example.com"},
			DataClasses: []string{"credential", "source_code"},
		},
		TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if root.ID == "" || root.MaxTTL != time.Hour {
		t.Fatalf("root = %#v", root)
	}

	// 相同父/子/动作/范围/链的重复创建幂等。
	again, err := svc.Create(ctx, delegationTestOrg, "user-admin", identity.RolePlatformAdmin, authorization.CreateDelegationInput{
		ParentAgentID:  "parent-1",
		ChildAgentID:   "child-1",
		Product:        "claude-code",
		AllowedActions: []authorization.DelegatedAction{authorization.DelegatedAction("tool:execute"), authorization.DelegatedActionDataEgress},
		ResourceScope: authorization.DelegationScope{
			Paths:       []string{"/workspace/"},
			Hosts:       []string{"api.example.com"},
			DataClasses: []string{"credential", "source_code"},
		},
		TTL: time.Hour,
	})
	if err != nil || again.ID != root.ID {
		t.Fatalf("重复 Create = %#v, %v", again, err)
	}

	got, err := svc.Get(ctx, delegationTestOrg, root.ID)
	if err != nil || got.ChildAgentID != "child-1" || len(got.ResourceScope.DataClasses) != 2 {
		t.Fatalf("Get = %#v, %v", got, err)
	}
	if _, err := svc.Get(ctx, delegationTestOtherOrg, root.ID); !errors.Is(err, authorization.ErrDelegationNotFound) {
		t.Fatalf("跨组织 Get err = %v，期望 ErrDelegationNotFound", err)
	}
	list, _, err := svc.List(ctx, delegationTestOrg, authorization.DelegationListFilter{
		ChildAgentID: "child-1", ActiveOnly: true,
	})
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %#v, %v", list, err)
	}

	child := authorization.Principal{
		Kind: authorization.PrincipalAgent, OrgID: delegationTestOrg,
		AgentID: "child-1", InstallationID: "child-1", Product: "claude-code",
		ParentAgentID: "parent-1", DelegationID: root.ID,
	}
	resource := authorization.Resource{
		Type: authorization.ResourceTool, ID: "tool-1", OwnerOrgID: delegationTestOrg,
		Paths: []string{"/workspace/main.go"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"},
	}
	if err := svc.Validate(ctx, child, authorization.ActionToolExecute, resource); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := svc.Validate(ctx, child, authorization.ActionDataEgress, authorization.Resource{
		Type: authorization.ResourceTool, OwnerOrgID: delegationTestOrg, Hosts: []string{"evil.example.com"},
	}); !errors.Is(err, authorization.ErrDelegationScopeExceeded) {
		t.Fatalf("越界 Validate err = %v，期望 ErrDelegationScopeExceeded", err)
	}

	revoked, err := svc.Revoke(ctx, delegationTestOrg, root.ID)
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("Revoke = %#v, %v", revoked, err)
	}
	againRevoked, err := svc.Revoke(ctx, delegationTestOrg, root.ID)
	if err != nil || againRevoked.RevokedAt == nil {
		t.Fatalf("重复 Revoke = %#v, %v", againRevoked, err)
	}
	if err := svc.Validate(ctx, child, authorization.ActionToolExecute, resource); !errors.Is(err, authorization.ErrDelegationRevoked) {
		t.Fatalf("撤销后 Validate err = %v，期望 ErrDelegationRevoked", err)
	}

	// 撤销已过期但未撤销的记录返回冲突。
	expired, err := svc.Create(ctx, delegationTestOrg, "user-admin", identity.RolePlatformAdmin, authorization.CreateDelegationInput{
		ParentAgentID:  "parent-2",
		ChildAgentID:   "child-2",
		Product:        "claude-code",
		AllowedActions: []authorization.DelegatedAction{authorization.DelegatedActionExecute},
		TTL:            time.Minute,
	})
	if err != nil {
		t.Fatalf("Create expired candidate: %v", err)
	}
	if _, err := store.RevokeDelegation(ctx, delegationTestOrg, expired.ID, time.Now().Add(2*time.Minute)); !errors.Is(err, authorization.ErrDelegationExpired) {
		t.Fatalf("过期撤销 err = %v，期望 ErrDelegationExpired", err)
	}
}

func TestAgentDelegationChainRejectsEscalation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, delegationTestOrg, "org-delegation", "admin")
	svc := authorization.NewDelegationService(store)

	root, err := svc.Create(ctx, delegationTestOrg, "user-admin", identity.RolePlatformAdmin, authorization.CreateDelegationInput{
		ParentAgentID:  "parent-1",
		ChildAgentID:   "child-1",
		Product:        "claude-code",
		AllowedActions: []authorization.DelegatedAction{authorization.DelegatedAction("tool:execute")},
		ResourceScope:  authorization.DelegationScope{Paths: []string{"/workspace/"}},
		TTL:            time.Hour,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Create(ctx, delegationTestOrg, "child-1", "", authorization.CreateDelegationInput{
		ParentAgentID:      "child-1",
		ChildAgentID:       "child-2",
		Product:            "claude-code",
		AllowedActions:     []authorization.DelegatedAction{authorization.DelegatedActionDataEgress},
		ResourceScope:      authorization.DelegationScope{Paths: []string{"/workspace/project/"}},
		TTL:                30 * time.Minute,
		ParentDelegationID: root.ID,
	}); !errors.Is(err, authorization.ErrDelegationScopeExceeded) {
		t.Fatalf("动作扩大 err = %v，期望 ErrDelegationScopeExceeded", err)
	}
	if _, err := svc.Create(ctx, delegationTestOrg, "child-1", "", authorization.CreateDelegationInput{
		ParentAgentID:      "child-1",
		ChildAgentID:       "child-2",
		Product:            "claude-code",
		AllowedActions:     []authorization.DelegatedAction{authorization.DelegatedAction("tool:execute")},
		ResourceScope:      authorization.DelegationScope{Paths: []string{"/etc/"}},
		TTL:                30 * time.Minute,
		ParentDelegationID: root.ID,
	}); !errors.Is(err, authorization.ErrDelegationScopeExceeded) {
		t.Fatalf("范围扩大 err = %v，期望 ErrDelegationScopeExceeded", err)
	}
}
