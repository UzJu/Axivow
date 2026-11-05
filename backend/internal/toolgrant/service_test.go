package toolgrant

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

const (
	testOrg   = "00000000-0000-4000-8000-0000000000a1"
	otherOrg  = "00000000-0000-4000-8000-0000000000a2"
	testAgent = "installation-1"
)

type fakeStore struct {
	grants map[string][]Grant
	seq    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{grants: make(map[string][]Grant)}
}

func (f *fakeStore) CreateToolGrant(_ context.Context, grant Grant) (Grant, error) {
	for _, existing := range f.grants[grant.OrganizationID] {
		if existing.RevokedAt == nil && existing.Principal == grant.Principal &&
			existing.Product == grant.Product && existing.ToolPattern == grant.ToolPattern &&
			existing.Effect == grant.Effect && existing.Source == grant.Source &&
			reflect.DeepEqual(existing.AllowedActions, grant.AllowedActions) &&
			reflect.DeepEqual(existing.ResourceScope, grant.ResourceScope) &&
			reflect.DeepEqual(existing.Constraints, grant.Constraints) {
			return existing, nil
		}
	}
	f.seq++
	grant.ID = "grant-" + string(rune('0'+f.seq))
	f.grants[grant.OrganizationID] = append(f.grants[grant.OrganizationID], grant)
	return grant, nil
}

func (f *fakeStore) GetToolGrant(_ context.Context, orgID, grantID string) (Grant, error) {
	for _, grant := range f.grants[orgID] {
		if grant.ID == grantID {
			return grant, nil
		}
	}
	return Grant{}, ErrNotFound
}

func (f *fakeStore) ListToolGrants(_ context.Context, orgID string, filter ListFilter) ([]Grant, string, error) {
	out := make([]Grant, 0)
	for _, grant := range f.grants[orgID] {
		if filter.PrincipalType != "" && grant.Principal.Type != filter.PrincipalType {
			continue
		}
		if filter.PrincipalID != "" && grant.Principal.ID != filter.PrincipalID {
			continue
		}
		if filter.Product != "" && grant.Product != filter.Product {
			continue
		}
		if filter.ToolPattern != "" && grant.ToolPattern != filter.ToolPattern {
			continue
		}
		if filter.Source != "" && grant.Source != filter.Source {
			continue
		}
		if filter.ActiveOnly && !grant.Active(time.Now()) {
			continue
		}
		out = append(out, grant)
	}
	return out, "", nil
}

func (f *fakeStore) RevokeToolGrant(_ context.Context, orgID, grantID string, now time.Time) (Grant, error) {
	for i, grant := range f.grants[orgID] {
		if grant.ID != grantID {
			continue
		}
		if grant.RevokedAt != nil {
			return grant, nil
		}
		if grant.ExpiresAt != nil && !grant.ExpiresAt.After(now) {
			return Grant{}, ErrGrantExpired
		}
		revoked := now
		grant.RevokedAt = &revoked
		f.grants[orgID][i] = grant
		return grant, nil
	}
	return Grant{}, ErrNotFound
}

func (f *fakeStore) ListToolGrantsForPrincipal(_ context.Context, orgID string, principal Principal, product string) ([]Grant, error) {
	out := make([]Grant, 0)
	for _, grant := range f.grants[orgID] {
		if grant.Principal == principal && grant.Product == product {
			out = append(out, grant)
		}
	}
	return out, nil
}

var fixedNow = time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

func testService(store *fakeStore) *service {
	return newService(store, func() time.Time { return fixedNow })
}

func mustCreate(t *testing.T, svc *service, in CreateInput) Grant {
	t.Helper()
	grant, err := svc.Create(context.Background(), testOrg, "user-admin", in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return grant
}

func agentPrincipal() Principal {
	return Principal{Type: PrincipalAgent, ID: testAgent}
}

func baseInput() CreateInput {
	return CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__github__create_issue",
		AllowedActions: []Action{ActionExecute},
		Source:         SourcePolicy,
	}
}

func authorize(t *testing.T, svc *service, req AuthorizeRequest) Decision {
	t.Helper()
	decision, err := svc.Authorize(context.Background(), testOrg, agentPrincipal(), req)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	return decision
}

func TestAuthorizeExactAndGlobMatch(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	exact := mustCreate(t, svc, baseInput())
	glob := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__filesystem__*",
		AllowedActions: []Action{ActionExecute},
	})

	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionAllow || decision.GrantID != exact.ID || decision.ReasonCode != ReasonGrantMatched {
		t.Fatalf("exact match = %#v，期望 allow grant %s", decision, exact.ID)
	}
	decision = authorize(t, svc, AuthorizeRequest{ToolName: "mcp__filesystem__read_file", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionAllow || decision.GrantID != glob.ID {
		t.Fatalf("glob match = %#v，期望 allow grant %s", decision, glob.ID)
	}
}

func TestAuthorizeActionMismatchDenies(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	grant := mustCreate(t, svc, baseInput())
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionWrite, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonActionNotAllowed || decision.GrantID != grant.ID {
		t.Fatalf("decision = %#v，期望 action_not_allowed deny", decision)
	}
}

func TestAuthorizeScopeMatchAndMismatch(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__filesystem__*",
		AllowedActions: []Action{ActionRead},
		ResourceScope: ResourceScope{
			Paths:       []string{"/workspace/"},
			Hosts:       []string{"API.Example.com"},
			DataClasses: []string{"credential"},
		},
	})

	allow := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read_file", Action: ActionRead, Product: "claude-code",
		Resource: Resource{Paths: []string{"/workspace/sub/a.txt"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"CREDENTIAL"}},
	})
	if allow.Effect != DecisionAllow {
		t.Fatalf("scope allow = %#v", allow)
	}
	deny := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read_file", Action: ActionRead, Product: "claude-code",
		Resource: Resource{Paths: []string{"/etc/passwd"}, Hosts: []string{"api.example.com"}, DataClasses: []string{"credential"}},
	})
	if deny.Effect != DecisionDeny || deny.ReasonCode != ReasonScopeMismatch {
		t.Fatalf("scope deny = %#v", deny)
	}
	missing := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read_file", Action: ActionRead, Product: "claude-code",
		Resource: Resource{Paths: []string{"/workspace/a.txt"}},
	})
	if missing.Effect != DecisionDeny || missing.ReasonCode != ReasonScopeMismatch {
		t.Fatalf("missing host = %#v，期望 fail-closed", missing)
	}
}

func TestAuthorizeExpiredAndRevokedDeny(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	past := fixedNow.Add(-time.Minute)
	expiredGrant, err := svc.Create(context.Background(), testOrg, "admin", CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__old__*",
		AllowedActions: []Action{ActionExecute},
		ExpiresAt:      ptrTime(fixedNow.Add(time.Minute)),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_ = expiredGrant
	// 直接在 store 中写入过期记录，模拟时间推进后的持久化状态。
	store.grants[testOrg][0].ExpiresAt = &past
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__old__run", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantExpired {
		t.Fatalf("expired = %#v", decision)
	}

	revokedStore := newFakeStore()
	revokedSvc := testService(revokedStore)
	grant := mustCreate(t, revokedSvc, baseInput())
	if _, err := revokedSvc.Revoke(context.Background(), testOrg, grant.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	decision = authorize(t, revokedSvc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonGrantRevoked {
		t.Fatalf("revoked = %#v", decision)
	}
}

func TestAuthorizeExplicitDenyWinsOverAllow(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	mustCreate(t, svc, baseInput())
	deny := mustCreate(t, svc, CreateInput{
		Principal:   agentPrincipal(),
		Product:     "claude-code",
		ToolPattern: "mcp__github__*",
		Effect:      EffectDeny,
		Source:      SourcePolicy,
	})
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionDeny || decision.ReasonCode != ReasonExplicitDeny || decision.GrantID != deny.ID {
		t.Fatalf("explicit deny = %#v", decision)
	}
}

func TestAuthorizeNoGrantRiskPolicy(t *testing.T) {
	svc := testService(newFakeStore())
	read := authorize(t, svc, AuthorizeRequest{ToolName: "Read", Action: ActionExecute, Product: "claude-code"})
	if read.Effect != DecisionAllow || read.ReasonCode != ReasonLowRiskReadOnly || read.GrantID != "" {
		t.Fatalf("safe read = %#v", read)
	}
	bash := authorize(t, svc, AuthorizeRequest{ToolName: "Bash", Action: ActionExecute, Product: "claude-code"})
	if bash.Effect != DecisionRequireApproval || bash.ReasonCode != ReasonHighRiskNoGrant {
		t.Fatalf("bash = %#v", bash)
	}
	unknown := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__unknown__do", Action: ActionExecute, Product: "claude-code"})
	if unknown.Effect != DecisionRequireApproval || unknown.ReasonCode != ReasonUnknownToolNoGrant {
		t.Fatalf("unknown = %#v", unknown)
	}
	writeSafe := authorize(t, svc, AuthorizeRequest{ToolName: "Read", Action: ActionWrite, Product: "claude-code"})
	if writeSafe.Effect != DecisionRequireApproval {
		t.Fatalf("read tool write action = %#v", writeSafe)
	}
}

func TestAuthorizeGrantRequiresApproval(t *testing.T) {
	svc := testService(newFakeStore())
	grant := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__deploy__*",
		AllowedActions: []Action{ActionExecute},
		Constraints:    Constraints{ApprovalRequired: true, TTLSeconds: 900},
	})
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__deploy__apply", Action: ActionExecute, Product: "claude-code"})
	if decision.Effect != DecisionRequireApproval || decision.GrantID != grant.ID || decision.ReasonCode != ReasonGrantRequiresApproval {
		t.Fatalf("approval grant = %#v", decision)
	}
}

func TestAuthorizePicksMostSpecificGrant(t *testing.T) {
	svc := testService(newFakeStore())
	glob := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__*",
		AllowedActions: []Action{ActionExecute},
		Constraints:    Constraints{ApprovalRequired: true},
	})
	exact := mustCreate(t, svc, baseInput())
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if decision.GrantID != exact.ID || decision.Effect != DecisionAllow {
		t.Fatalf("exact 应优先于 glob: %#v", decision)
	}
	// 同一 pattern 下的多个 allow：approval_required 更严格，应被选中。
	decision = authorize(t, svc, AuthorizeRequest{ToolName: "mcp__filesystem__read", Action: ActionExecute, Product: "claude-code"})
	if decision.GrantID != glob.ID || decision.Effect != DecisionRequireApproval {
		t.Fatalf("glob selection = %#v", decision)
	}
}

func TestAuthorizeCrossOrganizationIsolation(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	grant := mustCreate(t, svc, CreateInput{
		Principal:      Principal{Type: PrincipalUser, ID: "user-1"},
		Product:        "claude-code",
		ToolPattern:    "mcp__github__create_issue",
		AllowedActions: []Action{ActionExecute},
	})
	if _, err := svc.Get(context.Background(), otherOrg, grant.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨组织 Get err = %v，期望 ErrNotFound", err)
	}
	decision, err := svc.Authorize(context.Background(), otherOrg, Principal{Type: PrincipalUser, ID: "user-1"}, AuthorizeRequest{
		ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code",
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if decision.Effect != DecisionRequireApproval || decision.GrantID != "" {
		t.Fatalf("跨组织授权 = %#v，不得命中其他组织 grant", decision)
	}
}

func TestCreateValidationAndIdempotency(t *testing.T) {
	svc := testService(newFakeStore())
	if _, err := svc.Create(context.Background(), testOrg, "admin", CreateInput{
		Principal: agentPrincipal(), Product: "claude-code", ToolPattern: "mcp__x__*",
		AllowedActions: []Action{ActionExecute}, Constraints: Constraints{MaxCalls: 5},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("max_calls err = %v，期望 ErrInvalidInput", err)
	}
	if _, err := svc.Create(context.Background(), testOrg, "admin", CreateInput{
		Principal: agentPrincipal(), Product: "claude-code", ToolPattern: "mcp__*__x",
		AllowedActions: []Action{ActionExecute},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("非法通配 err = %v，期望 ErrInvalidInput", err)
	}
	first := mustCreate(t, svc, baseInput())
	second := mustCreate(t, svc, baseInput())
	if first.ID != second.ID {
		t.Fatalf("重复创建未幂等: %s / %s", first.ID, second.ID)
	}
	revoked, err := svc.Revoke(context.Background(), testOrg, first.ID)
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("Revoke = %#v, %v", revoked, err)
	}
	again, err := svc.Revoke(context.Background(), testOrg, first.ID)
	if err != nil || again.RevokedAt == nil {
		t.Fatalf("重复撤销未幂等: %#v, %v", again, err)
	}
	if _, err := svc.Revoke(context.Background(), testOrg, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知 grant err = %v，期望 ErrNotFound", err)
	}
}

func TestAuthorizeMCPNormalizationMatch(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	canonical := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp:github/create_issue",
		AllowedActions: []Action{ActionExecute},
	})
	raw := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if raw.Effect != DecisionAllow || raw.GrantID != canonical.ID {
		t.Fatalf("canonical grant 应匹配原始 mcp__ 标识: %#v", raw)
	}
	if raw.NormalizedTool != "mcp:github/create_issue" {
		t.Fatalf("NormalizedTool = %q", raw.NormalizedTool)
	}

	rawGlob := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code2",
		ToolPattern:    "mcp__filesystem__*",
		AllowedActions: []Action{ActionRead},
	})
	canonicalReq := authorize(t, svc, AuthorizeRequest{ToolName: "mcp:filesystem/read_file", Action: ActionRead, Product: "claude-code2"})
	if canonicalReq.Effect != DecisionAllow || canonicalReq.GrantID != rawGlob.ID {
		t.Fatalf("原始 glob grant 应匹配规范化标识: %#v", canonicalReq)
	}

	canonicalGlob := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code3",
		ToolPattern:    "mcp:gitlab/*",
		AllowedActions: []Action{ActionExecute},
	})
	decision := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__gitlab__merge_request", Action: ActionExecute, Product: "claude-code3"})
	if decision.Effect != DecisionAllow || decision.GrantID != canonicalGlob.ID {
		t.Fatalf("规范化 glob grant 匹配失败: %#v", decision)
	}
}

func TestAuthorizeDataEgressNoGrantRequiresApproval(t *testing.T) {
	svc := testService(newFakeStore())
	for _, action := range []Action{ActionDataEgress, ActionNetwork} {
		decision := authorize(t, svc, AuthorizeRequest{ToolName: "WebFetch", Action: action, Product: "claude-code"})
		if decision.Effect != DecisionRequireApproval {
			t.Fatalf("action %s = %#v，期望 require_approval", action, decision)
		}
	}
	egress := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__http__post", Action: ActionDataEgress, Product: "claude-code"})
	if egress.Effect != DecisionRequireApproval || egress.ReasonCode != ReasonDataEgressNoGrant {
		t.Fatalf("data:egress = %#v", egress)
	}
}

func TestAuthorizeDataReadRiskPolicy(t *testing.T) {
	svc := testService(newFakeStore())
	public := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__filesystem__read_file", Action: ActionDataRead, Product: "claude-code",
		Resource: Resource{DataClasses: []string{"public"}},
	})
	if public.Effect != DecisionAllow || public.ReasonCode != ReasonLowRiskReadOnly {
		t.Fatalf("public data:read = %#v", public)
	}
	for _, class := range []string{"credential", "SECRET"} {
		decision := authorize(t, svc, AuthorizeRequest{
			ToolName: "read", Action: ActionDataRead, Product: "claude-code",
			Resource: Resource{DataClasses: []string{class}},
		})
		if decision.Effect != DecisionRequireApproval || decision.ReasonCode != ReasonSensitiveDataNoGrant {
			t.Fatalf("敏感分类 %q = %#v", class, decision)
		}
	}
}

func TestAuthorizeMCPWithoutGrantRiskPolicy(t *testing.T) {
	svc := testService(newFakeStore())
	readOnly := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__search_code", Action: ActionRead, Product: "claude-code"})
	if readOnly.Effect != DecisionAllow || readOnly.ReasonCode != ReasonLowRiskReadOnly {
		t.Fatalf("只读 MCP 工具 = %#v", readOnly)
	}
	highRisk := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__create_issue", Action: ActionExecute, Product: "claude-code"})
	if highRisk.Effect != DecisionRequireApproval || highRisk.ReasonCode != ReasonUnknownToolNoGrant {
		t.Fatalf("未知 MCP 工具 = %#v", highRisk)
	}
	writeAction := authorize(t, svc, AuthorizeRequest{ToolName: "mcp__github__search_code", Action: ActionWrite, Product: "claude-code"})
	if writeAction.Effect != DecisionRequireApproval {
		t.Fatalf("只读 MCP 工具上的写动作 = %#v", writeAction)
	}
}

func TestCreateDataClassesAndActionAliases(t *testing.T) {
	svc := testService(newFakeStore())
	grant := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__http__*",
		AllowedActions: []Action{ActionNetwork, ActionDataEgress, "egress"},
		ResourceScope: ResourceScope{
			DataClasses: []string{"CREDENTIAL", "source_code", "credential"},
		},
	})
	if len(grant.AllowedActions) != 2 {
		t.Fatalf("egress 别名未去重: %#v", grant.AllowedActions)
	}
	for _, action := range grant.AllowedActions {
		if action != ActionNetwork && action != ActionDataEgress {
			t.Fatalf("allowed_actions = %#v", grant.AllowedActions)
		}
	}
	if !reflect.DeepEqual(grant.ResourceScope.DataClasses, []string{"credential", "source_code"}) {
		t.Fatalf("data_classes = %#v", grant.ResourceScope.DataClasses)
	}
	if _, err := svc.Create(context.Background(), testOrg, "admin", CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__http__*",
		AllowedActions: []Action{ActionDataEgress},
		ResourceScope:  ResourceScope{DataClasses: []string{"bogus_class"}},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("未知 data_class err = %v，期望 ErrInvalidInput", err)
	}

	// network grant 应能授权 data:egress 请求，反之亦然。
	decision := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__http__post", Action: ActionDataEgress, Product: "claude-code",
		Resource: Resource{DataClasses: []string{"credential"}},
	})
	if decision.Effect != DecisionAllow || decision.GrantID != grant.ID {
		t.Fatalf("network grant 未授权 data:egress: %#v", decision)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
