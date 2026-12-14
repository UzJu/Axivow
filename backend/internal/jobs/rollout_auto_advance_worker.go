package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// defaultRolloutAutoAdvanceInterval 是自动推进 Worker 的默认扫描周期。
const defaultRolloutAutoAdvanceInterval = 15 * time.Second

// RolloutAutoAdvanceService 是 Worker 需要的自动推进能力，由
// *rollout.Service 实现。
type RolloutAutoAdvanceService interface {
	ListAutoAdvance(ctx context.Context, now time.Time) ([]rollout.AutoAdvanceCandidate, error)
	AutoAdvance(ctx context.Context, orgID, rolloutID string) (rollout.AutoAdvanceResult, error)
	// BackfillMaterialization 对所有 active 计划补齐当前波缺失的 upgrade
	// action，但绝不自动推进波次（手动计划仍需管理员 promote）。
	BackfillMaterialization(ctx context.Context) (int, error)
	// ReconcileOfferedTargets 收敛已终态或超过 offer TTL 的 offered target。
	ReconcileOfferedTargets(ctx context.Context, now time.Time) (int, error)
}

// AuditWriter 与后台评估 Worker 使用的审计写入端口同形；nil 时跳过审计（测试）。
type AuditWriter interface {
	AppendAudit(ctx context.Context, orgID string, rec audit.Record) error
}

// RolloutAutoAdvanceWorker 周期性扫描 automatic rollout：窗口内按停留间隔
// 推进下一波，窗口结束或失败率超过阈值时自动暂停。端点仍然只按控制面
// 物化的 upgrade action 升级；本 Worker 只改计划/波次状态。
type RolloutAutoAdvanceWorker struct {
	logger   *slog.Logger
	service  RolloutAutoAdvanceService
	audit    AuditWriter
	interval time.Duration
	now      func() time.Time
}

// NewRolloutAutoAdvanceWorker 构造自动推进 Worker。interval 非正时使用
// 15 秒默认值。
func NewRolloutAutoAdvanceWorker(logger *slog.Logger, service RolloutAutoAdvanceService, auditWriter AuditWriter, interval time.Duration) *RolloutAutoAdvanceWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultRolloutAutoAdvanceInterval
	}
	return &RolloutAutoAdvanceWorker{
		logger: logger, service: service, audit: auditWriter, interval: interval,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock 注入测试时钟，返回自身以便链式构造。生产装配不调用。
func (w *RolloutAutoAdvanceWorker) WithClock(now func() time.Time) *RolloutAutoAdvanceWorker {
	if now != nil {
		w.now = now
	}
	return w
}

// Run 启动后立即扫描一次，随后按 interval 定时扫描，直到 ctx 取消。
// 单轮扫描失败不会终止循环。
func (w *RolloutAutoAdvanceWorker) Run(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	w.sweep(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			w.sweep(ctx)
		}
	}
}

// sweep 执行一次候选扫描。候选查询失败只记录日志；单个计划失败不阻塞
// 其他计划，下一轮重试。每轮先补齐所有 active 计划缺失的物化，再收敛已无法
// 投递的 offered target，最后处理自动推进候选。
func (w *RolloutAutoAdvanceWorker) sweep(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if filled, err := w.service.BackfillMaterialization(ctx); err != nil {
		if ctx.Err() == nil {
			w.logger.Warn("Agent 灰度补物化失败", "error", err)
		}
	} else if filled > 0 {
		w.logger.Info("Agent 灰度补物化完成", "filled", filled)
	}
	if skipped, err := w.service.ReconcileOfferedTargets(ctx, w.now()); err != nil {
		if ctx.Err() == nil {
			w.logger.Warn("Agent 灰度 offered target 收敛失败", "error", err)
		}
	} else if skipped > 0 {
		w.logger.Info("Agent 灰度 offered target 已收敛", "skipped", skipped)
	}
	if ctx.Err() != nil {
		return
	}
	candidates, err := w.service.ListAutoAdvance(ctx, w.now())
	if err != nil {
		w.logger.Warn("Agent 灰度自动推进候选扫描失败", "error", err)
		return
	}
	for _, c := range candidates {
		if ctx.Err() != nil {
			return
		}
		res, err := w.service.AutoAdvance(ctx, c.OrgID, c.RolloutID)
		if err != nil {
			w.logger.Warn("Agent 灰度自动推进失败", "rollout_id", c.RolloutID, "error", err)
			continue
		}
		w.recordResult(ctx, res)
	}
}

// recordResult 只在 Service 真正完成一次状态迁移时写审计；并发竞争返回的
// no-op 结果（Started/Advanced/Paused/Completed 全为 false）不产生审计。
func (w *RolloutAutoAdvanceWorker) recordResult(ctx context.Context, res rollout.AutoAdvanceResult) {
	switch {
	case res.Paused:
		w.writeAudit(ctx, res.OrgID, audit.Record{
			ActorType: "system", ActorID: "system",
			Action: "agent.rollout.pause", TargetType: "agent_rollout", TargetID: res.RolloutID,
			Result: "success",
			Diff: map[string]any{
				"trigger": "auto", "reason": res.PauseReason,
				"failed": res.Failed, "finished": res.Finished, "failure_rate": res.FailureRate,
			},
		})
		// 失败率/窗口暂停的告警出口：结构化 WARN 日志（指标见 Task 18）。
		w.logger.Warn("Agent 灰度计划自动暂停",
			"rollout_id", res.RolloutID, "reason", res.PauseReason,
			"failed", res.Failed, "finished", res.Finished, "failure_rate", res.FailureRate)
	case res.Started:
		w.writeAudit(ctx, res.OrgID, audit.Record{
			ActorType: "system", ActorID: "system",
			Action: "agent.rollout.start", TargetType: "agent_rollout", TargetID: res.RolloutID,
			Result: "success",
			Diff:   map[string]any{"trigger": "auto"},
		})
		w.logger.Info("Agent 灰度计划自动启动", "rollout_id", res.RolloutID)
	case res.Completed:
		// 最后一波完成时 Service 同时置 Advanced=true、PromotedWave=0；完成
		// 事件优先于推进事件，避免写出 wave_seq=0 的 promote 审计。
		w.writeAudit(ctx, res.OrgID, audit.Record{
			ActorType: "system", ActorID: "system",
			Action: "agent.rollout.complete", TargetType: "agent_rollout", TargetID: res.RolloutID,
			Result: "success",
			Diff:   map[string]any{"trigger": "auto"},
		})
	case res.Advanced:
		w.writeAudit(ctx, res.OrgID, audit.Record{
			ActorType: "system", ActorID: "system",
			Action: "agent.rollout.promote", TargetType: "agent_rollout", TargetID: res.RolloutID,
			Result: "success",
			Diff:   map[string]any{"trigger": "auto", "wave_seq": res.PromotedWave},
		})
	}
}

// writeAudit 与后台评估 Worker 同语义：失败只记日志，不影响状态推进。
func (w *RolloutAutoAdvanceWorker) writeAudit(ctx context.Context, orgID string, rec audit.Record) {
	if w.audit == nil {
		return
	}
	if err := w.audit.AppendAudit(ctx, orgID, rec); err != nil {
		w.logger.Warn("写入 Agent 灰度审计失败", "action", rec.Action, "target_id", rec.TargetID, "error", err)
	}
}
