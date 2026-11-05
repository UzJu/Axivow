package jobs

import (
	"context"
	"log/slog"
	"time"
)

// defaultActionExpiryInterval 是动作过期扫描的默认间隔。过期是截止时间语义，
// 30 秒的延迟不会让已过期的动作被投递，但会缩小“到点后仍显示可执行”的窗口。
const defaultActionExpiryInterval = 30 * time.Second

// ActionExpiryStore 是 ActionExpiryWorker 需要的持久化能力。实现必须跨组织
// 扫描到期的 control_actions，并在单次调用内以 CAS + 事件流完成状态迁移。
type ActionExpiryStore interface {
	ExpireDueActionsAll(ctx context.Context, now time.Time) (int64, error)
}

// ActionExpiryWorker 周期性把已过截止时间、但仍处于未下发状态的动作标记为
// expired。已 dispatched/executing 或终态的动作由 Agent 回执驱动，不因离线
// 过期被改写；扫描失败只记录日志，不退出 Worker。
type ActionExpiryWorker struct {
	logger   *slog.Logger
	store    ActionExpiryStore
	interval time.Duration
	now      func() time.Time
}

// NewActionExpiryWorker 构造动作过期 Worker。interval 非正时使用 30 秒默认值。
func NewActionExpiryWorker(logger *slog.Logger, store ActionExpiryStore, interval time.Duration) *ActionExpiryWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultActionExpiryInterval
	}
	return &ActionExpiryWorker{
		logger:   logger,
		store:    store,
		interval: interval,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// WithClock 注入测试时钟，返回自身以便链式构造。生产装配不调用。
func (w *ActionExpiryWorker) WithClock(now func() time.Time) *ActionExpiryWorker {
	if now != nil {
		w.now = now
	}
	return w
}

// Run 启动后立即扫描一次，随后按 interval 定时扫描，直到 ctx 取消。
// 单次扫描失败不会终止循环。
func (w *ActionExpiryWorker) Run(ctx context.Context) error {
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

// sweep 执行一次过期扫描。错误只记录日志；ctx 已取消时不再发起新的存储调用。
func (w *ActionExpiryWorker) sweep(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	expired, err := w.store.ExpireDueActionsAll(ctx, w.now())
	if err != nil {
		w.logger.Warn("动作过期扫描失败", "error", err)
		return
	}
	if expired > 0 {
		w.logger.Info("动作过期扫描完成", "expired", expired)
	}
}
