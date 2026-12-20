package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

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
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	dir := *identityDir
	if dir == "" {
		dir = cfg.IdentityDirPath()
	}
	code, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: failed to read the enrollment code:", err)
		os.Exit(1)
	}
	codeStr := strings.TrimSpace(string(code))
	if codeStr == "" {
		fmt.Fprintln(os.Stderr, "Axivow: provide the one-time enrollment code on stdin")
		os.Exit(2)
	}
	hostname := platform.Hostname()
	identity, err := enrollment.Run(context.Background(), cfg.Backend.Endpoint, codeStr, version, hostname, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: enrollment failed:", err)
		os.Exit(1)
	}
	fmt.Printf("Enrollment succeeded: endpoint_id=%s installation_id=%s\n", identity.EndpointID, identity.InstallationID)
}

// runVerifyCommand 用本机保存的 Agent Bearer 令牌调用无副作用的
// GET /api/v1/agent/auth-check。安装脚本在检测到既有身份时先运行本命令，
// 只有控制面明确接受令牌才跳过注册；401 或其他失败返回非零退出码。
func runVerifyCommand(args []string) {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", "", "身份材料目录（默认使用配置中的 state.identity_dir）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	dir := *identityDir
	if dir == "" {
		dir = cfg.IdentityDirPath()
	}
	id, err := enrollment.LoadIdentity(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: failed to read local identity:", err)
		os.Exit(1)
	}
	if err := verifyAgentToken(context.Background(), cfg.Backend.Endpoint, id.AgentToken); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: agent token verification failed:", err)
		os.Exit(1)
	}
	fmt.Println("Agent token is valid.")
}

func verifyAgentToken(ctx context.Context, backendURL, token string) error {
	url := strings.TrimRight(backendURL, "/") + "/api/v1/agent/auth-check"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := enrollment.NewHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return errors.New("control plane rejected the token (401)")
	default:
		return fmt.Errorf("control plane returned HTTP %d", resp.StatusCode)
	}
}

// runPurgeCommand performs a complete, Axivow-owned uninstall. It runs the
// same app.Purge implementation as remote uninstall: stop service → restore
// network → remove helper units and product integrations → delete white-listed
// user files → delete machine state → delete binary. A corrupt or missing
// cleanup configuration uses default paths when it cannot be read.
func runPurgeCommand(args []string) {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径（不可读时按默认路径卸载）")
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	stateDirFlag := fs.String("state-dir", "", "机器级状态目录（配置不可读时用于恢复 DNS/代理/hosts 状态）")
	dryRun := fs.Bool("dry-run", false, "只打印将删除的内容，不实际删除")
	// The download wrapper uses this compatibility marker so older CLIs fail closed.
	fs.Bool("require-password", false, "require the password-capable purge entry point")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if !*dryRun {
		if err := checkLocalUninstall("purge"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	exe, _ := os.Executable()
	configAbs, _ := filepath.Abs(*configPath)
	opts := app.PurgeOptions{ConfigPath: configAbs, ExePath: exe, DryRun: *dryRun}

	registry := integration.DefaultAdapters()
	var cfg *config.Config
	if loaded, err := config.Load(*configPath); err == nil {
		cfg = &loaded
		applyCursorSettings(registry, loaded)
		applyDeepSeekHarnessSettings(registry, loaded)
		opts.StateDir = filepath.Dir(loaded.PolicyCachePath())
		opts.IdentityDir = loaded.IdentityDirPath()
		opts.PolicyCache = loaded.PolicyCachePath()
		opts.EventSpool = loaded.EventSpoolPath()
		opts.Homes = app.DiscoveryHomes(&loaded)
	} else {
		fmt.Fprintf(os.Stderr, "Axivow：配置不可读，使用默认路径卸载：%v\n", err)
	}
	if *stateDirFlag != "" {
		// 显式 --state-dir 优先于配置推导，用于配置损坏时恢复网络状态。
		opts.StateDir = *stateDirFlag
	}
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	if len(opts.Homes) == 0 {
		opts.Homes = platform.DefaultHomes()
	}
	// 产品集成撤销与本地 purge 共用同一循环；每个 home 的失败只影响该用户。
	opts.UninstallAdapters = func(targetHome string) error {
		var errs []error
		applied := false
		stateDir := filepath.Join(targetHome, ".axivow")
		for _, agentAdapter := range selected {
			paths := adapterPathsFor(agentAdapter, cfg, targetHome, stateDir)
			if *settings != "" {
				paths.SettingsPath = *settings
			}
			options := integration.UninstallOptions{
				Home:             targetHome,
				ExePath:          exe,
				AxivowConfigPath: filepath.Join(targetHome, ".axivow", "agent.yaml"),
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
			}
			if cfg != nil {
				options.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
				options.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
			}
			if err := agentAdapter.Uninstall(options); err != nil {
				// 某个产品 CLI 不存在不等于整个 home 卸载失败：其他产品（例如
				// 文件式 Hook）已经清理成功，不能被合并错误掩盖。
				if integration.IsMissingProductError(err) {
					continue
				}
				errs = append(errs, fmt.Errorf("%s: %w", agentAdapter.Descriptor().ID, err))
				continue
			}
			applied = true
		}
		if len(errs) > 0 {
			return errors.Join(errs...)
		}
		if !applied {
			return integration.ErrProductNotInstalled
		}
		return nil
	}
	report := app.Purge(context.Background(), opts)
	report.Print(os.Stdout)
	if report.Failures() > 0 {
		os.Exit(1)
	}
	if report.Deferred() > 0 {
		os.Exit(3)
	}
}
