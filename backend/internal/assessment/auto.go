package assessment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// AutoPolicy 是自动评估与手动快速阶段共用的检测策略快照。修订版本只绑定
// 已启用检测器的版本；AI 检测额外绑定语义检测器、提示词与模型配置。
type AutoPolicy struct {
	Detectors       []string
	StaticVersion   string
	SemanticVersion string
	PromptVersion   string
	ModelDigest     string
	ModelRevision   string
	ModelProfile    string
}

// Has reports whether a detector is enabled.
func (p AutoPolicy) Has(name string) bool {
	for _, d := range p.Detectors {
		if d == name {
			return true
		}
	}
	return false
}

// ModelAvailable reports whether an AI-enabled policy has a usable model
// binding. AI 不可用时调用方必须跳过自动评估，不得回退到静态检测。
func (p AutoPolicy) ModelAvailable() bool {
	if !p.Has("ai") {
		return true
	}
	return p.ModelDigest != "" && p.ModelProfile != ""
}

// Revision 返回快速阶段策略修订版本。静态版本只在启用静态检测器时参与，
// 模型配置只在启用 AI 检测器时参与，避免无关配置变化触发重复评估。
func (p AutoPolicy) Revision() string {
	parts := []string{"skill-assessment-policy-2", strings.Join(sortedCopy(p.Detectors), ",")}
	if p.Has("static") {
		parts = append(parts, p.StaticVersion)
	} else {
		parts = append(parts, "")
	}
	if p.Has("ai") {
		parts = append(parts, p.SemanticVersion, p.PromptVersion, p.ModelDigest, p.ModelProfile)
	} else {
		parts = append(parts, "", "", "", "")
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// PolicyRevisionFor 计算手动提交的快速阶段策略修订版本。沙箱检测器不参与
// 快速阶段修订；沙箱策略由 RequestConfig.SandboxPolicyRevision 单独绑定。
func PolicyRevisionFor(detectors []string, modelDigest, modelProfile string) string {
	return AutoPolicy{
		Detectors:       detectors,
		StaticVersion:   StaticDetectorVersion,
		SemanticVersion: SemanticDetectorVersion,
		PromptVersion:   SemanticPromptVersion,
		ModelDigest:     modelDigest,
		ModelProfile:    modelProfile,
	}.Revision()
}

// AutoRequestHash 是自动评估的请求哈希，绑定策略修订、内容版本与检测器集合。
func AutoRequestHash(policyRevision, versionID string, detectors []string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"auto", policyRevision, versionID, strings.Join(sortedCopy(detectors), ","),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// AutoEnqueuer 为已上传的资产版本创建自动评估任务。
type AutoEnqueuer interface {
	Enqueue(ctx context.Context, orgID string, versionIDs []string, origin string) error
}

// PolicyEnqueuer 是可接收调用方当前策略快照的入队实现。HTTP 上传触发在
// 每次请求时读取当前模型配置，避免模型配置热更新后仍使用启动时的旧策略。
type PolicyEnqueuer interface {
	EnqueueWithPolicy(ctx context.Context, orgID string, versionIDs []string, origin string, policy AutoPolicy) error
}

// PolicyActorEnqueuer 是带审计主体的入队实现。上传触发没有浏览器 principal，
// 因此用 Agent 安装身份记录 assessment.create.auto，而不是冒用系统或真实用户。
type PolicyActorEnqueuer interface {
	EnqueueWithPolicyAs(ctx context.Context, orgID string, versionIDs []string, origin string, policy AutoPolicy, actor AuditActor) error
}

// AutoRunStore 是自动入队所需的存储端口；所有查询都按组织作用域。
// CreateAutoRun 返回是否新建了 run，重复上传复用已有 run 时 created=false。
type AutoRunStore interface {
	CreateAutoRun(ctx context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg RequestConfig) (Run, bool, error)
	CountAutoRunsSince(ctx context.Context, orgID string, since time.Time) (int, error)
}

// AutoEnqueuerConfig 控制自动入队的调用方预算。
type AutoEnqueuerConfig struct {
	// MaxRunsPerHour 是每组织每小时自动/回填任务上限；<=0 表示不限。
	MaxRunsPerHour int
	// RequestConfig 绑定到每个自动 run 的请求配置（如沙箱策略修订）。
	RequestConfig RequestConfig
}

// AutoRunEnqueuer 是基于存储的 AutoEnqueuer 默认实现。同一版本与请求哈希
// 复用已有 run，因此重复上传不会重复创建任务。
type AutoRunEnqueuer struct {
	store  AutoRunStore
	policy AutoPolicy
	cfg    AutoEnqueuerConfig
	logger *slog.Logger
	audit  AuditWriter
	now    func() time.Time
}

// NewAutoRunEnqueuer builds the store-backed enqueuer. A nil logger discards
// skip diagnostics; callers that need them pass the service logger.
func NewAutoRunEnqueuer(store AutoRunStore, policy AutoPolicy, cfg AutoEnqueuerConfig, logger *slog.Logger) *AutoRunEnqueuer {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &AutoRunEnqueuer{store: store, policy: policy, cfg: cfg, logger: logger, now: time.Now}
}

// WithAudit sets the best-effort audit writer for automatically created runs.
// A nil writer keeps audit disabled (tests and read-only assemblies).
func (e *AutoRunEnqueuer) WithAudit(writer AuditWriter) *AutoRunEnqueuer {
	if e == nil {
		return e
	}
	e.audit = writer
	return e
}

// Enqueue uses the policy the enqueuer was constructed with.
func (e *AutoRunEnqueuer) Enqueue(ctx context.Context, orgID string, versionIDs []string, origin string) error {
	if e == nil {
		return nil
	}
	return e.EnqueueWithPolicy(ctx, orgID, versionIDs, origin, e.policy)
}

// EnqueueWithPolicy creates auto runs for a system-triggered caller.
func (e *AutoRunEnqueuer) EnqueueWithPolicy(ctx context.Context, orgID string, versionIDs []string, origin string, policy AutoPolicy) error {
	return e.EnqueueWithPolicyAs(ctx, orgID, versionIDs, origin, policy, SystemAuditActor)
}

// EnqueueWithPolicyAs creates one auto run per version. AI 已启用但模型绑定不可
// 用时不创建任何 run（不回退静态）；达到每小时上限时同样跳过。actor 只用于
// 审计，不参与授权决定。
func (e *AutoRunEnqueuer) EnqueueWithPolicyAs(ctx context.Context, orgID string, versionIDs []string, origin string, policy AutoPolicy, actor AuditActor) error {
	if e == nil || e.store == nil || len(versionIDs) == 0 {
		return nil
	}
	if len(policy.Detectors) == 0 {
		e.logger.Warn("自动评估跳过：未配置检测器", "org", orgID)
		return nil
	}
	if !policy.ModelAvailable() {
		e.logger.Warn("自动评估跳过：模型不可用", "org", orgID)
		return nil
	}
	if e.cfg.MaxRunsPerHour > 0 {
		count, err := e.store.CountAutoRunsSince(ctx, orgID, e.now().Add(-time.Hour))
		if err != nil {
			return fmt.Errorf("assessment: count auto runs: %w", err)
		}
		if count >= e.cfg.MaxRunsPerHour {
			e.logger.Warn("自动评估跳过：达到每小时上限", "org", orgID, "limit", e.cfg.MaxRunsPerHour)
			return nil
		}
	}
	revision := policy.Revision()
	cfg := e.requestConfig(policy)
	var errs []error
	for _, versionID := range versionIDs {
		hash := AutoRequestHash(revision, versionID, policy.Detectors)
		run, created, err := e.store.CreateAutoRun(ctx, orgID, versionID, hash, revision, origin, policy.Detectors, cfg)
		if err != nil {
			errs = append(errs, fmt.Errorf("assessment: auto run for version %s: %w", versionID, err))
			continue
		}
		if created {
			WriteAutoCreateAudit(ctx, e.logger, e.audit, orgID, actor, run.ID, origin, revision, "upload", policy.Detectors)
		}
	}
	return errors.Join(errs...)
}

// requestConfig 把策略中的当前模型绑定合并进调用方配置，使自动 run 在创建
// 时即可执行 AI 阶段（模型配置未变更），而不是必然 inconclusive。调用方提供
// 的其它字段（如沙箱策略修订）保留。
func (e *AutoRunEnqueuer) requestConfig(policy AutoPolicy) RequestConfig {
	cfg := e.cfg.RequestConfig
	if !policy.Has("ai") {
		return cfg
	}
	if policy.ModelDigest != "" {
		cfg.ModelDigest = policy.ModelDigest
	}
	if policy.ModelRevision != "" {
		cfg.ModelRevision = policy.ModelRevision
	}
	if policy.ModelProfile != "" {
		cfg.ModelProfile = policy.ModelProfile
	}
	if policy.PromptVersion != "" {
		cfg.PromptRevision = policy.PromptVersion
	}
	return cfg
}

func sortedCopy(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := append([]string(nil), items...)
	sort.Strings(out)
	return out
}
