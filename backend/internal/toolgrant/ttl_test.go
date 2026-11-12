package toolgrant

import (
	"context"
	"testing"
	"time"
)

// S4：constraints.ttl_seconds 是 grant 从创建时刻起算的有效期，不是单次工具
// 执行超时。Authorize 只比较绝对 expires_at，不按“当前时间 + TTL”重算。

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

func ttlService(t *testing.T, clock *testClock) (*service, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	return newService(store, clock.Now), store
}

func ttlInput(ttl int, expires *time.Time) CreateInput {
	return CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__github__create_issue",
		AllowedActions: []Action{ActionExecute},
		Constraints:    Constraints{TTLSeconds: ttl},
		ExpiresAt:      expires,
	}
}

func TestCreateTTLBecomesAbsoluteExpiry(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)

	cases := []struct {
		name      string
		ttl       int
		expires   *time.Time
		wantNil   bool
		wantAfter time.Duration // 相对 clock.now
	}{
		{name: "TTL 转成绝对到期", ttl: 60, wantAfter: 60 * time.Second},
		{name: "TTL=0 无显式到期", ttl: 0, wantNil: true},
		{
			name:      "TTL=0 用显式到期",
			ttl:       0,
			expires:   ptrTime(fixedNow.Add(2 * time.Hour)),
			wantAfter: 2 * time.Hour,
		},
		{
			name:      "显式到期更早取显式",
			ttl:       600,
			expires:   ptrTime(fixedNow.Add(60 * time.Second)),
			wantAfter: 60 * time.Second,
		},
		{
			name:      "TTL 更早取 TTL",
			ttl:       60,
			expires:   ptrTime(fixedNow.Add(600 * time.Second)),
			wantAfter: 60 * time.Second,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grant := mustCreate(t, svc, CreateInput{
				Principal:      agentPrincipal(),
				Product:        "claude-code",
				ToolPattern:    "mcp__" + tc.name + "__x",
				AllowedActions: []Action{ActionExecute},
				Constraints:    Constraints{TTLSeconds: tc.ttl},
				ExpiresAt:      tc.expires,
			})
			if tc.wantNil {
				if grant.ExpiresAt != nil {
					t.Fatalf("expires_at = %v，期望无限制", grant.ExpiresAt)
				}
				return
			}
			if grant.ExpiresAt == nil {
				t.Fatal("expires_at 为空，TTL 未落成有效期")
			}
			want := clock.now.Add(tc.wantAfter)
			if !grant.ExpiresAt.Equal(want) {
				t.Fatalf("expires_at = %v，期望 %v", grant.ExpiresAt, want)
			}
			if grant.CreatedAt.IsZero() || !grant.CreatedAt.Equal(clock.now.UTC()) {
				t.Fatalf("created_at = %v，期望创建时刻 %v（UTC）", grant.CreatedAt, clock.now.UTC())
			}
		})
	}
}

func TestAuthorizeTTLBoundaryUsesFixedClock(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)
	mustCreate(t, svc, ttlInput(1, nil))

	request := AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"}
	if decision := authorize(t, svc, request); decision.Effect != DecisionAllow {
		t.Fatalf("创建后应立即允许: %#v", decision)
	}

	clock.now = fixedNow.Add(500 * time.Millisecond)
	if decision := authorize(t, svc, request); decision.Effect != DecisionAllow {
		t.Fatalf("0.5 秒时应允许: %#v", decision)
	}

	// 到期边界使用 now >= expires_at 拒绝。
	clock.now = fixedNow.Add(time.Second)
	if decision := authorize(t, svc, request); decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantExpired {
		t.Fatalf("恰好 1 秒必须拒绝: %#v", decision)
	}

	clock.now = fixedNow.Add(2 * time.Second)
	if decision := authorize(t, svc, request); decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantExpired {
		t.Fatalf("2 秒必须拒绝: %#v", decision)
	}
}

// 重复创建/重复判定都不得续期；已有 grant 命中时返回原到期。
func TestCreateAndAuthorizeDoNotRenew(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)
	first := mustCreate(t, svc, ttlInput(60, nil))
	if first.ExpiresAt == nil {
		t.Fatal("expires_at 为空")
	}
	original := *first.ExpiresAt

	clock.now = fixedNow.Add(30 * time.Second)
	again := mustCreate(t, svc, ttlInput(60, nil))
	if again.ID != first.ID {
		t.Fatalf("重复创建未幂等: %s vs %s", again.ID, first.ID)
	}
	if again.ExpiresAt == nil || !again.ExpiresAt.Equal(original) {
		t.Fatalf("重复创建续期了: %v，期望 %v", again.ExpiresAt, original)
	}

	for i := 0; i < 3; i++ {
		authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	}
	grants, _, _ := svc.List(context.Background(), testOrg, ListFilter{})
	if len(grants) != 1 || grants[0].ExpiresAt == nil || !grants[0].ExpiresAt.Equal(original) {
		t.Fatalf("重复判定改变了到期时间: %#v", grants)
	}
}

func TestCreateRejectsInvalidTTL(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)
	for _, ttl := range []int{-1, MaxTTLSeconds + 1} {
		if _, err := svc.Create(context.Background(), testOrg, "admin", ttlInput(ttl, nil)); err == nil {
			t.Fatalf("ttl=%d 应被拒绝", ttl)
		}
	}
}

// 审批 grant 遵循同一 TTL 规则，但继续受 15 分钟上限约束。
func TestCreateFromApprovalAppliesTTLAndCap(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)

	withTTL, err := svc.CreateFromApproval(context.Background(), testOrg, ApprovalGrantInput{
		Principal:         agentPrincipal(),
		Product:           "claude-code",
		Tool:              "mcp__github__create_issue",
		Action:            ActionExecute,
		ParamsHash:        "params-ttl",
		ApprovalRequestID: "11111111-1111-4111-8111-111111111111",
		TTLSeconds:        600,
	})
	if err != nil {
		t.Fatalf("CreateFromApproval: %v", err)
	}
	if withTTL.ExpiresAt == nil || !withTTL.ExpiresAt.Equal(clock.now.Add(10*time.Minute)) {
		t.Fatalf("审批 grant 到期 = %v，期望 10 分钟", withTTL.ExpiresAt)
	}

	capped, err := svc.CreateFromApproval(context.Background(), testOrg, ApprovalGrantInput{
		Principal:         agentPrincipal(),
		Product:           "claude-code",
		Tool:              "mcp__github__create_issue",
		Action:            ActionExecute,
		ParamsHash:        "params-capped",
		ApprovalRequestID: "22222222-2222-4222-8222-222222222222",
		TTLSeconds:        3600,
	})
	if err != nil {
		t.Fatalf("CreateFromApproval capped: %v", err)
	}
	if capped.ExpiresAt == nil || capped.ExpiresAt.After(clock.now.Add(MaxApprovalGrantTTL)) {
		t.Fatalf("审批 grant 超过 15 分钟: %v", capped.ExpiresAt)
	}

	explicitEarlier, err := svc.CreateFromApproval(context.Background(), testOrg, ApprovalGrantInput{
		Principal:         agentPrincipal(),
		Product:           "claude-code",
		Tool:              "mcp__github__create_issue",
		Action:            ActionExecute,
		ParamsHash:        "params-earlier",
		ApprovalRequestID: "33333333-3333-4333-8333-333333333333",
		TTLSeconds:        600,
		ExpiresAt:         ptrTime(fixedNow.Add(2 * time.Minute)),
	})
	if err != nil {
		t.Fatalf("CreateFromApproval earlier: %v", err)
	}
	if explicitEarlier.ExpiresAt == nil || !explicitEarlier.ExpiresAt.Equal(clock.now.Add(2*time.Minute)) {
		t.Fatalf("审批 grant 应取较早到期: %v", explicitEarlier.ExpiresAt)
	}

	if _, err := svc.CreateFromApproval(context.Background(), testOrg, ApprovalGrantInput{
		Principal:         agentPrincipal(),
		Product:           "claude-code",
		Tool:              "mcp__github__create_issue",
		Action:            ActionExecute,
		ParamsHash:        "params-expired",
		ApprovalRequestID: "44444444-4444-4444-8444-444444444444",
		ExpiresAt:         ptrTime(fixedNow.Add(-time.Minute)),
	}); err == nil {
		t.Fatal("过期审批到期时间应被拒绝")
	}
}

// 非法旧 TTL 不得被当成“无限制”：该 grant 拒绝使用并保留复核原因。
func TestAuthorizeRejectsInvalidLegacyTTL(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, store := ttlService(t, clock)
	grant := mustCreate(t, svc, ttlInput(0, nil))
	// 直接写入历史非法值，模拟未经校验的旧记录。
	store.grants[testOrg][0].Constraints.TTLSeconds = -5

	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantTTLInvalid || decision.GrantID != grant.ID {
		t.Fatalf("非法旧 TTL 必须拒绝: %#v", decision)
	}
}

// 撤销优先于任何 TTL 计算。
func TestRevokedGrantOverridesTTL(t *testing.T) {
	clock := &testClock{now: fixedNow}
	svc, _ := ttlService(t, clock)
	grant := mustCreate(t, svc, ttlInput(60, nil))
	if _, err := svc.Revoke(context.Background(), testOrg, grant.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantRevoked {
		t.Fatalf("撤销必须优先: %#v", decision)
	}
}
