package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var version = "dev"

const (
	// maxHookInput 与 adapter 的 1 MiB 上限一致。main 先自行限读，便于在超限时
	// drain stdin（避免 Hermes 写入端 BrokenPipe）并按 fail_closed 选择退出码。
	maxHookInput = 1 << 20

	productHermes   = "hermes"
	managedByAxivow = "axivow"

	// 覆盖缺口原因：核心未把输入交给 adapter 时写入 spool 的固定文案，
	// 绝不携带载荷内容。
	hookGapReasonReadFailed = "读取输入失败"
	hookGapReasonOversize   = "输入超过 1 MiB 上限"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			if code := runHookCommand(os.Args[2:]); code != 0 {
				os.Exit(code)
			}
			return
		case "install", "uninstall":
			runManageCommand(os.Args[1], os.Args[2:])
			return
		case "enroll":
			runEnrollCommand(os.Args[2:])
			return
		case "run":
			runDaemon(os.Args[2:])
			return
		case "helper":
			runHelperCommand(os.Args[2:])
			return
		case "purge":
			runPurgeCommand(os.Args[2:])
			return
		case "version", "--version", "-v":
			fmt.Printf("Axivow Agent %s\n", version)
			return
		case "__apply-update":
			runApplyUpdate(os.Args[2:])
			return
		}
	}
	// 兼容 `axivow-agent --config ...`；有子命令时只解析子命令后的参数。
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-") {
		runDaemon(os.Args[1:])
		return
	}
	runDaemon(nil)
}

// runHookCommand 是 AI 产品同步 Hook 的入口：读 stdin 事件、本地决策、写 stdout。
// 使用 daemon 写入的本地策略缓存；缓存缺失时回退 Observe（不改变行为）。
//
// 退出码：
//   - 0：正常完成；阻断/拒绝只通过 stdout 的 JSON 决策表达。
//   - 1：参数或运行时错误。Hermes 中 exit 1 只是告警，不阻断。
//   - 2：仅在 integrations.hermes.fail_closed 为 true 且产品为 hermes 时，用于
//     Hook 内部错误（解析失败、输入超限等），由 Hermes 阻断 pre_tool_call。
//
// fail_closed 只能来自 --config 指向的 YAML；不提供任何业务 CLI 参数。
func runHookCommand(args []string) int {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentID := fs.String("agent", "claude-code", "产品 ID")
	eventName := fs.String("event", "", "原生事件名")
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	managedBy := fs.String("managed-by", "", "集成归属标记（只接受 axivow）")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *managedBy != "" && *managedBy != managedByAxivow {
		fmt.Fprintf(os.Stderr, "Axivow Hook：--managed-by 只接受 %q\n", managedByAxivow)
		return 1
	}

	policy := runtime.DefaultObservePolicy()
	spoolPath := ""
	failClosed := false
	if cfg, err := config.Load(*configPath); err == nil {
		policy = runtime.LoadPolicy(cfg.PolicyCachePath())
		spoolPath = cfg.EventSpoolPath()
		failClosed = cfg.Integrations.Hermes.FailClosed
	} else {
		// 配置不可读时无法确认 fail_closed 设置，保持默认 fail-open。只提示路径
		// 与后果，绝不打印配置内容。
		fmt.Fprintf(os.Stderr, "Axivow Hook：无法读取配置文件 %q，fail-closed 按 fail-open 处理：%v\n", *configPath, err)
	}

	registry := integration.DefaultAdapters()
	agentAdapter, ok := registry.Get(adapter.ProductID(*agentID))
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：未知产品 %q（已知：%v）\n", *agentID, registry.List())
		return 1
	}
	home, _ := os.UserHomeDir()
	instanceID := agentAdapter.InstanceID(home)

	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxHookInput+1))
	if err != nil {
		recordHookGap(agentAdapter, spoolPath, instanceID, *eventName, hookGapReasonReadFailed)
		return hookFailure(os.Stderr, *agentID, failClosed, &integration.FailClosedError{Reason: "读取 Hook 输入失败"})
	}
	if len(data) > maxHookInput {
		// Hermes 会把整个载荷写入 stdin；继续读完剩余字节，避免写入端 BrokenPipe。
		_, _ = io.Copy(io.Discard, os.Stdin)
		recordHookGap(agentAdapter, spoolPath, instanceID, *eventName, hookGapReasonOversize)
		return hookFailure(os.Stderr, *agentID, failClosed, &integration.FailClosedError{Reason: "Hook 输入超过 1 MiB 上限"})
	}

	// Prefer the per-user helper for the synchronous decision. A short timeout
	// keeps the AI client's own budget intact; on failure we fall back to the
	// shared policy cache and record an explicit coverage gap.
	if spoolPath != "" {
		if resp, err := helper.Evaluate(helper.StatePath(spoolPath), agentAdapter.Descriptor().ID, data, 200*time.Millisecond); err == nil {
			_, _ = os.Stdout.Write(resp)
			return 0
		} else {
			helper.RecordUnavailable(spoolPath, string(agentAdapter.Descriptor().ID), agentAdapter.Descriptor().Version, instanceID, err)
		}
	}
	handler, ok := integration.HookHandlerFor(agentAdapter)
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：产品 %q 未提供同步 Hook 处理\n", agentAdapter.Descriptor().ID)
		return 1
	}
	if err := handler.HandleHook(bytes.NewReader(data), os.Stdout, policy, spoolPath, instanceID); err != nil {
		return hookFailure(os.Stderr, *agentID, failClosed, err)
	}
	return 0
}

// recordHookGap 在核心未能把输入交给 adapter（stdin 读取失败或超过上限）时
// 记录覆盖缺口；产品未实现 HookGapRecorder 时保持原有行为。记录写入失败不
// 影响退出码。
func recordHookGap(a integration.Adapter, spoolPath, instanceID, eventName, reason string) {
	if spoolPath == "" {
		return
	}
	recorder, ok := a.(integration.HookGapRecorder)
	if !ok {
		return
	}
	_ = recorder.RecordHookGap(spoolPath, instanceID, eventName, reason)
}

// hookFailure 打印简短错误并返回退出码。stderr 只写简短原因，绝不写载荷或
// 配置内容。
func hookFailure(w io.Writer, agentID string, failClosed bool, err error) int {
	code := hookExitCode(agentID, failClosed, err)
	var failClosedErr *integration.FailClosedError
	if code == 2 && errors.As(err, &failClosedErr) {
		fmt.Fprintln(w, "Axivow Hook：", failClosedErr.Reason)
		return code
	}
	fmt.Fprintln(w, "Axivow Hook：", err)
	return code
}

// hookExitCode 是纯退出码决策：只有 Hermes 且 fail_closed 开启时，
// FailClosedError 才升级为 exit 2（阻断 pre_tool_call）；其他内部错误保持
// exit 1，不把普通故障伪装成阻断。
func hookExitCode(agentID string, failClosed bool, err error) int {
	var failClosedErr *integration.FailClosedError
	if agentID == productHermes && failClosed && errors.As(err, &failClosedErr) {
		return 2
	}
	return 1
}

// runHelperCommand runs the per-user helper: it optionally refreshes product
// integrations, then serves synchronous hook decisions over loopback.
func runHelperCommand(args []string) {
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
	registry := integration.DefaultAdapters()
	home, _ := os.UserHomeDir()
	if *ensure {
		selected, err := selectedAdapters(registry, agents, *all)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Axivow Helper：", err)
			os.Exit(2)
		}
		exe, _ := os.Executable()
		configAbs, _ := filepath.Abs(*configPath)
		stateDir := filepath.Dir(cfg.PolicyCachePath())
		hooks := integration.HookSettings{
			Enabled:        cfg.Integrations.Hermes.Enabled,
			TimeoutSeconds: cfg.Integrations.Hermes.HookTimeoutSeconds,
			FailClosed:     cfg.Integrations.Hermes.FailClosed,
		}
		for _, agentAdapter := range selected {
			paths := agentAdapter.Paths(home, stateDir)
			if err := agentAdapter.Install(integration.InstallOptions{
				Home:             home,
				ExePath:          exe,
				AxivowConfigPath: configAbs,
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
				Hooks:            hooks,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "Axivow Helper：安装 %s 用户集成失败：%v\n", agentAdapter.Descriptor().ID, err)
			}
		}
	}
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
	srv, err := helper.Start(helper.Options{
		Addr:       "127.0.0.1:0",
		Capability: state.Capability,
		PolicyPath: cfg.PolicyCachePath(),
		SpoolPath:  cfg.EventSpoolPath(),
		Home:       home,
		Adapter:    defaultAdapter,
		Adapters:   adapters,
	})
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
	fmt.Printf("Axivow Helper 已启动：%s\n", srv.URL())
	<-ctx.Done()
}

// agentList accepts repeated --agent flags and comma-separated values.
type agentList []string

func (a *agentList) String() string { return strings.Join(*a, ",") }

func (a *agentList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*a = append(*a, part)
		}
	}
	return nil
}

// selectedAdapters resolves --agent/--all. No selector means every known
// product, matching install/uninstall/purge defaults.
func selectedAdapters(registry *integration.Registry, agents agentList, all bool) ([]integration.Adapter, error) {
	if all || len(agents) == 0 {
		out := make([]integration.Adapter, 0, len(registry.List()))
		for _, id := range registry.List() {
			if agentAdapter, ok := registry.Get(id); ok {
				out = append(out, agentAdapter)
			}
		}
		return out, nil
	}
	seen := map[adapter.ProductID]bool{}
	var out []integration.Adapter
	for _, name := range agents {
		id := adapter.ProductID(name)
		if seen[id] {
			continue
		}
		agentAdapter, ok := registry.Get(id)
		if !ok {
			return nil, fmt.Errorf("未知产品 %q（已知：%v）", name, registry.List())
		}
		seen[id] = true
		out = append(out, agentAdapter)
	}
	return out, nil
}

// runManageCommand 安装/卸载各 AI 产品的 Axivow 接入组件（默认全部已知产品）。
func runManageCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	configFlag := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	modsState := fs.String("mods-state", "", "产品状态文件覆盖路径（Claude Code Mods bridge；仅 install 使用）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	exePath, err := filepath.Abs(exe)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(1)
	}
	home, _ := os.UserHomeDir()
	configPath := *configFlag
	if configPath == "" {
		configPath = "configs/agent.yaml"
	}
	configAbs, absErr := filepath.Abs(configPath)
	if absErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", absErr)
		os.Exit(1)
	}
	stateDir := filepath.Join(home, ".axivow")
	var hooks integration.HookSettings
	if cfg, err := config.Load(configPath); err == nil {
		stateDir = filepath.Dir(cfg.PolicyCachePath())
		hooks = integration.HookSettings{
			Enabled:        cfg.Integrations.Hermes.Enabled,
			TimeoutSeconds: cfg.Integrations.Hermes.HookTimeoutSeconds,
			FailClosed:     cfg.Integrations.Hermes.FailClosed,
		}
	} else if cmd == "install" {
		// 配置不可读时无法确认 opt-in；安装按未启用处理，绝不猜测并改写产品配置。
		fmt.Fprintf(os.Stderr, "Axivow：无法读取配置文件 %q，产品 Hook 安装按 integrations 未启用处理：%v\n", configPath, err)
	}
	registry := integration.DefaultAdapters()
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	failures := 0
	for _, agentAdapter := range selected {
		paths := agentAdapter.Paths(home, stateDir)
		if *settings != "" {
			paths.SettingsPath = *settings
		}
		if *modsState != "" {
			paths.ProductStatePath = *modsState
		}
		if cmd == "install" {
			err = agentAdapter.Install(integration.InstallOptions{
				Home:             home,
				ExePath:          exePath,
				AxivowConfigPath: configAbs,
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
				Hooks:            hooks,
			})
		} else {
			err = agentAdapter.Uninstall(integration.UninstallOptions{
				Home:             home,
				ExePath:          exePath,
				AxivowConfigPath: configAbs,
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
			})
		}
		action := map[string]string{"install": "安装到", "uninstall": "从移除"}[cmd]
		if err != nil {
			failures++
			fmt.Fprintf(os.Stderr, "Axivow：%s %s 失败：%v\n", agentAdapter.Descriptor().ID, action, err)
			continue
		}
		if paths.SettingsPath != "" {
			fmt.Printf("已%s %s 集成：%s\n", action, agentAdapter.Descriptor().DisplayName, paths.SettingsPath)
		} else {
			fmt.Printf("已%s %s 集成\n", action, agentAdapter.Descriptor().DisplayName)
		}
	}
	if failures > 0 {
		os.Exit(1)
	}
}

// runEnrollCommand 执行一次性注册：从 stdin 读注册码，换取 Agent Bearer 令牌并保存。
func runEnrollCommand(args []string) {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", "", "身份材料目录（默认使用配置中的 state.identity_dir）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	dir := *identityDir
	if dir == "" {
		dir = cfg.IdentityDirPath()
	}
	code, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：读取注册码失败", err)
		os.Exit(1)
	}
	codeStr := strings.TrimSpace(string(code))
	if codeStr == "" {
		fmt.Fprintln(os.Stderr, "Axivow：请通过 stdin 提供一次性注册码")
		os.Exit(2)
	}
	hostname := platform.Hostname()
	identity, err := enrollment.Run(context.Background(), cfg.Backend.Endpoint, codeStr, version, hostname, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：注册失败：", err)
		os.Exit(1)
	}
	fmt.Printf("注册成功：endpoint_id=%s installation_id=%s\n", identity.EndpointID, identity.InstallationID)
}

// runPurgeCommand performs a complete, Axivow-owned uninstall: Claude Code
// hooks and Mods, the system service, identity material, spool and cache. It
// never touches unrelated user configuration or data.
func runPurgeCommand(args []string) {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	exe, _ := os.Executable()
	home, _ := os.UserHomeDir()
	configAbs, _ := filepath.Abs(*configPath)
	registry := integration.DefaultAdapters()
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", err)
		os.Exit(2)
	}
	stateDir := filepath.Dir(cfg.PolicyCachePath())

	failures := 0
	step := func(name string, err error) {
		if err != nil {
			failures++
			fmt.Printf("  部分失败 %s：%v\n", name, err)
			return
		}
		fmt.Printf("  已清理 %s\n", name)
	}
	fmt.Println("Axivow Agent 卸载：")
	for _, agentAdapter := range selected {
		paths := agentAdapter.Paths(home, stateDir)
		if *settings != "" {
			paths.SettingsPath = *settings
		}
		step(agentAdapter.Descriptor().DisplayName+" 集成", agentAdapter.Uninstall(integration.UninstallOptions{
			Home:             home,
			ExePath:          exe,
			AxivowConfigPath: configAbs,
			SettingsPath:     paths.SettingsPath,
			ProductStatePath: paths.ProductStatePath,
		}))
	}
	step("系统服务", platform.RemoveService())
	step("身份材料", os.RemoveAll(cfg.IdentityDirPath()))
	step("事件队列", os.RemoveAll(filepath.Join(filepath.Dir(cfg.PolicyCachePath()), "queue")))
	step("Mods bridge 状态", os.Remove(filepath.Join(filepath.Dir(cfg.PolicyCachePath()), "mods-bridge.json")))
	step("事件缓冲文件", os.Remove(cfg.EventSpoolPath()))
	step("策略缓存", os.Remove(cfg.PolicyCachePath()))
	step("配置文件", os.Remove(configAbs))
	// Unix 可以先 unlink 正在运行的自有二进制；Windows 由 MSI/卸载器处理。
	if goruntime.GOOS != "windows" {
		step("Agent 二进制", os.Remove(exe))
		if filepath.Dir(exe) == "/opt/axivow" {
			step("安装目录", os.RemoveAll("/opt/axivow"))
		}
	}
	if failures > 0 {
		fmt.Printf("卸载完成，但有 %d 项失败；请按上面提示手工处理。\n", failures)
		os.Exit(1)
	}
	fmt.Println("卸载完成。用户 Skill、MCP、其他插件与项目代码未受影响。")
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.New(logger, version, cfg, *configPath).Run(ctx); err != nil {
		logger.Error("Agent 退出", "error", err)
		os.Exit(1)
	}
}
