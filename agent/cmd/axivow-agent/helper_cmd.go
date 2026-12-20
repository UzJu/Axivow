package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/bridgeipc"
	"github.com/UzJu/Axivow/agent/internal/config"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// runHelperCommand runs the per-user helper: it optionally refreshes product
// integrations, then serves synchronous hook decisions over loopback.
func runHelperCommand(args []string) {
	if len(args) == 1 && args[0] == "refresh-cli-versions" {
		if err := agy.RefreshCLIVersion(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	fs := flag.NewFlagSet("helper", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	ensure := fs.Bool("ensure-integration", false, "启动时安装/修复当前用户的 AI 产品集成（默认全部已知产品）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：", err)
		os.Exit(2)
	}
	// 计划任务/LaunchAgent 与手动启动可能同时拉起 helper；后者静默退出，
	// 避免两个进程争抢同一份 helper.json。锁不可用不应阻断 Hook 决策。
	lockPath := filepath.Join(filepath.Dir(*configPath), "helper.lock")
	release, locked, lockErr := helper.AcquireSingleInstance(lockPath)
	if lockErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：单实例锁不可用：", lockErr)
	} else if !locked {
		fmt.Println("Axivow Helper 已在运行，本实例退出")
		return
	} else {
		defer release()
	}
	registry := integration.DefaultAdapters()
	applyCursorSettings(registry, cfg)
	applyDeepSeekHarnessSettings(registry, cfg)
	integration.ConfigureCodex(registry, cfg.Integrations.Codex.Scope)
	home, _ := os.UserHomeDir()
	statePath := helper.StatePath(cfg.EventSpoolPath())
	state, err := helper.LoadOrCreateState(statePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：读取状态失败：", err)
		os.Exit(1)
	}
	adapters := map[adapter.ProductID]integration.Adapter{}
	var defaultAdapter integration.Adapter
	for _, id := range registry.List() {
		if agentAdapter, ok := registry.Get(id); ok {
			adapters[id] = agentAdapter
			if defaultAdapter == nil {
				defaultAdapter = agentAdapter
			}
		}
	}
	if claude, ok := registry.Get("claude-code"); ok {
		// 未带产品标识的旧请求按 Claude Code 处理，保持现有行为。
		defaultAdapter = claude
	}
	failClosedMap, offline, deferPID := helperFailureOptions(&cfg, registry.List())
	srv, err := helper.Start(helperServerOptions(cfg, state, home, defaultAdapter, adapters, failClosedMap, offline, deferPID))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：启动失败：", err)
		os.Exit(1)
	}
	defer srv.Close()
	state.URL = srv.URL()
	if err := helper.SaveState(statePath, state); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：写入状态失败：", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go refreshUserCLIVersions(ctx)
	// ProtectHome=read-only 下 daemon 不能写用户 home；helper 以用户身份从
	// /run/axivow/<uid>.json 读取并写入自己的 ~/.axivow。启动时立即同步，
	// 之后轮询 daemon 轮换 capability 后的状态变化。
	go bridgeipc.SyncLoop(ctx, home, 10*time.Second, func(err error) {
		fmt.Fprintln(os.Stderr, "Axivow Helper：同步 bridge 状态失败：", err)
	})
	startUserSpoolReclaim(ctx, cfg)
	startUserSessionRecordsCleanup(ctx, cfg)
	fmt.Printf("Axivow Helper 已启动：%s\n", srv.URL())
	if *ensure {
		// Integration repair runs after the server is ready: a slow or
		// permission-blocked product install (for example macOS TCC gating a
		// user data directory) must not keep hooks on the local fallback path.
		// The pass repeats every integrations.ensure_interval_seconds so a
		// product the user installs later is picked up without restarting the
		// helper. It exits with ctx on SIGTERM/SIGINT.
		go runUserIntegrationEnsure(ctx, cfg, registry, agents, *all, home, *configPath)
	}
	<-ctx.Done()
}

func refreshUserCLIVersions(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := agy.RefreshCLIVersion(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "Axivow Helper:", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// helperServerOptions maps the YAML runtime limits into the helper server.
// Judgment risk bounds come from runtime.judgment_risk_* so a user's risk
// file cannot grow without the operator-set limits.
func helperServerOptions(
	cfg config.Config,
	state helper.State,
	home string,
	defaultAdapter integration.Adapter,
	adapters map[adapter.ProductID]integration.Adapter,
	failClosed map[adapter.ProductID]bool,
	offline bool,
	deferPID *bool,
) helper.Options {
	return helper.Options{
		Addr:               "127.0.0.1:0",
		Capability:         state.Capability,
		PolicyPath:         cfg.PolicyCachePath(),
		SpoolPath:          cfg.EventSpoolPath(),
		Home:               home,
		Adapter:            defaultAdapter,
		Adapters:           adapters,
		FailClosed:         failClosed,
		Offline:            offline,
		DeferPIDResolution: deferPID,
		RiskMaxSessions:    cfg.Runtime.JudgmentRiskMaxSessions,
		RiskTTL:            time.Duration(cfg.Runtime.JudgmentRiskTTLHours) * time.Hour,
	}
}
