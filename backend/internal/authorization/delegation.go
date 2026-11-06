package authorization

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// 委派链授权（多 Agent 委派）。父 Agent 实例把自己的权限子集授予子 Agent
// 实例；任何一层委派都不能扩大上一层的动作、资源范围或剩余有效期。
//
// 本文件只回答“委派是否覆盖这次动作/资源”，不读取检测结论或风险分数，也
// 不替代目标归属、端点能力门禁和审批义务。子 principal 仍必须通过组织边界
// 与自身 token scope/RBAC，委派是在此之上追加的收窄检查。

const (
	// MaxDelegationTTL 是单条委派允许的最长有效期（30 天）。
	MaxDelegationTTL = 30 * 24 * time.Hour
	// MaxDelegationActions 限制一条委派的动作数量。
	MaxDelegationActions = 32
	// MaxDelegationScopeEntries 限制 resource_scope 每个维度的条目数。
	MaxDelegationScopeEntries = 128
	// MaxDelegationScopeEntryLength 限制 resource_scope 单条长度。
	MaxDelegationScopeEntryLength = 512
	// MaxDelegationAgentIDLength 限制父/子 Agent 实例标识长度。
	MaxDelegationAgentIDLength = 256
	// MaxDelegationProductLength 限制 product 标识长度。
	MaxDelegationProductLength = 256
)

// DelegatedAction 是委派允许的动作。取值与 ToolGrant 动作保持一致，同时
// 接受已注册的通用授权动作（如 runtime:kill_session、tool:execute），这样
// 一条委派既能约束工具/数据动作，也能约束运行时控制动作。
type DelegatedAction string

const (
	DelegatedActionExecute    DelegatedAction = "execute"
	DelegatedActionRead       DelegatedAction = "read"
	DelegatedActionWrite      DelegatedAction = "write"
	DelegatedActionNetwork    DelegatedAction = "network"
	DelegatedActionDataRead   DelegatedAction = "data:read"
	DelegatedActionDataEgress DelegatedAction = "data:egress"
)

// Valid 报告动作是否是可写入委派的动作。
func (a DelegatedAction) Valid() bool {
	switch a {
	case DelegatedActionExecute, DelegatedActionRead, DelegatedActionWrite,
		DelegatedActionNetwork, DelegatedActionDataRead, DelegatedActionDataEgress:
		return true
	}
	return KnownAction(Action(a))
}

// knownDelegationDataClasses 与 ToolGrant 的数据分类标签保持一致；未知标签在
// 创建时拒绝，避免写入无法解释的分类。请求侧的 data_classes 只作为标签参与
// 匹配，不做枚举校验。
var knownDelegationDataClasses = map[string]bool{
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

// DelegationScope 是委派允许访问的资源集合。每个非空维度都收窄权限；空
// 维度表示该维度不限制。路径支持精确匹配或以 "/" 结尾的目录前缀匹配，
// host 与 data_class 匹配不区分大小写。
type DelegationScope struct {
	Paths       []string `json:"paths,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	DataClasses []string `json:"data_classes,omitempty"`
}

// Empty 报告 scope 是否不限制任何维度。
func (s DelegationScope) Empty() bool {
	return len(s.Paths) == 0 && len(s.Hosts) == 0 && len(s.DataClasses) == 0
}

// Delegation 是一条父 -> 子 Agent 委派记录。ParentAgentID/ChildAgentID 使用
// Agent 实例标识（installation/agent instance），不绑定具体产品会话。
type Delegation struct {
	ID                 string
	OrganizationID     string
	ParentAgentID      string
	ChildAgentID       string
	Product            string
	AllowedActions     []DelegatedAction
	ResourceScope      DelegationScope
	MaxTTL             time.Duration
	ParentDelegationID string
	CreatedBy          string
	CreatedAt          time.Time
	ExpiresAt          time.Time
	RevokedAt          *time.Time
}

// Active 报告委派在 now 时点是否未撤销且未过期。
func (d Delegation) Active(now time.Time) bool {
	if d.RevokedAt != nil {
		return false
	}
	return d.ExpiresAt.After(now)
}

// DelegationListFilter 是委派列表过滤条件。ActiveOnly 只返回未过期且未撤销
// 的记录。
type DelegationListFilter struct {
	ParentAgentID string
	ChildAgentID  string
	Product       string
	ActiveOnly    bool
	Cursor        string
	Limit         int
}

// CreateDelegationInput 是创建委派的领域输入。TTL 与 ExpiresAt 至少提供一个；
// 同时提供时取二者中更早的过期时间。
type CreateDelegationInput struct {
	ParentAgentID      string
	ChildAgentID       string
	Product            string
	AllowedActions     []DelegatedAction
	ResourceScope      DelegationScope
	TTL                time.Duration
	ExpiresAt          *time.Time
	ParentDelegationID string
}

// 委派领域错误。传输层按 sentinel 映射状态码，不得解析错误文本。
var (
	// ErrDelegationNotFound 表示委派不存在或不属于调用方组织。
	ErrDelegationNotFound = errors.New("authorization: delegation not found")
	// ErrDelegationInvalid 表示委派字段非法、子/父 Agent 不匹配或组织不符。
	ErrDelegationInvalid = errors.New("authorization: delegation invalid")
	// ErrDelegationExpired 表示委派已过期。
	ErrDelegationExpired = errors.New("authorization: delegation expired")
	// ErrDelegationRevoked 表示委派已撤销。
	ErrDelegationRevoked = errors.New("authorization: delegation revoked")
	// ErrDelegationScopeExceeded 表示子委派的动作、资源范围或 TTL 超过父级。
	ErrDelegationScopeExceeded = errors.New("authorization: delegation scope exceeded")
	// ErrDelegationPermissionDenied 表示创建根委派的调用方缺少 agents:delegate。
	ErrDelegationPermissionDenied = errors.New("authorization: delegation permission denied")
	// ErrDelegationInvalidCursor 表示分页游标无效。
	ErrDelegationInvalidCursor = errors.New("authorization: delegation invalid cursor")
)

// DelegationStore 是委派持久化端口。所有方法必须以 organization_id 过滤；
// 跨组织访问一律返回 ErrDelegationNotFound。
type DelegationStore interface {
	// CreateDelegation 插入委派。相同组织、父子 Agent、动作、范围与有效期的
	// 有效委派已存在时返回现有记录，保证重复创建幂等。
	CreateDelegation(ctx context.Context, delegation Delegation) (Delegation, error)
	// GetDelegation 返回单条委派；不存在或跨组织返回 ErrDelegationNotFound。
	GetDelegation(ctx context.Context, orgID, delegationID string) (Delegation, error)
	// ListDelegations 按 created_at DESC 返回分页委派。
	ListDelegations(ctx context.Context, orgID string, filter DelegationListFilter) ([]Delegation, string, error)
	// RevokeDelegation 撤销委派。重复撤销幂等；撤销已过期（未撤销）的委派
	// 返回 ErrDelegationExpired。
	RevokeDelegation(ctx context.Context, orgID, delegationID string, now time.Time) (Delegation, error)
}

// DelegationService 是委派用例接口。
type DelegationService interface {
	// Create 创建委派。根委派要求 actorRole 具备 agents:delegate；链式委派
	// （ParentDelegationID 非空）要求父委派有效且完整覆盖新委派。
	Create(ctx context.Context, orgID, createdBy, actorRole string, in CreateDelegationInput) (Delegation, error)
	Get(ctx context.Context, orgID, delegationID string) (Delegation, error)
	List(ctx context.Context, orgID string, filter DelegationListFilter) ([]Delegation, string, error)
	Revoke(ctx context.Context, orgID, delegationID string) (Delegation, error)
	// Validate 校验 principal 声明的委派是否覆盖 action/resource。未声明
	// DelegationID 时直接返回 nil（无委派路径不改变既有判定）。
	Validate(ctx context.Context, principal Principal, action Action, resource Resource) error
	// LookupDelegation 实现 Evaluator 的 DelegationLookup。
	LookupDelegation(ctx context.Context, orgID, delegationID string) (Delegation, error)
}

type delegationService struct {
	store DelegationStore
	now   func() time.Time
}

// DelegationOption 配置委派服务。
type DelegationOption func(*delegationService)

// NewDelegationService 构造委派服务。生产使用系统时钟。
func NewDelegationService(store DelegationStore, opts ...DelegationOption) DelegationService {
	return newDelegationService(store, time.Now, opts...)
}

func newDelegationService(store DelegationStore, now func() time.Time, opts ...DelegationOption) *delegationService {
	if now == nil {
		now = time.Now
	}
	s := &delegationService{store: store, now: now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Create 校验并持久化一条委派。
//
// 子集规则（任一不满足都拒绝，不能通过委派扩大权限）：
//   - allowed_actions 必须是父委派动作集合的子集；
//   - resource_scope 的每个维度都必须被父维度覆盖，父维度受限而子维度为空
//     视为扩大；
//   - 子委派的过期时间不得超过父委派剩余有效期，MaxTTL 不得超过父 MaxTTL。
func (s *delegationService) Create(ctx context.Context, orgID, createdBy, actorRole string, in CreateDelegationInput) (Delegation, error) {
	orgID = strings.TrimSpace(orgID)
	createdBy = strings.TrimSpace(createdBy)
	if orgID == "" || createdBy == "" {
		return Delegation{}, fmt.Errorf("%w: 组织或创建人缺失", ErrDelegationInvalid)
	}
	now := s.now()
	delegation, err := normalizeDelegationInput(in, now)
	if err != nil {
		return Delegation{}, err
	}
	delegation.OrganizationID = orgID
	delegation.CreatedBy = createdBy
	delegation.CreatedAt = now

	if delegation.ParentDelegationID == "" {
		// 根委派由人类/系统操作者创建，必须具备显式 delegate 权限。
		if !identity.HasPermission(actorRole, identity.PermAgentsDelegate) {
			return Delegation{}, fmt.Errorf("%w: 创建委派需要 %s", ErrDelegationPermissionDenied, identity.PermAgentsDelegate)
		}
	} else {
		parent, err := s.store.GetDelegation(ctx, orgID, delegation.ParentDelegationID)
		if err != nil {
			return Delegation{}, err
		}
		if err := validateChainedDelegation(parent, delegation, now); err != nil {
			return Delegation{}, err
		}
	}
	return s.store.CreateDelegation(ctx, delegation)
}

func normalizeDelegationInput(in CreateDelegationInput, now time.Time) (Delegation, error) {
	parentAgentID := strings.TrimSpace(in.ParentAgentID)
	childAgentID := strings.TrimSpace(in.ChildAgentID)
	product := strings.TrimSpace(in.Product)
	switch {
	case parentAgentID == "" || len(parentAgentID) > MaxDelegationAgentIDLength:
		return Delegation{}, fmt.Errorf("%w: parent_agent_id 不能为空且不能超过 %d 字符", ErrDelegationInvalid, MaxDelegationAgentIDLength)
	case childAgentID == "" || len(childAgentID) > MaxDelegationAgentIDLength:
		return Delegation{}, fmt.Errorf("%w: child_agent_id 不能为空且不能超过 %d 字符", ErrDelegationInvalid, MaxDelegationAgentIDLength)
	case parentAgentID == childAgentID:
		return Delegation{}, fmt.Errorf("%w: 父 Agent 与子 Agent 不能相同", ErrDelegationInvalid)
	case len(product) > MaxDelegationProductLength:
		return Delegation{}, fmt.Errorf("%w: product 不能超过 %d 字符", ErrDelegationInvalid, MaxDelegationProductLength)
	}
	actions, err := normalizeDelegatedActions(in.AllowedActions)
	if err != nil {
		return Delegation{}, err
	}
	scope, err := normalizeDelegationScope(in.ResourceScope)
	if err != nil {
		return Delegation{}, err
	}
	expiresAt, err := resolveDelegationExpiry(in.TTL, in.ExpiresAt, now)
	if err != nil {
		return Delegation{}, err
	}
	return Delegation{
		ParentAgentID:      parentAgentID,
		ChildAgentID:       childAgentID,
		Product:            product,
		AllowedActions:     actions,
		ResourceScope:      scope,
		MaxTTL:             expiresAt.Sub(now),
		ParentDelegationID: strings.TrimSpace(in.ParentDelegationID),
		ExpiresAt:          expiresAt,
	}, nil
}

// resolveDelegationExpiry 要求 TTL 或 ExpiresAt 至少一个；同时提供时取更早
// 的时间，并强制不超过 MaxDelegationTTL。
func resolveDelegationExpiry(ttl time.Duration, expiresAt *time.Time, now time.Time) (time.Time, error) {
	if ttl < 0 {
		return time.Time{}, fmt.Errorf("%w: ttl 不能为负", ErrDelegationInvalid)
	}
	expires := time.Time{}
	switch {
	case expiresAt != nil:
		expires = expiresAt.UTC()
		if !expires.After(now) {
			return time.Time{}, fmt.Errorf("%w: expires_at 必须晚于当前时间", ErrDelegationInvalid)
		}
		if ttl > 0 {
			cap := now.Add(ttl)
			if expires.After(cap) {
				expires = cap
			}
		}
	case ttl > 0:
		expires = now.Add(ttl)
	default:
		return time.Time{}, fmt.Errorf("%w: 需要 ttl_seconds 或 expires_at", ErrDelegationInvalid)
	}
	if expires.Sub(now) > MaxDelegationTTL {
		return time.Time{}, fmt.Errorf("%w: ttl 不能超过 %s", ErrDelegationInvalid, MaxDelegationTTL)
	}
	return expires, nil
}

func normalizeDelegatedActions(raw []DelegatedAction) ([]DelegatedAction, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: allowed_actions 至少需要一个动作", ErrDelegationInvalid)
	}
	if len(raw) > MaxDelegationActions {
		return nil, fmt.Errorf("%w: allowed_actions 最多 %d 项", ErrDelegationInvalid, MaxDelegationActions)
	}
	out := make([]DelegatedAction, 0, len(raw))
	seen := make(map[DelegatedAction]bool, len(raw))
	for _, action := range raw {
		action = DelegatedAction(strings.TrimSpace(string(action)))
		if action == "egress" {
			action = DelegatedActionDataEgress
		}
		if !action.Valid() {
			return nil, fmt.Errorf("%w: allowed_action %q 无效", ErrDelegationInvalid, action)
		}
		if !seen[action] {
			seen[action] = true
			out = append(out, action)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func normalizeDelegationScope(scope DelegationScope) (DelegationScope, error) {
	var err error
	if scope.Paths, err = normalizeDelegationEntries("paths", scope.Paths); err != nil {
		return DelegationScope{}, err
	}
	if scope.Hosts, err = normalizeDelegationEntries("hosts", scope.Hosts); err != nil {
		return DelegationScope{}, err
	}
	if scope.DataClasses, err = normalizeDelegationEntries("data_classes", scope.DataClasses); err != nil {
		return DelegationScope{}, err
	}
	classes := make([]string, 0, len(scope.DataClasses))
	for _, value := range scope.DataClasses {
		class := strings.ToLower(value)
		if !knownDelegationDataClasses[class] {
			return DelegationScope{}, fmt.Errorf("%w: data_class %q 未知", ErrDelegationInvalid, value)
		}
		classes = append(classes, class)
	}
	sort.Strings(classes)
	scope.DataClasses = classes
	return scope, nil
}

func normalizeDelegationEntries(field string, values []string) ([]string, error) {
	if len(values) > MaxDelegationScopeEntries {
		return nil, fmt.Errorf("%w: %s 最多 %d 项", ErrDelegationInvalid, field, MaxDelegationScopeEntries)
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > MaxDelegationScopeEntryLength {
			return nil, fmt.Errorf("%w: %s 条目不能超过 %d 字符", ErrDelegationInvalid, field, MaxDelegationScopeEntryLength)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out, nil
}

// validateChainedDelegation 强制链式委派不扩大父委派。
func validateChainedDelegation(parent, child Delegation, now time.Time) error {
	if parent.RevokedAt != nil {
		return fmt.Errorf("%w: 父委派已撤销", ErrDelegationRevoked)
	}
	if !parent.ExpiresAt.After(now) {
		return fmt.Errorf("%w: 父委派已过期", ErrDelegationExpired)
	}
	if parent.ChildAgentID != child.ParentAgentID {
		return fmt.Errorf("%w: 父委派的子 Agent 与新委派的父 Agent 不一致", ErrDelegationInvalid)
	}
	if parent.Product != "" && child.Product != "" && parent.Product != child.Product {
		return fmt.Errorf("%w: product 与父委派不一致", ErrDelegationInvalid)
	}
	if !delegatedActionsSubset(child.AllowedActions, parent.AllowedActions) {
		return fmt.Errorf("%w: allowed_actions 超出父委派", ErrDelegationScopeExceeded)
	}
	if !delegationScopeSubset(child.ResourceScope, parent.ResourceScope) {
		return fmt.Errorf("%w: resource_scope 超出父委派", ErrDelegationScopeExceeded)
	}
	if child.ExpiresAt.After(parent.ExpiresAt) {
		return fmt.Errorf("%w: TTL 超过父委派剩余有效期", ErrDelegationScopeExceeded)
	}
	if child.MaxTTL > parent.MaxTTL {
		return fmt.Errorf("%w: max_ttl 超过父委派", ErrDelegationScopeExceeded)
	}
	return nil
}

// Get 返回组织内单条委派。
func (s *delegationService) Get(ctx context.Context, orgID, delegationID string) (Delegation, error) {
	orgID = strings.TrimSpace(orgID)
	delegationID = strings.TrimSpace(delegationID)
	if orgID == "" || delegationID == "" {
		return Delegation{}, fmt.Errorf("%w: 组织或委派 ID 缺失", ErrDelegationInvalid)
	}
	return s.store.GetDelegation(ctx, orgID, delegationID)
}

// List 返回组织内委派列表，limit 上限 200。
func (s *delegationService) List(ctx context.Context, orgID string, filter DelegationListFilter) ([]Delegation, string, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return nil, "", fmt.Errorf("%w: 组织缺失", ErrDelegationInvalid)
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	return s.store.ListDelegations(ctx, orgID, filter)
}

// Revoke 撤销委派；重复撤销幂等。
func (s *delegationService) Revoke(ctx context.Context, orgID, delegationID string) (Delegation, error) {
	orgID = strings.TrimSpace(orgID)
	delegationID = strings.TrimSpace(delegationID)
	if orgID == "" || delegationID == "" {
		return Delegation{}, fmt.Errorf("%w: 组织或委派 ID 缺失", ErrDelegationInvalid)
	}
	return s.store.RevokeDelegation(ctx, orgID, delegationID, s.now())
}

// Validate 见 DelegationService。
func (s *delegationService) Validate(ctx context.Context, principal Principal, action Action, resource Resource) error {
	if strings.TrimSpace(principal.DelegationID) == "" {
		return nil
	}
	if strings.TrimSpace(principal.OrgID) == "" {
		return ErrDelegationInvalid
	}
	delegation, err := s.store.GetDelegation(ctx, principal.OrgID, principal.DelegationID)
	if err != nil {
		return err
	}
	now := s.now()
	if err := ValidateDelegation(delegation, principal, action, resource, now); err != nil {
		return err
	}
	return ValidateDelegationChain(ctx, s, delegation, now)
}

// LookupDelegation 见 DelegationService。
func (s *delegationService) LookupDelegation(ctx context.Context, orgID, delegationID string) (Delegation, error) {
	return s.store.GetDelegation(ctx, orgID, delegationID)
}

// ValidateDelegation 是纯函数校验：委派必须属于 principal 的组织、未撤销、
// 未过期、绑定该子 Agent，并覆盖动作与资源。未声明 DelegationID 时不调用
// 本函数（无委派路径不受影响）。
func ValidateDelegation(delegation Delegation, principal Principal, action Action, resource Resource, now time.Time) error {
	if delegation.OrganizationID == "" || principal.OrgID == "" || delegation.OrganizationID != principal.OrgID {
		return ErrDelegationInvalid
	}
	if delegation.RevokedAt != nil {
		return ErrDelegationRevoked
	}
	if !delegation.ExpiresAt.After(now) {
		return ErrDelegationExpired
	}
	if !delegationChildMatches(delegation, principal) {
		return ErrDelegationInvalid
	}
	if principal.ParentAgentID != "" && delegation.ParentAgentID != principal.ParentAgentID {
		return ErrDelegationInvalid
	}
	if !containsDelegatedAction(delegation.AllowedActions, DelegatedAction(action)) {
		return ErrDelegationScopeExceeded
	}
	if !delegationScopeCoversResource(delegation.ResourceScope, resource) {
		return ErrDelegationScopeExceeded
	}
	return nil
}

// ValidateDelegationChain 沿 parent_delegation_id 逐层校验祖先委派仍然有效。
// 祖先被撤销或过期后，整条子委派链立即失效，避免通过子委派绕过父级撤销；
// 同时复核每一层仍然覆盖下一层（防御直接改库写入的非法链）并检测环。
func ValidateDelegationChain(ctx context.Context, lookup DelegationLookup, delegation Delegation, now time.Time) error {
	if lookup == nil {
		return ErrDelegationInvalid
	}
	seen := map[string]bool{delegation.ID: true}
	current := delegation
	for current.ParentDelegationID != "" {
		if seen[current.ParentDelegationID] {
			return ErrDelegationInvalid
		}
		seen[current.ParentDelegationID] = true
		parent, err := lookup.LookupDelegation(ctx, delegation.OrganizationID, current.ParentDelegationID)
		if err != nil {
			return ErrDelegationInvalid
		}
		if parent.OrganizationID != delegation.OrganizationID {
			return ErrDelegationInvalid
		}
		if parent.RevokedAt != nil {
			return ErrDelegationRevoked
		}
		if !parent.ExpiresAt.After(now) {
			return ErrDelegationExpired
		}
		if parent.ChildAgentID != current.ParentAgentID {
			return ErrDelegationInvalid
		}
		if !delegatedActionsSubset(current.AllowedActions, parent.AllowedActions) ||
			!delegationScopeSubset(current.ResourceScope, parent.ResourceScope) {
			return ErrDelegationScopeExceeded
		}
		if current.ExpiresAt.After(parent.ExpiresAt) || current.MaxTTL > parent.MaxTTL {
			return ErrDelegationScopeExceeded
		}
		current = parent
	}
	return nil
}

func delegationChildMatches(delegation Delegation, principal Principal) bool {
	if delegation.ChildAgentID == "" {
		return false
	}
	return (principal.AgentID != "" && delegation.ChildAgentID == principal.AgentID) ||
		(principal.InstallationID != "" && delegation.ChildAgentID == principal.InstallationID)
}

func containsDelegatedAction(actions []DelegatedAction, target DelegatedAction) bool {
	for _, action := range actions {
		if action == target {
			return true
		}
	}
	return false
}

func delegatedActionsSubset(child, parent []DelegatedAction) bool {
	for _, action := range child {
		if !containsDelegatedAction(parent, action) {
			return false
		}
	}
	return true
}

// delegationScopeSubset 报告 child 是否完全落在 parent 范围内。父维度为空
// 表示该维度不限制；父维度受限而子维度为空属于扩大，直接拒绝。
func delegationScopeSubset(child, parent DelegationScope) bool {
	if len(parent.Paths) > 0 && len(child.Paths) == 0 {
		return false
	}
	if len(parent.Hosts) > 0 && len(child.Hosts) == 0 {
		return false
	}
	if len(parent.DataClasses) > 0 && len(child.DataClasses) == 0 {
		return false
	}
	for _, value := range child.Paths {
		if !delegationPathCovered(parent.Paths, value) {
			return false
		}
	}
	for _, value := range child.Hosts {
		if !delegationFoldCovered(parent.Hosts, value) {
			return false
		}
	}
	for _, value := range child.DataClasses {
		if !delegationFoldCovered(parent.DataClasses, value) {
			return false
		}
	}
	return true
}

// delegationScopeCoversResource 报告一次请求的资源是否被委派 scope 覆盖。
// 请求未提供某维度而委派限制了该维度时按不覆盖处理（fail closed）；请求
// 提供多个值时要求全部被覆盖。
func delegationScopeCoversResource(scope DelegationScope, resource Resource) bool {
	if len(scope.Paths) > 0 {
		if len(resource.Paths) == 0 {
			return false
		}
		for _, value := range resource.Paths {
			if !delegationPathCovered(scope.Paths, value) {
				return false
			}
		}
	}
	if len(scope.Hosts) > 0 {
		if len(resource.Hosts) == 0 {
			return false
		}
		for _, value := range resource.Hosts {
			if !delegationFoldCovered(scope.Hosts, value) {
				return false
			}
		}
	}
	if len(scope.DataClasses) > 0 {
		if len(resource.DataClasses) == 0 {
			return false
		}
		for _, value := range resource.DataClasses {
			if !delegationFoldCovered(scope.DataClasses, value) {
				return false
			}
		}
	}
	return true
}

// delegationPathCovered 匹配精确路径或以 "/" 结尾的目录前缀；allowed 为空
// 表示不限制。
func delegationPathCovered(allowed []string, value string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, entry := range allowed {
		if entry == value {
			return true
		}
		if strings.HasSuffix(entry, "/") && strings.HasPrefix(value, entry) {
			return true
		}
	}
	return false
}

func delegationFoldCovered(allowed []string, value string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, entry := range allowed {
		if strings.EqualFold(entry, value) {
			return true
		}
	}
	return false
}

// DelegationLookup 由外层装配注入，用于校验 principal 声明的委派。实现必须
// 按组织过滤；不存在或跨组织时返回 ErrDelegationNotFound。
type DelegationLookup interface {
	LookupDelegation(ctx context.Context, orgID, delegationID string) (Delegation, error)
}

// WithDelegations 安装委派查询。未携带 DelegationID 的 principal 判定路径
// 完全不变；携带时在组织/RBAC 之后、目标与能力门禁之前追加委派覆盖检查。
func (e *Evaluator) WithDelegations(lookup DelegationLookup) *Evaluator {
	if e != nil {
		e.delegations = lookup
	}
	return e
}

func (e *Evaluator) delegationDecision(ctx context.Context, principal Principal, action Action, resource Resource) *Decision {
	if e == nil || e.delegations == nil {
		return decisionPtr(deny(ReasonDelegationInvalid))
	}
	delegation, err := e.delegations.LookupDelegation(ctx, principal.OrgID, principal.DelegationID)
	if err != nil {
		return decisionPtr(deny(ReasonDelegationInvalid))
	}
	now := time.Now()
	if err := ValidateDelegation(delegation, principal, action, resource, now); err != nil {
		return decisionPtr(deny(delegationReason(err)))
	}
	if err := ValidateDelegationChain(ctx, e.delegations, delegation, now); err != nil {
		return decisionPtr(deny(delegationReason(err)))
	}
	return nil
}

func delegationReason(err error) string {
	switch {
	case errors.Is(err, ErrDelegationNotFound), errors.Is(err, ErrDelegationInvalid):
		return ReasonDelegationInvalid
	case errors.Is(err, ErrDelegationExpired):
		return ReasonDelegationExpired
	case errors.Is(err, ErrDelegationRevoked):
		return ReasonDelegationRevoked
	case errors.Is(err, ErrDelegationScopeExceeded):
		return ReasonDelegationScopeExceeded
	default:
		return ReasonDelegationInvalid
	}
}
