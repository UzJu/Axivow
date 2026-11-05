package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/toolgrant"
)

// 注意：本文件是 PostgreSQL 集成测试，依赖 00075/00077 迁移和共享测试库
// axivow_test。运行会 DROP 并重建 public schema，必须与并行任务串行执行。
// 本任务只编译，不执行。

const (
	toolGrantTestOrg      = "00000000-0000-4000-8000-0000000000e1"
	toolGrantTestOtherOrg = "00000000-0000-4000-8000-0000000000e2"
	toolGrantTestAgent    = "install-tool-grant-1"
)

func TestToolGrantLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, toolGrantTestOrg, "org-tool-grant", "admin")
	bootstrapOrg(ctx, t, store, toolGrantTestOtherOrg, "org-tool-grant-other", "admin")
	svc := toolgrant.NewService(store)

	expires := time.Now().Add(time.Hour)
	created, err := svc.Create(ctx, toolGrantTestOrg, "user-admin", toolgrant.CreateInput{
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code",
		ToolPattern:    "mcp__github__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute, toolgrant.ActionDataEgress},
		ResourceScope:  toolgrant.ResourceScope{Paths: []string{"/workspace/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential", "source_code"}},
		Constraints:    toolgrant.Constraints{MaxBytes: 4096, TTLSeconds: 900, ApprovalRequired: true},
		Source:         toolgrant.SourcePolicy,
		ExpiresAt:      &expires,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	again, err := svc.Create(ctx, toolGrantTestOrg, "user-admin", toolgrant.CreateInput{
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code",
		ToolPattern:    "mcp__github__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute, toolgrant.ActionDataEgress},
		ResourceScope:  toolgrant.ResourceScope{Paths: []string{"/workspace/"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential", "source_code"}},
		Constraints:    toolgrant.Constraints{MaxBytes: 4096, TTLSeconds: 900, ApprovalRequired: true},
		Source:         toolgrant.SourcePolicy,
		ExpiresAt:      &expires,
	})
	if err != nil {
		t.Fatalf("重复 Create: %v", err)
	}
	if created.ID != again.ID {
		t.Fatalf("重复创建未幂等: %s / %s", created.ID, again.ID)
	}
	got, err := svc.Get(ctx, toolGrantTestOrg, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ToolPattern != "mcp__github__*" || len(got.AllowedActions) != 2 ||
		!reflect.DeepEqual(got.ResourceScope.Paths, []string{"/workspace/"}) ||
		!reflect.DeepEqual(got.ResourceScope.DataClasses, []string{"credential", "source_code"}) ||
		got.Constraints.MaxBytes != 4096 || !got.Constraints.ApprovalRequired {
		t.Fatalf("Get = %#v", got)
	}
	if _, err := svc.Get(ctx, toolGrantTestOtherOrg, created.ID); !errors.Is(err, toolgrant.ErrNotFound) {
		t.Fatalf("跨组织 Get err = %v，期望 ErrNotFound", err)
	}
	list, _, err := svc.List(ctx, toolGrantTestOrg, toolgrant.ListFilter{
		PrincipalType: toolgrant.PrincipalAgent, PrincipalID: toolGrantTestAgent, ActiveOnly: true,
	})
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %#v, %v", list, err)
	}
	revoked, err := svc.Revoke(ctx, toolGrantTestOrg, created.ID)
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("Revoke = %#v, %v", revoked, err)
	}
	revokedAgain, err := svc.Revoke(ctx, toolGrantTestOrg, created.ID)
	if err != nil || revokedAgain.RevokedAt == nil {
		t.Fatalf("重复 Revoke = %#v, %v", revokedAgain, err)
	}
	list, _, err = svc.List(ctx, toolGrantTestOrg, toolgrant.ListFilter{ActiveOnly: true})
	if err != nil || len(list) != 0 {
		t.Fatalf("ActiveOnly List = %#v, %v", list, err)
	}
	// 撤销后再次创建同一 grant 应生成新记录，而不是复活已撤销记录。
	createdAgain, err := svc.Create(ctx, toolGrantTestOrg, "user-admin", toolgrant.CreateInput{
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code",
		ToolPattern:    "mcp__github__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute},
		ResourceScope:  toolgrant.ResourceScope{Paths: []string{"/workspace/"}, Hosts: []string{"api.example.com"}},
		Constraints:    toolgrant.Constraints{MaxBytes: 4096, TTLSeconds: 900, ApprovalRequired: true},
		Source:         toolgrant.SourcePolicy,
		ExpiresAt:      &expires,
	})
	if err != nil || createdAgain.ID == created.ID {
		t.Fatalf("撤销后重建 = %#v, %v", createdAgain, err)
	}
}

func TestToolGrantRevokeExpiredConflict(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, toolGrantTestOrg, "org-tool-grant", "admin")
	past := time.Now().Add(-time.Minute)
	expired, err := store.CreateToolGrant(ctx, toolgrant.Grant{
		OrganizationID: toolGrantTestOrg,
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code",
		ToolPattern:    "mcp__old__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute},
		Effect:         toolgrant.EffectAllow,
		Source:         toolgrant.SourcePolicy,
		ExpiresAt:      &past,
		CreatedAt:      time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateToolGrant: %v", err)
	}
	if _, err := store.RevokeToolGrant(ctx, toolGrantTestOrg, expired.ID, time.Now()); !errors.Is(err, toolgrant.ErrGrantExpired) {
		t.Fatalf("撤销过期 grant err = %v，期望 ErrGrantExpired", err)
	}
}

func TestToolGrantListForPrincipalIncludesInactive(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, toolGrantTestOrg, "org-tool-grant", "admin")
	past := time.Now().Add(-time.Minute)
	active, err := store.CreateToolGrant(ctx, toolgrant.Grant{
		OrganizationID: toolGrantTestOrg,
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code", ToolPattern: "mcp__a__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute},
		Effect:         toolgrant.EffectAllow, Source: toolgrant.SourcePolicy,
		CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("CreateToolGrant(active): %v", err)
	}
	if _, err := store.CreateToolGrant(ctx, toolgrant.Grant{
		OrganizationID: toolGrantTestOrg,
		Principal:      toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent},
		Product:        "claude-code", ToolPattern: "mcp__b__*",
		AllowedActions: []toolgrant.Action{toolgrant.ActionExecute},
		Effect:         toolgrant.EffectAllow, Source: toolgrant.SourcePolicy,
		ExpiresAt: &past, CreatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("CreateToolGrant(expired): %v", err)
	}
	grants, err := store.ListToolGrantsForPrincipal(ctx, toolGrantTestOrg,
		toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent}, "claude-code")
	if err != nil || len(grants) != 2 {
		t.Fatalf("ListToolGrantsForPrincipal = %#v, %v", grants, err)
	}
	foundActive := false
	for _, grant := range grants {
		if grant.ID == active.ID {
			foundActive = true
		}
	}
	if !foundActive {
		t.Fatal("未返回有效 grant")
	}
	other, err := store.ListToolGrantsForPrincipal(ctx, toolGrantTestOtherOrg,
		toolgrant.Principal{Type: toolgrant.PrincipalAgent, ID: toolGrantTestAgent}, "claude-code")
	if err != nil || len(other) != 0 {
		t.Fatalf("跨组织/未 bootstrap 组织结果 = %#v, %v", other, err)
	}
}
