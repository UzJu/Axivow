package main

// 每用户 helper 的产品接入周期安装。
//
// helper 启动后立即执行一次安装/修复，随后按
// integrations.ensure_interval_seconds 周期复查，使用户在 helper 启动后新装
// 的 AI 产品无需重启 helper 即可接入。周期、退避与日志节流逻辑保持为纯函数
// 或可注入 logf/attempt 的形式，便于单元测试；循环绑定 helper 的 ctx，收到
// SIGTERM/SIGINT 后退出，且不会阻塞 helper 的 HTTP 服务。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

const (
	// maxEnsureBackoff 是同一产品连续安装失败时的最大重试间隔。
	maxEnsureBackoff = 10 * time.Minute
	// ensureLogThrottle 抑制同一产品重复的相同错误日志，避免 journal 每个周期
	// 追加一行。指数退避本身已放慢重试；节流还覆盖成功/失败交替的情况。
	ensureLogThrottle = 10 * time.Minute
)

// ensureBackoff 是单个产品的指数退避状态机：成功时回到基础间隔，连续失败从
// 基础间隔起翻倍，直到上限。
type ensureBackoff struct {
	base    time.Duration
	max     time.Duration
	current time.Duration
}

// after 返回下一次尝试前的等待时间与更新后的状态。失败不改变基础间隔；
// 成功清空退避。上限取 max 与 base 的较大者，避免配置的间隔本身超过上限时
// 退避反而缩短周期。
func (b ensureBackoff) after(failed bool) (time.Duration, ensureBackoff) {
	next := ensureBackoff{base: b.base, max: b.max}
	if !failed {
		return b.base, next
	}
	delay := b.current
	if delay <= 0 {
		delay = b.base
	} else {
		delay *= 2
	}
	if limit := maxDuration(b.max, b.base); delay > limit {
		delay = limit
	}
	next.current = delay
	return delay, next
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// nextWake 返回循环可以休眠到最早到期尝试的时长；没有到期项时为 0。
func nextWake(now time.Time, due []time.Time) time.Duration {
	if len(due) == 0 {
		return 0
	}
	wait := due[0].Sub(now)
	for _, at := range due[1:] {
		if d := at.Sub(now); d < wait {
			wait = d
		}
	}
	if wait < 0 {
		return 0
	}
	return wait
}

// ensureLogState 节流单个产品重复的相同安装错误，并在恢复时报告一次。
type ensureLogState struct {
	message string
	at      time.Time
}

// record 在 err 为 nil 时报告恢复（仅在之前有失败时）；失败时仅在消息变化或
// 距上次记录超过 throttle 时写日志。
func (s *ensureLogState) record(id adapter.ProductID, err error, now time.Time, throttle time.Duration, logf func(string, ...any)) {
	if err == nil {
		if s.message != "" {
			logf("Axivow Helper：%s 用户集成已恢复", id)
			s.message = ""
			s.at = now
		}
		return
	}
	message := err.Error()
	if message == s.message && now.Sub(s.at) < throttle {
		return
	}
	s.message = message
	s.at = now
	logf("Axivow Helper：安装 %s 用户集成失败：%v", id, err)
}

// runEnsureLoop 立即对每个 adapter 执行一次 attempt，之后按各 adapter 的到期
// 时间重复执行，直到 ctx 被取消。单个产品的失败只影响它自己的退避，不影响
// 其他产品。
func runEnsureLoop(
	ctx context.Context,
	interval time.Duration,
	adapters []integration.Adapter,
	attempt func(integration.Adapter) error,
	logf func(string, ...any),
) {
	if len(adapters) == 0 {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	now := time.Now()
	backoffs := make([]ensureBackoff, len(adapters))
	due := make([]time.Time, len(adapters))
	logs := make([]ensureLogState, len(adapters))
	for i := range adapters {
		backoffs[i] = ensureBackoff{base: interval, max: maxEnsureBackoff}
		due[i] = now
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for i, agentAdapter := range adapters {
			if ctx.Err() != nil {
				return
			}
			if time.Now().Before(due[i]) {
				continue
			}
			err := attempt(agentAdapter)
			delay, backoff := backoffs[i].after(err != nil)
			backoffs[i] = backoff
			at := time.Now()
			due[i] = at.Add(delay)
			logs[i].record(agentAdapter.Descriptor().ID, err, at, ensureLogThrottle, logf)
		}
		timer.Reset(nextWake(time.Now(), due))
	}
}

// runUserIntegrationEnsure 为当前用户安装或修复所有已启用的产品接入：启动后
// 立即执行一次，随后按配置周期执行。安装失败只降级该产品（带指数退避），
// 不影响 helper 继续提供 Hook 决策。
func runUserIntegrationEnsure(
	ctx context.Context,
	cfg config.Config,
	registry *integration.Registry,
	agents agentList,
	all bool,
	home, configPath string,
) {
	selected, err := selectedAdapters(registry, agents, all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：", err)
		return
	}
	exe, _ := os.Executable()
	configAbs, _ := filepath.Abs(configPath)
	// The helper runs as the user; integration state must stay in that user's
	// ~/.axivow, not the root-owned shared state directory.
	stateDir := filepath.Join(home, ".axivow")
	logf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
	attempt := func(agentAdapter integration.Adapter) error {
		if skipInstallReason(&cfg, agentAdapter) != "" {
			return nil
		}
		paths := adapterPathsFor(agentAdapter, &cfg, home, stateDir)
		opts := installOptionsFor(agentAdapter, &cfg, home, exe, configAbs, paths)
		// 快速路径：产品已是最新时不做完整 Install（Codex 否则每个周期都会
		// 启动 `codex --version` 并重写状态）。没有实现 InstallChecker 的产品
		// 回退到原来的 Install 行为。
		if checker, ok := agentAdapter.(integration.InstallChecker); ok && !checker.NeedsInstall(opts) {
			return nil
		}
		ownershipFixes, err := installAdapterWithOwnership(agentAdapter, opts, paths)
		if err != nil {
			return err
		}
		for _, fix := range ownershipFixes {
			logf("Axivow Helper：恢复 %s 用户文件所有权失败：%v", agentAdapter.Descriptor().ID, fix)
		}
		return nil
	}
	interval := time.Duration(cfg.Integrations.EnsureInterval()) * time.Second
	runEnsureLoop(ctx, interval, selected, attempt, logf)
}
