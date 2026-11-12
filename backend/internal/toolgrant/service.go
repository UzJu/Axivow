package toolgrant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// MaxApprovalGrantTTL 是审批产生的 ToolGrant 的最长有效期。审批 grant
	// 本身已是 15 分钟短时能力，ToolGrant 不得延长它。
	MaxApprovalGrantTTL = 15 * time.Minute
	// MaxParamsHashLength bounds a stored params_hash.
	MaxParamsHashLength = 128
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

// builtinSafeReadOnlyMCPTools 是 MCP 工具 basename 的内置只读白名单。MCP
// 工具先规范化成 mcp:<server>/<tool>，再取 <tool> 的小写形式比较。该集合是
// 显式白名单：未列出的 MCP 工具（写、执行、外发、未知语义）一律按高风险
// require_approval 处理，不能按 server 或前缀推断。
var builtinSafeReadOnlyMCPTools = map[string]bool{
	"read":         true,
	"read_file":    true,
	"readfile":     true,
	"read_text":    true,
	"get":          true,
	"get_file":     true,
	"getfile":      true,
	"list":         true,
	"list_files":   true,
	"listfiles":    true,
	"ls":           true,
	"glob":         true,
	"grep":         true,
	"search":       true,
	"search_code":  true,
	"search_files": true,
	"find":         true,
	"view":         true,
	"query":        true,
	"lookup":       true,
	"describe":     true,
	"stat":         true,
}

// knownDataClasses 是 grant resource_scope.data_classes 接受的标签集合。
// 未知标签在创建时拒绝，避免写入无法解释的分类；请求侧的 data_classes 只
// 作为标签参与匹配，不做枚举校验。
var knownDataClasses = map[string]bool{
	"credential":   true,
	"secret":       true,
	"personal":     true,
	"source_code":  true,
	"financial":    true,
	"health":       true,
	"pii":          true,
	"confidential": true,
	"internal":     true,
	"public":       true,
}

// sensitiveDataClasses 是读取时没有 grant 也必须审批的数据分类。
var sensitiveDataClasses = map[string]bool{
	"credential": true,
	"secret":     true,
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
//  5. 没有匹配 grant：data:egress/network 一律 require_approval；读取
//     credential/secret 数据 require_approval；内置只读工具和只读 MCP 工具
//     allow 并标注低风险；其余（写/执行/未知工具）require_approval。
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
		return Decision{}, fmt.Errorf("%w: action 需要为 execute、read、write、network、data:read 或 data:egress", ErrInvalidInput)
	}
	if err := validateRequestResource(req.Resource); err != nil {
		return Decision{}, err
	}
	normalizedTool := NormalizeToolName(req.ToolName)
	effectiveParamsHash := EffectiveParamsHash(req.Product, req.ToolName, req.Action, req.ParamsHash)
	grants, err := s.store.ListToolGrantsForPrincipal(ctx, orgID, principal, req.Product)
	if err != nil {
		return Decision{}, err
	}
	now := s.now()
	requestPaths := parseRequestPaths(req.Resource)
	var (
		validAllows  []Grant
		validDenies  []Grant
		expired      []Grant
		revoked      []Grant
		actionMisses []Grant
		scopeMisses  []Grant
		pathMisses   []Grant
		invalidTTL   []Grant
		paramsMisses []Grant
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
		// 非法旧 ttl_seconds（负数或超上限）不得被当作“无 TTL 限制”使用：
		// 拒绝该 grant 并提示复核，不静默变成永久授权。
		if grant.Constraints.TTLSeconds < 0 || grant.Constraints.TTLSeconds > MaxTTLSeconds {
			invalidTTL = append(invalidTTL, grant)
			continue
		}
		if !containsAction(grant.AllowedActions, req.Action) {
			actionMisses = append(actionMisses, grant)
			continue
		}
		// 审批 grant 绑定参数摘要：参数变化后旧 grant 不能放行，必须重新
		// 申请审批。空摘要的 policy grant 不受此限制。
		if grant.ParamsHash != "" && grant.ParamsHash != effectiveParamsHash {
			paramsMisses = append(paramsMisses, grant)
			continue
		}
		if len(grant.ResourceScope.Paths) > 0 && !pathsCovered(grant.ResourceScope, requestPaths) {
			// 带路径范围的 grant 需要已解析的路径证据。缺少证据、路径形式非法
			// 或与授权范围风格冲突时给出明确原因，不回退原始前缀比较；只有
			// 证据完整但不在范围内时才是普通范围不匹配。
			if pathIdentityRejected(grant.ResourceScope, requestPaths) {
				pathMisses = append(pathMisses, grant)
			} else {
				scopeMisses = append(scopeMisses, grant)
			}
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
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonExplicitDeny, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(validAllows) > 0 {
		chosen := mostSpecific(validAllows)
		if chosen.Constraints.ApprovalRequired {
			return Decision{Effect: DecisionRequireApproval, ReasonCode: ReasonGrantRequiresApproval, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
		}
		return Decision{Effect: DecisionAllow, ReasonCode: ReasonGrantMatched, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(actionMisses) > 0 {
		chosen := mostSpecific(actionMisses)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonActionNotAllowed, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(invalidTTL) > 0 {
		chosen := mostSpecific(invalidTTL)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonGrantTTLInvalid, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(pathMisses) > 0 {
		chosen := mostSpecific(pathMisses)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonPathIdentityUnverified, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(scopeMisses) > 0 {
		chosen := mostSpecific(scopeMisses)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonScopeMismatch, GrantID: chosen.ID, Constraints: chosen.Constraints, NormalizedTool: normalizedTool}, nil
	}
	if len(expired) > 0 {
		chosen := mostSpecific(expired)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonGrantExpired, GrantID: chosen.ID, NormalizedTool: normalizedTool}, nil
	}
	if len(revoked) > 0 {
		chosen := mostSpecific(revoked)
		return Decision{Effect: DecisionDeny, ReasonCode: ReasonGrantRevoked, GrantID: chosen.ID, NormalizedTool: normalizedTool}, nil
	}
	if len(paramsMisses) > 0 {
		// 已有审批 grant 但参数摘要不同：改参数必须重新申请审批，不能沿用
		// 旧 grant，也不能落回默认低风险放行。
		chosen := mostSpecific(paramsMisses)
		return Decision{Effect: DecisionRequireApproval, ReasonCode: ReasonGrantRequiresApproval, GrantID: chosen.ID, NormalizedTool: normalizedTool}, nil
	}
	// No matching grant at all. Risk policy:
	//   - data:egress / network always needs approval;
	//   - reading credential or secret data needs approval;
	//   - plain read/data:read of non-sensitive data is allowed with an audit
	//     marker, as are built-in read-only tools and read-only MCP tools;
	//   - every other (write/execute/unknown) MCP or product tool needs approval.
	// This is NOT a blanket deny-by-default policy.
	if req.Action == ActionDataEgress || req.Action == ActionNetwork {
		reason := ReasonHighRiskNoGrant
		if req.Action == ActionDataEgress {
			reason = ReasonDataEgressNoGrant
		}
		return Decision{Effect: DecisionRequireApproval, ReasonCode: reason, NormalizedTool: normalizedTool}, nil
	}
	if req.Action == ActionRead || req.Action == ActionDataRead {
		if containsSensitiveDataClass(req.Resource.DataClasses) {
			return Decision{Effect: DecisionRequireApproval, ReasonCode: ReasonSensitiveDataNoGrant, NormalizedTool: normalizedTool}, nil
		}
		if _, tool, ok := splitMCPToolName(normalizedTool); ok && builtinSafeReadOnlyMCPTools[strings.ToLower(tool)] {
			return Decision{Effect: DecisionAllow, ReasonCode: ReasonLowRiskReadOnly, NormalizedTool: normalizedTool}, nil
		}
	}
	lower := strings.ToLower(req.ToolName)
	if (req.Action == ActionExecute || req.Action == ActionRead || req.Action == ActionDataRead) && builtinSafeReadOnlyTools[lower] {
		return Decision{Effect: DecisionAllow, ReasonCode: ReasonLowRiskReadOnly, NormalizedTool: normalizedTool}, nil
	}
	reason := ReasonUnknownToolNoGrant
	if builtinHighRiskTools[lower] {
		reason = ReasonHighRiskNoGrant
	}
	return Decision{Effect: DecisionRequireApproval, ReasonCode: reason, NormalizedTool: normalizedTool}, nil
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
	grant.CreatedAt = now.UTC()
	return s.store.CreateToolGrant(ctx, grant)
}

// CreateFromApproval materializes a short-lived allow grant from an approved
// approval request. The grant binds the exact tool, action, resource scope and
// params hash of the approved request; it is never wider than that tuple and
// expires at most 15 minutes after creation.
func (s *service) CreateFromApproval(ctx context.Context, orgID string, in ApprovalGrantInput) (Grant, error) {
	orgID = strings.TrimSpace(orgID)
	in.Principal.ID = strings.TrimSpace(in.Principal.ID)
	in.Product = strings.TrimSpace(in.Product)
	in.Tool = strings.TrimSpace(in.Tool)
	in.ParamsHash = strings.TrimSpace(in.ParamsHash)
	in.ApprovalRequestID = strings.TrimSpace(in.ApprovalRequestID)
	if orgID == "" || in.Principal.ID == "" || !in.Principal.Type.Valid() {
		return Grant{}, fmt.Errorf("%w: 组织或 principal 缺失", ErrInvalidInput)
	}
	if in.Tool == "" || len(in.Tool) > MaxToolPatternLength {
		return Grant{}, fmt.Errorf("%w: tool 不能为空且不能超过 %d 字符", ErrInvalidInput, MaxToolPatternLength)
	}
	// 审批只覆盖一个具体工具；不允许把通配 pattern 写进审批 grant。
	if strings.Contains(in.Tool, "*") {
		return Grant{}, fmt.Errorf("%w: 审批 grant 的 tool 不能包含通配符", ErrInvalidInput)
	}
	if len(in.Product) > MaxProductLength {
		return Grant{}, fmt.Errorf("%w: product 不能超过 %d 字符", ErrInvalidInput, MaxProductLength)
	}
	if !in.Action.Valid() {
		return Grant{}, fmt.Errorf("%w: action 无效", ErrInvalidInput)
	}
	if in.ParamsHash == "" || len(in.ParamsHash) > MaxParamsHashLength {
		return Grant{}, fmt.Errorf("%w: params_hash 不能为空且不能超过 %d 字符", ErrInvalidInput, MaxParamsHashLength)
	}
	if in.ApprovalRequestID == "" || len(in.ApprovalRequestID) > MaxParamsHashLength {
		return Grant{}, fmt.Errorf("%w: approval_request_id 不能为空且不能超过 %d 字符", ErrInvalidInput, MaxParamsHashLength)
	}
	now := s.now()
	// 审批 grant 同时受 TTL 规则与 15 分钟上限约束：先按 ttl_seconds 与
	// 显式到期算出到期时刻（取较早者），再截断到 MaxApprovalGrantTTL。
	expires, err := effectiveExpiry(in.ExpiresAt, in.TTLSeconds, now)
	if err != nil {
		return Grant{}, err
	}
	maxExpiry := now.UTC().Add(MaxApprovalGrantTTL)
	if expires == nil || expires.After(maxExpiry) {
		expires = &maxExpiry
	}
	if !expires.After(now) {
		return Grant{}, ErrGrantExpired
	}
	scope, err := normalizeScope(in.ResourceScope)
	if err != nil {
		return Grant{}, err
	}
	grant := Grant{
		OrganizationID:    orgID,
		Principal:         in.Principal,
		Product:           in.Product,
		ToolPattern:       NormalizeToolName(in.Tool),
		AllowedActions:    []Action{in.Action},
		Effect:            EffectAllow,
		ResourceScope:     scope,
		Source:            SourceApproval,
		ParamsHash:        in.ParamsHash,
		ApprovalRequestID: in.ApprovalRequestID,
		ExpiresAt:         expires,
		CreatedBy:         strings.TrimSpace(in.CreatedBy),
		CreatedAt:         now.UTC(),
	}
	return s.store.CreateToolGrant(ctx, grant)
}

// EffectiveParamsHash returns the binding hash used for one authorization
// request. Agent adapters normally send a SHA-256 of canonical parameters; if
// the hash is absent the tool tuple itself becomes the binding, so an approval
// grant is still scoped to the same tool/action instead of matching everything.
func EffectiveParamsHash(product, toolName string, action Action, paramsHash string) string {
	if hash := strings.TrimSpace(paramsHash); hash != "" {
		return hash
	}
	sum := sha256.Sum256([]byte("toolgrant-v1|" + strings.TrimSpace(product) + "|" +
		NormalizeToolName(toolName) + "|" + string(action)))
	return hex.EncodeToString(sum[:])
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
	expires, err := effectiveExpiry(in.ExpiresAt, in.Constraints.TTLSeconds, now)
	if err != nil {
		return Grant{}, err
	}
	paramsHash := strings.TrimSpace(in.ParamsHash)
	if len(paramsHash) > MaxParamsHashLength {
		return Grant{}, fmt.Errorf("%w: params_hash 不能超过 %d 字符", ErrInvalidInput, MaxParamsHashLength)
	}
	approvalRequestID := strings.TrimSpace(in.ApprovalRequestID)
	if len(approvalRequestID) > MaxParamsHashLength {
		return Grant{}, fmt.Errorf("%w: approval_request_id 不能超过 %d 字符", ErrInvalidInput, MaxParamsHashLength)
	}
	return Grant{
		Principal:         in.Principal,
		Product:           product,
		ToolPattern:       pattern,
		AllowedActions:    actions,
		Effect:            effect,
		ResourceScope:     scope,
		Constraints:       in.Constraints,
		Source:            source,
		ParamsHash:        paramsHash,
		ApprovalRequestID: approvalRequestID,
		ExpiresAt:         expires,
	}, nil
}

// effectiveExpiry 把 constraints.ttl_seconds 落成绝对到期时刻。
//
//	ttl=0 且无显式到期     -> 无 TTL 限制（nil）
//	ttl=0 且有显式到期     -> 显式时间
//	ttl>0 且无显式到期     -> created_at + TTL
//	ttl>0 且有显式到期     -> 两者中较早者
//
// TTL 是 grant 的有效期，不是单次工具执行超时；创建时刻只取一次，CreatedAt
// 与到期计算共用同一个 now（UTC）。
func effectiveExpiry(explicit *time.Time, ttlSeconds int, now time.Time) (*time.Time, error) {
	now = now.UTC()
	var byTTL *time.Time
	if ttlSeconds < 0 || ttlSeconds > MaxTTLSeconds {
		return nil, fmt.Errorf("%w: ttl_seconds 超出范围", ErrInvalidInput)
	}
	if ttlSeconds > 0 {
		at := now.Add(time.Duration(ttlSeconds) * time.Second)
		byTTL = &at
	}
	switch {
	case explicit == nil:
		return byTTL, nil
	case byTTL == nil:
		at := explicit.UTC()
		return &at, nil
	case byTTL.Before(*explicit):
		return byTTL, nil
	default:
		at := explicit.UTC()
		return &at, nil
	}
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
		// "egress" 是 data:egress 的便捷别名；network 保留为数据外发/网络
		// 动作，二者在匹配时互通。
		if action == "egress" {
			action = ActionDataEgress
		}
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
	if scope.PathStyle, err = normalizeScopePathStyle(scope); err != nil {
		return ResourceScope{}, err
	}
	if scope.Hosts, err = normalizeEntries("hosts", scope.Hosts); err != nil {
		return ResourceScope{}, err
	}
	if scope.AssetIDs, err = normalizeEntries("asset_ids", scope.AssetIDs); err != nil {
		return ResourceScope{}, err
	}
	if scope.DataClasses, err = normalizeDataClasses(scope.DataClasses); err != nil {
		return ResourceScope{}, err
	}
	return scope, nil
}

// normalizeScopePathStyle validates that every authorized path is an explicit
// absolute path in one style. Relative, ambiguous, glob and device-namespace
// paths are rejected at creation instead of being normalized later.
func normalizeScopePathStyle(scope ResourceScope) (string, error) {
	declared := strings.ToLower(strings.TrimSpace(scope.PathStyle))
	if declared != "" && declared != PathStylePosix && declared != PathStyleWindows {
		return "", fmt.Errorf("%w: path_style 需要为 posix 或 windows", ErrInvalidInput)
	}
	if len(scope.Paths) == 0 {
		return declared, nil
	}
	style := declared
	for _, path := range scope.Paths {
		inferred, ok := inferPathStyle(path)
		if !ok {
			return "", fmt.Errorf("%w: 授权路径 %q 必须是明确的绝对路径", ErrInvalidInput, path)
		}
		if style == "" {
			style = inferred
		} else if style != inferred {
			return "", fmt.Errorf("%w: 授权路径混用 posix 与 windows 形式", ErrInvalidInput)
		}
		if _, ok := parseAbsolutePath(style, path); !ok {
			return "", fmt.Errorf("%w: 授权路径 %q 含歧义段、通配或设备命名空间", ErrInvalidInput, path)
		}
	}
	return style, nil
}

// normalizeDataClasses lowercases the labels, rejects unknown classes, and
// de-duplicates them. Request-side labels are not validated; only stored grant
// scopes are, so an adapter cannot widen a grant with an arbitrary class.
func normalizeDataClasses(values []string) ([]string, error) {
	normalized, err := normalizeEntries("data_classes", values)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(normalized))
	seen := make(map[string]bool, len(normalized))
	for _, value := range normalized {
		class := strings.ToLower(value)
		if !knownDataClasses[class] {
			return nil, fmt.Errorf("%w: data_class %q 未知，支持 credential、secret、personal、source_code 等标签", ErrInvalidInput, value)
		}
		if !seen[class] {
			seen[class] = true
			out = append(out, class)
		}
	}
	return out, nil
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
// exact name or a single trailing '*' prefix glob is supported. MCP tools are
// matched in both their raw and canonical forms, so all of these authorize the
// same action:
//
//	mcp__github__create_issue  (raw product identifier)
//	mcp:github/create_issue    (canonical identifier)
//	mcp__github__*             (raw prefix glob)
//	mcp:github/*               (canonical prefix glob)
func ToolPatternMatches(pattern, tool string) bool {
	pattern = strings.TrimSpace(pattern)
	tool = strings.TrimSpace(tool)
	if matchToolPattern(pattern, tool) {
		return true
	}
	normalizedTool := NormalizeToolName(tool)
	if normalizedTool != tool && matchToolPattern(pattern, normalizedTool) {
		return true
	}
	normalizedPattern := NormalizeToolName(pattern)
	if normalizedPattern != pattern {
		if matchToolPattern(normalizedPattern, tool) || matchToolPattern(normalizedPattern, normalizedTool) {
			return true
		}
	}
	return false
}

func matchToolPattern(pattern, tool string) bool {
	if pattern == tool {
		return true
	}
	if strings.HasSuffix(pattern, "*") && strings.Count(pattern, "*") == 1 {
		return strings.HasPrefix(tool, strings.TrimSuffix(pattern, "*"))
	}
	return false
}

// NormalizeToolName returns the canonical tool identifier used for grant
// matching. MCP identifiers in either product form are converted to
// "mcp:<server>/<tool>"; every other name is returned trimmed but otherwise
// unchanged (tool names stay case-sensitive).
func NormalizeToolName(name string) string {
	name = strings.TrimSpace(name)
	if server, tool, ok := splitMCPToolName(name); ok {
		return "mcp:" + server + "/" + tool
	}
	return name
}

// splitMCPToolName splits "mcp__<server>__<tool>" or "mcp:<server>/<tool>".
// The first separator wins so tool names may contain further "__" or "/".
func splitMCPToolName(name string) (server, tool string, ok bool) {
	name = strings.TrimSpace(name)
	switch {
	case strings.HasPrefix(name, "mcp__"):
		server, tool, found := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
		if found && server != "" && tool != "" {
			return server, tool, true
		}
	case strings.HasPrefix(name, "mcp:"):
		server, tool, found := strings.Cut(strings.TrimPrefix(name, "mcp:"), "/")
		if found && server != "" && tool != "" {
			return server, tool, true
		}
	}
	return "", "", false
}

// containsSensitiveDataClass reports whether any request data class requires
// approval when no grant matches. Only credential/secret are sensitive; other
// labels may still widen a grant scope but do not by themselves deny.
func containsSensitiveDataClass(classes []string) bool {
	for _, class := range classes {
		if sensitiveDataClasses[strings.ToLower(strings.TrimSpace(class))] {
			return true
		}
	}
	return false
}

// ScopeMatches reports whether one allow grant covers the whole request.
//
// 集合语义（不是“任意命中”）：
//   - grant 某维度为空：该维度不限制；
//   - grant 某维度非空而请求该维度为空：不匹配；
//   - grant 某维度非空：请求中每一项都必须被该 grant 的允许集合覆盖；
//   - 所有维度同时成立才算匹配。
//
// 因此“批准 /work/project/a + 越界 /private/b”不会因为其中一项命中而放行，
// 也不会把两条各覆盖一部分的 grant 拼成一条。显式 deny 的匹配语义不在这里，
// Authorize 对 deny grant 不做资源范围收窄。
func ScopeMatches(scope ResourceScope, resource Resource) bool {
	if len(scope.Paths) > 0 && !pathsCovered(scope, parseRequestPaths(resource)) {
		return false
	}
	if len(scope.Hosts) > 0 && !allRequestValuesCovered(resource.Hosts, func(value string) bool {
		return matchFoldValue(scope.Hosts, value)
	}) {
		return false
	}
	if len(scope.AssetIDs) > 0 && !allRequestValuesCovered(resource.AssetIDs, func(value string) bool {
		return matchExactValue(scope.AssetIDs, value)
	}) {
		return false
	}
	if len(scope.DataClasses) > 0 && !allRequestValuesCovered(resource.DataClasses, func(value string) bool {
		return matchFoldValue(scope.DataClasses, value)
	}) {
		return false
	}
	return true
}

// allRequestValuesCovered reports whether the request dimension is present and
// every value is covered by the grant. Blank values never count as provided:
// they neither satisfy a narrowed dimension nor match an allowed entry.
func allRequestValuesCovered(requested []string, covered func(string) bool) bool {
	provided := false
	for _, value := range requested {
		if strings.TrimSpace(value) == "" {
			return false
		}
		provided = true
		if !covered(value) {
			return false
		}
	}
	return provided
}

func matchFoldValue(scope []string, req string) bool {
	for _, allowed := range scope {
		if strings.EqualFold(req, allowed) {
			return true
		}
	}
	return false
}

func matchExactValue(scope []string, req string) bool {
	for _, allowed := range scope {
		if req == allowed {
			return true
		}
	}
	return false
}

// validateRequestResource rejects request-side resource values that a grant
// could not legitimately cover. Blank values are not an error here: they are
// handled as “not provided” by ScopeMatches.
func validateRequestResource(resource Resource) error {
	for field, values := range map[string][]string{
		"paths":        resource.Paths,
		"hosts":        resource.Hosts,
		"asset_ids":    resource.AssetIDs,
		"data_classes": resource.DataClasses,
	} {
		if len(values) > MaxScopeEntries {
			return fmt.Errorf("%w: 请求 %s 最多 %d 项", ErrInvalidInput, field, MaxScopeEntries)
		}
		for _, value := range values {
			if len(value) > MaxScopeEntryLength {
				return fmt.Errorf("%w: 请求 %s 条目不能超过 %d 字符", ErrInvalidInput, field, MaxScopeEntryLength)
			}
		}
	}
	return nil
}

func containsAction(actions []Action, target Action) bool {
	for _, action := range actions {
		if action == target {
			return true
		}
		// network 与 data:egress、read 与 data:read 视为同一能力，避免
		// 已存在的 network/read grant 因 adapter 分类差异失效。
		switch {
		case action == ActionNetwork && target == ActionDataEgress,
			action == ActionDataEgress && target == ActionNetwork,
			action == ActionRead && target == ActionDataRead,
			action == ActionDataRead && target == ActionRead:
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
	// 绑定参数摘要的 grant（审批产生）比未绑定的通用 grant 更窄，必须优先，
	// 否则 constraints.approval_required 的旧 grant 会覆盖已完成的审批。
	aBound, bBound := a.ParamsHash != "", b.ParamsHash != ""
	if aBound != bBound {
		return aBound
	}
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
