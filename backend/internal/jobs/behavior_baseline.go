package jobs

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

// BehaviorBaselineStore 是行为基线 Worker 需要的最小持久化能力。所有方法
// 按 organization 作用域，且只读写有界聚合与有界标签。
type BehaviorBaselineStore interface {
	LoadRecentBehaviorSessions(ctx context.Context, since time.Time, limit int) ([]behavior.SessionSample, error)
	// ApplyBehaviorBaseline 在同一事务/行锁内完成读改写，并把会话标记为已处理。
	ApplyBehaviorBaseline(ctx context.Context, orgID, endpointID, agentProduct, role string,
		mutate func(prior behavior.Baseline, found bool) (behavior.Baseline, error),
		sessionIDs []string) (behavior.Baseline, error)
}

// BehaviorBaselineWorker 周期性把最近会话聚合成跨会话行为基线。它不生成
// finding、告警或策略决定；单轮失败只记录日志并在下一轮重试。
type BehaviorBaselineWorker struct {
	logger    *slog.Logger
	store     BehaviorBaselineStore
	interval  time.Duration
	lookback  time.Duration
	batchSize int
	now       func() time.Time
}

// NewBehaviorBaselineWorker 构造 Worker。interval/lookback/batchSize 为零时
// 使用安全默认值。
func NewBehaviorBaselineWorker(logger *slog.Logger, store BehaviorBaselineStore, interval time.Duration) *BehaviorBaselineWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	return &BehaviorBaselineWorker{
		logger:    logger,
		store:     store,
		interval:  interval,
		lookback:  7 * 24 * time.Hour,
		batchSize: 200,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// Run 按固定周期执行聚合，直到 ctx 取消。启动后先立即处理一批，避免新进程
// 在第一个 tick 之前长时间没有基线数据。
func (w *BehaviorBaselineWorker) Run(ctx context.Context) error {
	if _, err := w.ProcessBatch(ctx); err != nil {
		w.logger.Warn("行为基线聚合失败", "error", err)
	}
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := w.ProcessBatch(ctx); err != nil {
				w.logger.Warn("行为基线聚合失败", "error", err)
			}
		}
	}
}

// ProcessBatch 扫描一批最近会话并按作用域更新基线。返回实际写入的会话数。
// 行为基线是异步信号，任何失败都不能阻塞事件摄入或研判。
func (w *BehaviorBaselineWorker) ProcessBatch(ctx context.Context) (int, error) {
	samples, err := w.store.LoadRecentBehaviorSessions(ctx, w.now().Add(-w.lookback), w.batchSize)
	if err != nil {
		return 0, err
	}
	groups := groupBehaviorSessions(samples)
	if len(groups) == 0 {
		return 0, nil
	}
	processed := 0
	for key, group := range groups {
		if err := w.processGroup(ctx, key, group); err != nil {
			w.logger.Warn("行为基线作用域聚合失败",
				"organization", key.organizationID, "endpoint", key.endpointID,
				"agent_product", key.agentProduct, "role", key.role,
				"sessions", len(group), "error", err)
			continue
		}
		processed += len(group)
	}
	return processed, nil
}

type behaviorGroupKey struct {
	organizationID string
	endpointID     string
	agentProduct   string
	role           string
}

type preparedBehaviorSample struct {
	sample   behavior.SessionSample
	features behavior.Features
}

func (w *BehaviorBaselineWorker) processGroup(ctx context.Context, key behaviorGroupKey, group []preparedBehaviorSample) error {
	sort.SliceStable(group, func(i, j int) bool {
		return group[i].sample.LastEventAt.Before(group[j].sample.LastEventAt)
	})
	sessionIDs := sessionIDsFor(group)
	_, err := w.store.ApplyBehaviorBaseline(ctx, key.organizationID, key.endpointID, key.agentProduct, key.role,
		func(prior behavior.Baseline, _ bool) (behavior.Baseline, error) {
			prior.OrganizationID = key.organizationID
			prior.EndpointID = key.endpointID
			prior.AgentProduct = key.agentProduct
			prior.Role = key.role
			for _, prepared := range group {
				at := prepared.sample.LastEventAt
				if at.IsZero() {
					at = w.now()
				}
				prior = behavior.Update(prior, prepared.features, at)
			}
			return prior, nil
		}, sessionIDs)
	return err
}

func sessionIDsFor(group []preparedBehaviorSample) []string {
	ids := make([]string, 0, len(group))
	for _, prepared := range group {
		ids = append(ids, prepared.sample.SessionID)
	}
	return ids
}

func groupBehaviorSessions(samples []behavior.SessionSample) map[behaviorGroupKey][]preparedBehaviorSample {
	groups := map[behaviorGroupKey][]preparedBehaviorSample{}
	for _, sample := range samples {
		features := behavior.ExtractFeatures(sample)
		key := behaviorGroupKey{
			organizationID: sample.OrganizationID,
			endpointID:     sample.EndpointID,
			agentProduct:   strings.TrimSpace(sample.AgentProduct),
			role:           features.Role,
		}
		groups[key] = append(groups[key], preparedBehaviorSample{sample: sample, features: features})
	}
	return groups
}
