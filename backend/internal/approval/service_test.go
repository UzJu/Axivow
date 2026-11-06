package approval

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// fakeStore 用互斥锁模拟事务串行化。它不访问数据库，只验证领域规则与
// 并发审批时 grant 只被创建一次。
type fakeStore struct {
	mu       sync.Mutex
	now      func() time.Time
	requests map[string]*Request
	grants   map[string]*Grant
	nextID   int
}

func newFakeStore(now func() time.Time) *fakeStore {
	return &fakeStore{
		now:      now,
		requests: make(map[string]*Request),
		grants:   make(map[string]*Grant),
	}
}

func approvalKey(orgID, id string) string { return orgID + "|" + id }

func (f *fakeStore) cloneRequest(req *Request) Request {
	out := *req
	out.Grants = f.grantsForLocked(req.OrganizationID, req.ID)
	return out
}

func (f *fakeStore) grantsForLocked(orgID, requestID string) []Grant {
	var out []Grant
	for _, g := range f.grants {
		if g.OrganizationID == orgID && g.RequestID == requestID {
			out = append(out, *g)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func activeGrant(g Grant, now time.Time) bool {
	return g.ConsumedAt == nil && g.RevokedAt == nil && g.ExpiresAt.After(now)
}

func (f *fakeStore) CreateRequest(_ context.Context, req Request) (Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	for _, existing := range f.requests {
		if existing.OrganizationID == req.OrganizationID && existing.ParamsHash == req.ParamsHash &&
			existing.Status == StatusPending && existing.ExpiresAt.After(now) {
			return Request{}, ErrDuplicatePending
		}
	}
	f.nextID++
	req.ID = "req-" + strconv.Itoa(f.nextID)
	f.requests[approvalKey(req.OrganizationID, req.ID)] = &req
	return f.cloneRequest(&req), nil
}

// EnsureToolRequest 复用同一 tool tuple 的未过期 pending 请求。
func (f *fakeStore) EnsureToolRequest(_ context.Context, req Request) (Request, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.ToolContext == nil {
		return Request{}, false, ErrInvalidInput
	}
	now := f.now()
	for _, existing := range f.requests {
		if existing.OrganizationID != req.OrganizationID || existing.Status != StatusPending ||
			!existing.ExpiresAt.After(now) || existing.ToolContext == nil {
			continue
		}
		ctx := existing.ToolContext
		if ctx.PrincipalType == req.ToolContext.PrincipalType && ctx.PrincipalID == req.ToolContext.PrincipalID &&
			ctx.Product == req.ToolContext.Product && ctx.Tool == req.ToolContext.Tool &&
			ctx.Action == req.ToolContext.Action && ctx.ParamsHash == req.ToolContext.ParamsHash {
			return f.cloneRequest(existing), false, nil
		}
	}
	f.nextID++
	req.ID = "req-" + strconv.Itoa(f.nextID)
	stored := req
	f.requests[approvalKey(req.OrganizationID, req.ID)] = &stored
	return f.cloneRequest(&stored), true, nil
}

func (f *fakeStore) GetRequest(_ context.Context, orgID, requestID string) (Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.requests[approvalKey(orgID, requestID)]
	if !ok {
		return Request{}, ErrNotFound
	}
	return f.cloneRequest(req), nil
}

func (f *fakeStore) ListRequests(_ context.Context, orgID string, filter ListFilter) ([]Request, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Request
	for _, req := range f.requests {
		if req.OrganizationID != orgID {
			continue
		}
		if filter.Status != "" && req.Status != filter.Status {
			continue
		}
		if filter.Action != "" && req.Action != filter.Action {
			continue
		}
		if filter.TargetType != "" && req.TargetType != filter.TargetType {
			continue
		}
		if filter.TargetID != "" && req.TargetID != filter.TargetID {
			continue
		}
		if filter.RequestedBy != "" && req.RequestedBy != filter.RequestedBy {
			continue
		}
		out = append(out, f.cloneRequest(req))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, "", nil
}

func grantStateError(g Grant, now time.Time) error {
	switch {
	case activeGrant(g, now):
		return nil
	case g.ConsumedAt != nil:
		return ErrGrantConsumed
	case g.RevokedAt != nil:
		return ErrGrantRevoked
	default:
		return ErrGrantExpired
	}
}

func (f *fakeStore) ApproveRequest(_ context.Context, orgID, requestID, approvedBy, reason string, ttl time.Duration, now time.Time) (Request, Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.requests[approvalKey(orgID, requestID)]
	if !ok {
		return Request{}, Grant{}, ErrNotFound
	}
	switch req.Status {
	case StatusApproved:
		for _, g := range f.grants {
			if g.OrganizationID == orgID && g.RequestID == requestID && g.ApprovedBy == approvedBy {
				if err := grantStateError(*g, now); err != nil {
					return Request{}, Grant{}, err
				}
				return f.cloneRequest(req), *g, nil
			}
		}
		return Request{}, Grant{}, ErrAlreadyDecided
	case StatusDenied, StatusRevoked:
		return Request{}, Grant{}, ErrAlreadyDecided
	case StatusExpired:
		return Request{}, Grant{}, ErrRequestExpired
	}
	if req.RequestedBy == approvedBy {
		return Request{}, Grant{}, ErrSelfApproval
	}
	if !req.ExpiresAt.After(now) {
		req.Status = StatusExpired
		decided := now
		req.DecidedAt = &decided
		return Request{}, Grant{}, ErrRequestExpired
	}
	approved := map[string]bool{}
	for _, g := range f.grants {
		if g.OrganizationID != orgID || g.RequestID != requestID {
			continue
		}
		approved[g.ApprovedBy] = true
		if g.ApprovedBy != approvedBy {
			continue
		}
		switch {
		case activeGrant(*g, now):
			return f.cloneRequest(req), *g, nil
		case g.ConsumedAt != nil:
			return Request{}, Grant{}, ErrGrantConsumed
		case g.RevokedAt != nil:
			return Request{}, Grant{}, ErrGrantRevoked
		case !g.ExpiresAt.After(now):
			return Request{}, Grant{}, ErrGrantExpired
		}
	}
	f.nextID++
	grant := Grant{
		ID:             "grant-" + strconv.Itoa(f.nextID),
		RequestID:      requestID,
		OrganizationID: orgID,
		ApprovedBy:     approvedBy,
		ParamsHash:     req.ParamsHash,
		GrantedAt:      now,
		ExpiresAt:      now.Add(ttl),
		Reason:         reason,
	}
	f.grants[approvalKey(orgID, grant.ID)] = &grant
	approved[approvedBy] = true
	if len(approved) >= req.RequiredApprovals {
		req.Status = StatusApproved
		decided := now
		req.DecidedAt = &decided
	}
	return f.cloneRequest(req), grant, nil
}

func (f *fakeStore) DenyRequest(_ context.Context, orgID, requestID, decidedBy, reason string, now time.Time) (Request, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.requests[approvalKey(orgID, requestID)]
	if !ok {
		return Request{}, ErrNotFound
	}
	switch req.Status {
	case StatusDenied:
		return f.cloneRequest(req), nil
	case StatusApproved, StatusRevoked:
		return Request{}, ErrAlreadyDecided
	case StatusExpired:
		return Request{}, ErrRequestExpired
	}
	if !req.ExpiresAt.After(now) {
		req.Status = StatusExpired
		return Request{}, ErrRequestExpired
	}
	req.Status = StatusDenied
	req.Reason = reason
	decided := now
	req.DecidedAt = &decided
	return f.cloneRequest(req), nil
}

func (f *fakeStore) GetGrant(_ context.Context, orgID, grantID string) (Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	grant, ok := f.grants[approvalKey(orgID, grantID)]
	if !ok {
		return Grant{}, ErrNotFound
	}
	return *grant, nil
}

func (f *fakeStore) RevokeGrant(_ context.Context, orgID, grantID, revokedBy, reason string, now time.Time) (Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	grant, ok := f.grants[approvalKey(orgID, grantID)]
	if !ok {
		return Grant{}, ErrNotFound
	}
	switch {
	case grant.ConsumedAt != nil:
		return Grant{}, ErrGrantConsumed
	case grant.RevokedAt != nil:
		return *grant, nil
	case !grant.ExpiresAt.After(now):
		return Grant{}, ErrGrantExpired
	}
	revoked := now
	grant.RevokedAt = &revoked
	grant.Reason = reason
	req := f.requests[approvalKey(orgID, grant.RequestID)]
	if req != nil && req.Status == StatusApproved {
		othersActive := false
		for _, other := range f.grants {
			if other.OrganizationID == orgID && other.RequestID == grant.RequestID && other.ID != grant.ID && activeGrant(*other, now) {
				othersActive = true
				break
			}
		}
		if !othersActive {
			req.Status = StatusRevoked
			decided := now
			req.DecidedAt = &decided
		}
	}
	return *grant, nil
}

func (f *fakeStore) ConsumeGrant(_ context.Context, orgID, grantID, paramsHash string) (Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	grant, ok := f.grants[approvalKey(orgID, grantID)]
	if !ok {
		return Grant{}, ErrNotFound
	}
	now := f.now()
	req := f.requests[approvalKey(orgID, grant.RequestID)]
	switch {
	case grant.ConsumedAt != nil:
		return Grant{}, ErrGrantConsumed
	case grant.RevokedAt != nil:
		return Grant{}, ErrGrantRevoked
	case !grant.ExpiresAt.After(now):
		return Grant{}, ErrGrantExpired
	case grant.ParamsHash != paramsHash:
		return Grant{}, ErrParamsMismatch
	case req == nil || req.Status != StatusApproved:
		return Grant{}, ErrGrantInvalid
	}
	consumed := now
	grant.ConsumedAt = &consumed
	return *grant, nil
}

func (f *fakeStore) grantCount(orgID, requestID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, g := range f.grants {
		if g.OrganizationID == orgID && g.RequestID == requestID {
			count++
		}
	}
	return count
}

const (
	testOrg   = "00000000-0000-4000-8000-000000000001"
	otherOrg  = "00000000-0000-4000-8000-000000000002"
	testUser  = "user-a"
	testOther = "user-b"
)

func testClock(start time.Time) (func() time.Time, func(time.Duration)) {
	current := start
	return func() time.Time { return current }, func(d time.Duration) { current = current.Add(d) }
}

func createTestRequest(t *testing.T, svc Service) Request {
	t.Helper()
	req, err := svc.CreateRequest(context.Background(), testOrg, testUser, CreateInput{
		Action:     "runtime:kill_session",
		TargetType: "session",
		TargetID:   "session-1",
		ParamsHash: "hash-1",
		IntentHash: "intent-1",
		Reason:     "需要终止可疑会话",
		ExpiresIn:  time.Hour,
	})
	if err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	return req
}

func TestApproveRejectsSelfApproval(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	svc := newService(newFakeStore(now), now)
	req := createTestRequest(t, svc)

	_, _, err := svc.Approve(context.Background(), testOrg, req.ID, testUser, identity.RoleSecurityAdmin, "自己批自己", DefaultGrantTTL)
	if !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("err = %v，期望 ErrSelfApproval", err)
	}
}

func TestApproveRejectsExpiredRequest(t *testing.T) {
	now, advance := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	svc := newService(newFakeStore(now), now)
	req, err := svc.CreateRequest(context.Background(), testOrg, testUser, CreateInput{Action: "runtime:kill_session", TargetType: "session", TargetID: "s1", ParamsHash: "hash-expired", Reason: "过期测试", ExpiresIn: time.Minute})
	if err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	advance(2 * time.Minute)
	_, _, err = svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "迟到的审批", DefaultGrantTTL)
	if !errors.Is(err, ErrRequestExpired) {
		t.Fatalf("err = %v，期望 ErrRequestExpired", err)
	}
}

func TestApproveIsIdempotent(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	store := newFakeStore(now)
	svc := newService(store, now)
	req := createTestRequest(t, svc)
	first, grant1, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "同意", DefaultGrantTTL)
	if err != nil || first.Status != StatusApproved {
		t.Fatalf("第一次审批: %v / %s", err, first.Status)
	}
	second, grant2, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "再次同意", DefaultGrantTTL)
	if err != nil || grant1.ID != grant2.ID || second.Status != StatusApproved {
		t.Fatalf("重复审批 = %v / %s / %s，期望同一 grant 且 approved", err, grant1.ID, grant2.ID)
	}
	if got := store.grantCount(testOrg, req.ID); got != 1 {
		t.Fatalf("grant 数量 = %d，期望 1", got)
	}
}

func TestTwoApprovalsRequired(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	store := newFakeStore(now)
	svc := newService(store, now)
	req, err := svc.CreateRequest(context.Background(), testOrg, testUser, CreateInput{Action: "endpoint:uninstall", TargetType: "endpoint", TargetID: "ep-1", ParamsHash: "hash-2", Reason: "卸载需要双人审批", RequiredApprovals: 2, ExpiresIn: time.Hour})
	if err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	first, _, err := svc.Approve(context.Background(), testOrg, req.ID, "user-b", identity.RoleSecurityAdmin, "第一票", DefaultGrantTTL)
	if err != nil || first.Status != StatusPending {
		t.Fatalf("第一票: %v / %s，期望 pending", err, first.Status)
	}
	second, grant, err := svc.Approve(context.Background(), testOrg, req.ID, "user-c", identity.RoleSecurityAdmin, "第二票", DefaultGrantTTL)
	if err != nil || second.Status != StatusApproved {
		t.Fatalf("第二票: %v / %s，期望 approved", err, second.Status)
	}
	if _, err := svc.ConsumeGrant(context.Background(), testOrg, grant.ID, "hash-2"); err != nil {
		t.Fatalf("ConsumeGrant: %v", err)
	}
}

func TestRevokedGrantCannotBeConsumed(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	svc := newService(newFakeStore(now), now)
	req := createTestRequest(t, svc)
	_, grant, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "同意", DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if _, err := svc.RevokeGrant(context.Background(), testOrg, grant.ID, "user-c", identity.RoleSecurityAdmin, "撤销"); err != nil {
		t.Fatalf("RevokeGrant: %v", err)
	}
	if _, err := svc.ConsumeGrant(context.Background(), testOrg, grant.ID, "hash-1"); !errors.Is(err, ErrGrantRevoked) {
		t.Fatalf("ConsumeGrant err = %v，期望 ErrGrantRevoked", err)
	}
	if _, err := svc.ValidateGrant(context.Background(), testOrg, grant.ID, "hash-1"); !errors.Is(err, ErrGrantRevoked) {
		t.Fatalf("ValidateGrant err = %v，期望 ErrGrantRevoked", err)
	}
}

func TestConsumeGrantRejectsParamsMismatch(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	svc := newService(newFakeStore(now), now)
	req := createTestRequest(t, svc)
	_, grant, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "同意", DefaultGrantTTL)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if _, err := svc.ConsumeGrant(context.Background(), testOrg, grant.ID, "other-hash"); !errors.Is(err, ErrParamsMismatch) {
		t.Fatalf("err = %v，期望 ErrParamsMismatch", err)
	}
	if _, err := svc.ConsumeGrant(context.Background(), testOrg, grant.ID, "hash-1"); err != nil {
		t.Fatalf("哈希匹配时应可消费: %v", err)
	}
	if _, err := svc.ConsumeGrant(context.Background(), testOrg, grant.ID, "hash-1"); !errors.Is(err, ErrGrantConsumed) {
		t.Fatalf("重复消费 err = %v，期望 ErrGrantConsumed", err)
	}
}

func TestRequestsAreOrganizationScoped(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	svc := newService(newFakeStore(now), now)
	req := createTestRequest(t, svc)
	if _, err := svc.GetRequest(context.Background(), otherOrg, req.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨组织 GetRequest err = %v，期望 ErrNotFound", err)
	}
	items, _, err := svc.ListRequests(context.Background(), otherOrg, ListFilter{})
	if err != nil || len(items) != 0 {
		t.Fatalf("跨组织列表 = %d 条 / %v，期望 0", len(items), err)
	}
}

func TestConcurrentApprovalCreatesOneGrant(t *testing.T) {
	now, _ := testClock(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	store := newFakeStore(now)
	svc := newService(store, now)
	req := createTestRequest(t, svc)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	grants := make([]Grant, 2)
	approvers := []string{"user-b", "user-c"}
	for i := range approvers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, grants[i], errs[i] = svc.Approve(context.Background(), testOrg, req.ID, approvers[i], identity.RoleSecurityAdmin, "并发审批", DefaultGrantTTL)
		}(i)
	}
	wg.Wait()
	success, conflict := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			success++
			if grants[i].ID == "" {
				t.Fatalf("第 %d 个审批未返回 grant", i)
			}
		case errors.Is(err, ErrAlreadyDecided):
			conflict++
		default:
			t.Fatalf("approve %d: %v", i, err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("成功 %d / 冲突 %d，期望 1 / 1", success, conflict)
	}
	if got := store.grantCount(testOrg, req.ID); got != 1 {
		t.Fatalf("grant 数量 = %d，期望 1", got)
	}
}

func toolCreateInput() CreateInput {
	return CreateInput{
		Action:     "tool:authorize",
		TargetType: "agent",
		TargetID:   "installation-1",
		ParamsHash: "params-hash-tool",
		Reason:     "工具动作需要审批",
		ExpiresIn:  15 * time.Minute,
		ToolContext: &ToolContext{
			PrincipalType: "agent",
			PrincipalID:   "installation-1",
			Product:       "claude-code",
			Tool:          "mcp:github/create_issue",
			Action:        "execute",
			ParamsHash:    "params-hash-tool",
			Resource:      []byte(`{"paths":["/workspace/"]}`),
		},
	}
}

func TestEnsureToolRequestReusesPendingTuple(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	svc := newService(newFakeStore(func() time.Time { return now }), func() time.Time { return now })

	first, err := svc.EnsureToolRequest(context.Background(), testOrg, testUser, toolCreateInput())
	if err != nil {
		t.Fatalf("EnsureToolRequest: %v", err)
	}
	if first.ToolContext == nil || first.ToolContext.ParamsHash != "params-hash-tool" {
		t.Fatalf("tool_context 未持久化: %#v", first.ToolContext)
	}
	second, err := svc.EnsureToolRequest(context.Background(), testOrg, testUser, toolCreateInput())
	if err != nil {
		t.Fatalf("EnsureToolRequest reuse: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("同一 tuple 应复用 pending 请求: %s vs %s", second.ID, first.ID)
	}

	// 不同 params_hash 必须创建新请求。
	changed := toolCreateInput()
	changed.ParamsHash = "params-hash-other"
	changed.ToolContext.ParamsHash = "params-hash-other"
	third, err := svc.EnsureToolRequest(context.Background(), testOrg, testUser, changed)
	if err != nil {
		t.Fatalf("EnsureToolRequest changed: %v", err)
	}
	if third.ID == first.ID {
		t.Fatal("参数变化不得复用旧审批请求")
	}

	// 非工具请求不接受 tool context 缺失。
	if _, err := svc.EnsureToolRequest(context.Background(), testOrg, testUser, CreateInput{
		Action: "tool:authorize", TargetType: "agent", TargetID: "installation-1",
		ParamsHash: "x", Reason: "r", ExpiresIn: time.Minute,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("缺少 tool_context err = %v，期望 ErrInvalidInput", err)
	}
}

func TestApproveRunsOnApprovedHookAndSurfacesFailure(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	store := newFakeStore(func() time.Time { return now })
	var calls int
	var seenRequestID string
	svc := newService(store, func() time.Time { return now }, WithOnApproved(func(_ context.Context, orgID string, req Request, grant Grant) error {
		calls++
		seenRequestID = req.ID
		if orgID != testOrg || grant.RequestID != req.ID {
			t.Fatalf("hook 参数错误: org=%s req=%s grant=%s", orgID, req.ID, grant.RequestID)
		}
		return nil
	}))

	req, err := svc.EnsureToolRequest(context.Background(), testOrg, testUser, toolCreateInput())
	if err != nil {
		t.Fatalf("EnsureToolRequest: %v", err)
	}
	approved, grant, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "同意", 10*time.Minute)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if approved.Status != StatusApproved || grant.ID == "" {
		t.Fatalf("approved = %#v grant = %#v", approved, grant)
	}
	if calls != 1 || seenRequestID != req.ID {
		t.Fatalf("OnApproved 调用次数 = %d，request=%s", calls, seenRequestID)
	}

	// hook 失败：审批已持久化，但返回 ErrPostApprovalFailed，不能宣称授权生效。
	store2 := newFakeStore(func() time.Time { return now })
	failing := newService(store2, func() time.Time { return now }, WithOnApproved(func(context.Context, string, Request, Grant) error {
		return errors.New("tool grant store unavailable")
	}))
	req2, err := failing.EnsureToolRequest(context.Background(), testOrg, testUser, toolCreateInput())
	if err != nil {
		t.Fatalf("EnsureToolRequest: %v", err)
	}
	if _, _, err := failing.Approve(context.Background(), testOrg, req2.ID, testOther, identity.RoleSecurityAdmin, "同意", 10*time.Minute); !errors.Is(err, ErrPostApprovalFailed) {
		t.Fatalf("hook 失败 err = %v，期望 ErrPostApprovalFailed", err)
	}
}

func TestApproveDoesNotRunHookForNonToolRequest(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	var calls int
	svc := newService(newFakeStore(func() time.Time { return now }), func() time.Time { return now }, WithOnApproved(func(context.Context, string, Request, Grant) error {
		calls++
		return nil
	}))
	req := createTestRequest(t, svc)
	if _, _, err := svc.Approve(context.Background(), testOrg, req.ID, testOther, identity.RoleSecurityAdmin, "同意", 10*time.Minute); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if calls != 0 {
		t.Fatalf("非工具审批不应触发 OnApproved: %d", calls)
	}
}
