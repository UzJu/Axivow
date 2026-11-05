package toolgrant

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// MaxToolPatternLength bounds a stored tool pattern.
	MaxToolPatternLength = 256
	// MaxProductLength bounds the product identifier.
	MaxProductLength = 256
	// MaxPrincipalIDLength bounds a principal identifier.
	MaxPrincipalIDLength = 256
	// MaxScopeEntries bounds entries per resource-scope dimension.
	MaxScopeEntries = 128
	// MaxScopeEntryLength bounds one resource-scope entry.
	MaxScopeEntryLength = 512
	// MaxTTLSeconds bounds constraints.ttl_seconds (30 days).
	MaxTTLSeconds = 30 * 24 * 60 * 60
	// MaxBytesLimit bounds constraints.max_bytes (1 TiB).
	MaxBytesLimit = 1 << 40
)

// builtinSafeReadOnlyTools 是允许在“没有任何 grant”时自动放行的只读工具
// 集合。名称比较不区分大小写；未列入此表的工具一律按高风险处理。该集合
// 是显式白名单，不得通过前缀或产品默认值扩展。
var builtinSafeReadOnlyTools = map[string]bool{
	"read":         true,
	"glob":         true,
	"grep":         true,
	"list":         true,
	"view":         true,
	"ls":           true,
	"notebookread": true,
}

// builtinHighRiskTools 是已知高风险工具集合，仅用于返回更精确的 reason code；
// 未列出且不在安全集合中的工具同样按高风险 require_approval 处理。
var builtinHighRiskTools = map[string]bool{
	"bash":         true,
	"shell":        true,
	"exec":         true,
	"write":        true,
	"edit":         true,
	"multiedit":    true,
	"notebookedit": true,
	"websearch":    true,
	"webfetch":     true,
	"network":      true,
	"curl":         true,
	"wget":         true,
	"computer":     true,
	"task":         true,
}

type service struct {
	store Store
	now   func() time.Time
}

// Option configures the service.
type Option func(*service)

// NewService builds the authorization service. Production uses the system clock.
func NewService(store Store, opts ...Option) Service {
	return newService(store, time.Now, opts...)
}

func newService(store Store, now func() time.Time, opts ...Option) *service {
	if now == nil {
		now = time.Now
	}
	s := &service{store: store, now: now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Authorize evaluates one tool/data action against active grants.
//
// 判定顺序（固定）：
//  1. 匹配 principal + product + tool_pattern 的显式 deny grant -> deny；
//  2. 满足 action 与 resource_scope 的 allow grant -> allow（constraints 要求
//     审批时返回 require_approval）；
//  3. 有匹配 grant 但 action/scope 不匹配 -> deny；
//  4. 匹配 grant 已过期/已撤销 -> deny；
//  5. 没有匹配 grant：内置只读工具 allow 并标注低风险；其余工具
//     require_approval。
func (s *service) Authorize(ctx context.Context, orgID string, principal Principal, req AuthorizeRequest) (Decision, error) {
	orgID = strings.TrimSpace(orgID)
	principal.ID = strings.TrimSpace(principal.ID)
	req.ToolName = strings.TrimSpace(req.ToolName)
	req.Product = strings.TrimSpace(req.Product)
	if orgID == "" || principal.ID == "" || !principal.Type.Valid() {
		return Decision{}, fmt.Errorf("%w: 组织或 principal 缺失", ErrInvalidInput)
	}
	if req.ToolName == "" || len(req.ToolName) > MaxToolPatternLength {
		return Decision{}, fmt.Errorf("%w: tool_name 不能为空且不能超过 %d 字符", ErrInvalidInput, MaxToolPatternLength)
	}
	if !req.Action.Valid() {
		return Decision{}, fmt.Errorf("%w: action 需要为 execute、read、write 或 network", ErrInvalidInput)
	}
	grants, err := s.store.ListToolGrantsForPrincipal(ctx, orgID, principal, req.Product)
	if err != nil {
		return Decision{}, err
	}
	now := s.now()
	var (
		validAllows  []Grant
		validDenies  []Grant
		expired      []Grant
		revoked      []Grant
		actionMisses []Grant
		scopeMisses  []Grant
	)
	for _, grant := range grants {
		if !ToolPatternMatches(grant.ToolPattern, req.ToolName) {
			continue
		}
		if grant.RevokedAt != nil {
			revoked = append(revoked, grant)
			continue
		}
		if grant.ExpiresAt != nil && !grant.ExpiresAt.After(now) {
			expired = append(expired, grant)
			continue
		}
		if grant.Effect == EffectDeny {
			validDenies = append(validDenies, grant)
			continue
		}
		if !containsAction(grant.AllowedActions, req.Action) {
			actionMisses = append(actionMisses, grant)
			continue
		}
		if !ScopeMatches(grant.ResourceScope, req.Resource) {
			scopeMisses = append(scopeMisses, grant)
			continue
		}
		validAllows = append(validAllows, grant)
	}
	if len(validDenies) > 0 {
		chosen := mostSpecific(validDenies)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonExplicitDeny, GrantID: chosen.ID, Constraints: chosen.Constraints}, nil
	}
	if len(validAllows) > 0 {
		chosen := mostSpecific(validAllows)
		if chosen.Constraints.ApprovalRequired {
			return Decision{Effect: DecisionRequireApproval, ReasonCode: ReasonGrantRequiresApproval, GrantID: chosen.ID, Constraints: chosen.Constraints}, nil
		}
		return Decision{Effect: DecisionAllow, ReasonCode: ReasonGrantMatched, GrantID: chosen.ID, Constraints: chosen.Constraints}, nil
	}
	if len(actionMisses) > 0 {
		chosen := mostSpecific(actionMisses)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonActionNotAllowed, GrantID: chosen.ID, Constraints: chosen.Constraints}, nil
	}
	if len(scopeMisses) > 0 {
		chosen := mostSpecific(scopeMisses)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonScopeMismatch, GrantID: chosen.ID, Constraints: chosen.Constraints}, nil
	}
	if len(expired) > 0 {
		chosen := mostSpecific(expired)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonGrantExpired, GrantID: chosen.ID}, nil
	}
	if len(revoked) > 0 {
		chosen := mostSpecific(revoked)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonGrantRevoked, GrantID: chosen.ID}, nil
	}
	// No matching grant at all. Low-risk read-only tools are allowed with an
	// explicit audit marker; every other tool needs approval. This is NOT a
	// blanket deny-by-default policy.
	lower := strings.ToLower(req.ToolName)
	if (req.Action == ActionExecute || req.Action == ActionRead) && builtinSafeReadOnlyTools[lower] {
		return Decision{Effect: DecisionAllow, ReasonCode: ReasonLowRiskReadOnly}, nil
	}
	reason := ReasonUnknownToolNoGrant
	if builtinHighRiskTools[lower] {
		reason = ReasonHighRiskNoGrant
	}
	return Decision{Effect: DecisionRequireApproval, ReasonCode: reason}, nil
}

// Create validates and persists a grant.
func (s *service) Create(ctx context.Context, orgID, createdBy string, in CreateInput) (Grant, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return Grant{}, fmt.Errorf("%w: 组织缺失", ErrInvalidInput)
	}
	now := s.now()
	grant, err := normalizeCreate(in, now)
	if err != nil {
		return Grant{}, err
	}
	grant.OrganizationID = orgID
	grant.CreatedBy = strings.TrimSpace(createdBy)
	grant.CreatedAt = now
	return s.store.CreateToolGrant(ctx, grant)
}

// Get returns one grant scoped to the organization.
func (s *service) Get(ctx context.Context, orgID, grantID string) (Grant, error) {
	if strings.TrimSpace(orgID) == "" || strings.TrimSpace(grantID) == "" {
		return Grant{}, fmt.Errorf("%w: 组织或 grant ID 缺失", ErrInvalidInput)
	}
	return s.store.GetToolGrant(ctx, orgID, strings.TrimSpace(grantID))
}

// List returns grants newest-first with a bounded page size.
func (s *service) List(ctx context.Context, orgID string, filter ListFilter) ([]Grant, string, error) {
	if strings.TrimSpace(orgID) == "" {
		return nil, "", fmt.Errorf("%w: 组织缺失", ErrInvalidInput)
	}
	if filter.PrincipalType != "" && !filter.PrincipalType.Valid() {
		return nil, "", fmt.Errorf("%w: principal_type 无效", ErrInvalidInput)
	}
	if filter.Source != "" && !filter.Source.Valid() {
		return nil, "", fmt.Errorf("%w: source 无效", ErrInvalidInput)
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	return s.store.ListToolGrants(ctx, orgID, filter)
}

// Revoke revokes a grant. Repeated revokes are idempotent.
func (s *service) Revoke(ctx context.Context, orgID, grantID string) (Grant, error) {
	if strings.TrimSpace(orgID) == "" || strings.TrimSpace(grantID) == "" {
		return Grant{}, fmt.Errorf("%w: 组织或 grant ID 缺失", ErrInvalidInput)
	}
	return s.store.RevokeToolGrant(ctx, orgID, strings.TrimSpace(grantID), s.now())
}

func normalizeCreate(in CreateInput, now time.Time) (Grant, error) {
	in.Principal.ID = strings.TrimSpace(in.Principal.ID)
	if !in.Principal.Type.Valid() {
		return Grant{}, fmt.Errorf("%w: principal_type 需要为 agent、user 或 system", ErrInvalidInput)
	}
	if in.Principal.ID == "" || len(in.Principal.ID) > MaxPrincipalIDLength {
		return Grant{}, fmt.Errorf("%w: principal_id 不能为空且不能超过 %d 字符", ErrInvalidInput, MaxPrincipalIDLength)
	}
	product := strings.TrimSpace(in.Product)
	if len(product) > MaxProductLength {
		return Grant{}, fmt.Errorf("%w: product 不能超过 %d 字符", ErrInvalidInput, MaxProductLength)
	}
	pattern := strings.TrimSpace(in.ToolPattern)
	if err := validateToolPattern(pattern); err != nil {
		return Grant{}, err
	}
	effect := in.Effect
	if effect == "" {
		effect = EffectAllow
	}
	if !effect.Valid() {
		return Grant{}, fmt.Errorf("%w: effect 需要为 allow 或 deny", ErrInvalidInput)
	}
	source := in.Source
	if source == "" {
		source = SourcePolicy
	}
	if !source.Valid() {
		return Grant{}, fmt.Errorf("%w: source 需要为 policy、approval 或 builtin_safe", ErrInvalidInput)
	}
	actions, err := normalizeActions(in.AllowedActions)
	if err != nil {
		return Grant{}, err
	}
	if effect == EffectAllow && len(actions) == 0 {
		return Grant{}, fmt.Errorf("%w: allow grant 至少需要一个 allowed_action", ErrInvalidInput)
	}
	scope, err := normalizeScope(in.ResourceScope)
	if err != nil {
		return Grant{}, err
	}
	if in.Constraints.MaxCalls != 0 {
		return Grant{}, fmt.Errorf("%w: max_calls 尚未实现计数，不能写入非零值", ErrInvalidInput)
	}
	if in.Constraints.MaxBytes < 0 || in.Constraints.MaxBytes > MaxBytesLimit {
		return Grant{}, fmt.Errorf("%w: max_bytes 超出范围", ErrInvalidInput)
	}
	if in.Constraints.TTLSeconds < 0 || in.Constraints.TTLSeconds > MaxTTLSeconds {
		return Grant{}, fmt.Errorf("%w: ttl_seconds 超出范围", ErrInvalidInput)
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(now) {
		return Grant{}, fmt.Errorf("%w: expires_at 必须晚于当前时间", ErrInvalidInput)
	}
	return Grant{
		Principal:      in.Principal,
		Product:        product,
		ToolPattern:    pattern,
		AllowedActions: actions,
		Effect:         effect,
		ResourceScope:  scope,
		Constraints:    in.Constraints,
		Source:         source,
		ExpiresAt:      in.ExpiresAt,
	}, nil
}

func validateToolPattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("%w: tool_pattern 不能为空", ErrInvalidInput)
	}
	if len(pattern) > MaxToolPatternLength {
		return fmt.Errorf("%w: tool_pattern 不能超过 %d 字符", ErrInvalidInput, MaxToolPatternLength)
	}
	if strings.Count(pattern, "*") > 1 || (strings.Contains(pattern, "*") && !strings.HasSuffix(pattern, "*")) {
		return fmt.Errorf("%w: tool_pattern 只支持末尾单个 * 通配", ErrInvalidInput)
	}
	return nil
}

func normalizeActions(raw []Action) ([]Action, error) {
	out := make([]Action, 0, len(raw))
	seen := make(map[Action]bool, len(raw))
	for _, action := range raw {
		action = Action(strings.TrimSpace(string(action)))
		if !action.Valid() {
			return nil, fmt.Errorf("%w: allowed_action %q 无效", ErrInvalidInput, action)
		}
		if !seen[action] {
			seen[action] = true
			out = append(out, action)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func normalizeScope(scope ResourceScope) (ResourceScope, error) {
	var err error
	if scope.Paths, err = normalizeEntries("paths", scope.Paths); err != nil {
		return ResourceScope{}, err
	}
	if scope.Hosts, err = normalizeEntries("hosts", scope.Hosts); err != nil {
		return ResourceScope{}, err
	}
	if scope.AssetIDs, err = normalizeEntries("asset_ids", scope.AssetIDs); err != nil {
		return ResourceScope{}, err
	}
	if scope.DataClasses, err = normalizeEntries("data_classes", scope.DataClasses); err != nil {
		return ResourceScope{}, err
	}
	return scope, nil
}

func normalizeEntries(field string, values []string) ([]string, error) {
	if len(values) > MaxScopeEntries {
		return nil, fmt.Errorf("%w: %s 最多 %d 项", ErrInvalidInput, field, MaxScopeEntries)
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > MaxScopeEntryLength {
			return nil, fmt.Errorf("%w: %s 条目不能超过 %d 字符", ErrInvalidInput, field, MaxScopeEntryLength)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}

// ToolPatternMatches reports whether tool matches a stored pattern. Only an
// exact name or a single trailing '*' prefix glob is supported.
func ToolPatternMatches(pattern, tool string) bool {
	if pattern == tool {
		return true
	}
	if strings.HasSuffix(pattern, "*") && strings.Count(pattern, "*") == 1 {
		return strings.HasPrefix(tool, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// ScopeMatches reports whether the request resource satisfies every non-empty
// dimension of the grant scope. A missing request dimension against a narrowed
// grant dimension is a mismatch (fail-closed).
func ScopeMatches(scope ResourceScope, resource Resource) bool {
	if len(scope.Paths) > 0 && !matchPathAny(scope.Paths, resource.Paths) {
		return false
	}
	if len(scope.Hosts) > 0 && !matchFoldAny(scope.Hosts, resource.Hosts) {
		return false
	}
	if len(scope.AssetIDs) > 0 && !matchExactAny(scope.AssetIDs, resource.AssetIDs) {
		return false
	}
	if len(scope.DataClasses) > 0 && !matchFoldAny(scope.DataClasses, resource.DataClasses) {
		return false
	}
	return true
}

func matchPathAny(scope, requested []string) bool {
	for _, req := range requested {
		for _, allowed := range scope {
			if req == allowed {
				return true
			}
			if strings.HasSuffix(allowed, "/") && strings.HasPrefix(req, allowed) {
				return true
			}
		}
	}
	return false
}

func matchFoldAny(scope, requested []string) bool {
	for _, req := range requested {
		for _, allowed := range scope {
			if strings.EqualFold(req, allowed) {
				return true
			}
		}
	}
	return false
}

func matchExactAny(scope, requested []string) bool {
	for _, req := range requested {
		for _, allowed := range scope {
			if req == allowed {
				return true
			}
		}
	}
	return false
}

func containsAction(actions []Action, target Action) bool {
	for _, action := range actions {
		if action == target {
			return true
		}
	}
	return false
}

// mostSpecific returns the grant with the most specific tool pattern and, on a
// tie, the strictest constraints. The ID tie-break keeps the choice stable.
func mostSpecific(grants []Grant) Grant {
	best := grants[0]
	for _, grant := range grants[1:] {
		if moreSpecific(grant, best) {
			best = grant
		}
	}
	return best
}

func moreSpecific(a, b Grant) bool {
	sa, sb := patternSpecificity(a.ToolPattern), patternSpecificity(b.ToolPattern)
	if sa != sb {
		return sa > sb
	}
	if a.Constraints.ApprovalRequired != b.Constraints.ApprovalRequired {
		return a.Constraints.ApprovalRequired
	}
	if cmp := stricterLimit(a.Constraints.MaxBytes, b.Constraints.MaxBytes); cmp != 0 {
		return cmp < 0
	}
	if cmp := stricterLimit(int64(a.Constraints.TTLSeconds), int64(b.Constraints.TTLSeconds)); cmp != 0 {
		return cmp < 0
	}
	return a.ID < b.ID
}

// stricterLimit orders limits where 0 means unlimited: a finite limit is
// stricter than unlimited, and a smaller finite limit is stricter.
func stricterLimit(a, b int64) int {
	switch {
	case a == b:
		return 0
	case a == 0:
		return 1
	case b == 0:
		return -1
	case a < b:
		return -1
	default:
		return 1
	}
}

func patternSpecificity(pattern string) int {
	if strings.HasSuffix(pattern, "*") {
		return 500 + len(strings.TrimSuffix(pattern, "*"))
	}
	return 1000 + len(pattern)
}
