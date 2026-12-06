package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/userconfig"
	"github.com/UzJu/Axivow/agent/internal/userledger"
)

const (
	gapUserHookMissing      = "user_hook_missing"
	gapUserHookInstall      = "user_hook_install_failed"
	gapUserHelperMissing    = "user_helper_missing"
	gapUserConfigUnreadable = "user_config_unreadable"
)

// runAllUsersInstall is the machine-service entry point: enumerate every real
// user home, provision that user's config, install/repair product Hooks and
// register the per-user helper. A failure for one home is recorded and does not
// stop the remaining homes.
func runAllUsersInstall(cfg *config.Config, selected []integration.Adapter, exePath string, ifDue bool) {
	if cfg == nil {
		fmt.Fprintln(os.Stderr, "Axivow: --all-users 需要可读取的机器配置")
		os.Exit(1)
	}
	if !cfg.Integrations.InstallAllUsers {
		fmt.Fprintln(os.Stderr, "Axivow: integrations.install_all_users=false，跳过全用户安装")
		return
	}
	if !allUsersAllowed() {
		fmt.Fprintln(os.Stderr, "Axivow: --all-users 需要 root / LocalSystem / 管理员权限")
		os.Exit(1)
	}

	now := time.Now().UTC()
	machineStateDir := filepath.Dir(cfg.PolicyCachePath())
	if machineStateDir == "" || machineStateDir == "." {
		machineStateDir = platform.DefaultStateDir()
	}
	ledgerPath := userledger.Path(machineStateDir)
	ledger, loadErr := userledger.Load(ledgerPath)
	if loadErr != nil {
		fmt.Fprintf(os.Stderr, "Axivow: 读取用户集成状态失败，按空状态继续: %v\n", loadErr)
		ledger = &userledger.Ledger{Version: 1, Users: map[string]*userledger.User{}}
	}
	interval := time.Duration(cfg.Integrations.UserRepairInterval()) * time.Second
	if ifDue && !userledger.Due(ledger, interval, now) {
		return
	}

	homes := app.DiscoveryHomes(cfg)
	// Discovery always includes the daemon's own home. When that home belongs to
	// the machine service account (SYSTEM's systemprofile, root), a machine-wide
	// product install can make it look "present", but no interactive helper can
	// run there; never provision it.
	skipHome := ""
	if platform.RunsAsServiceAccount() {
		if own, homeErr := os.UserHomeDir(); homeErr == nil {
			skipHome = own
		}
	}
	failures := 0
	processed := map[string]bool{}
	var productIDs []string
	for _, agentAdapter := range selected {
		perUser, ok := agentAdapter.(integration.PerUserInstaller)
		if !ok || !perUser.InstallPerUser() {
			continue
		}
		productIDs = append(productIDs, string(agentAdapter.Descriptor().ID))
		if reason := skipInstallReason(cfg, agentAdapter); reason != "" {
			continue
		}
		for _, home := range allUsersTargets(agentAdapter, homes, skipHome) {
			userCfg, _, err := userconfig.Ensure(*cfg, home)
			if err != nil {
				failures++
				fmt.Fprintf(os.Stderr, "Axivow: %s 用户配置生成失败 (%s): %v\n", agentAdapter.Descriptor().ID, home, err)
				reportUserGap(cfg, ledger.UserFor(home), agentAdapter, home, gapUserConfigUnreadable, "stage=config", interval, now)
				continue
			}
			processed[home] = true
			if prep, ok := agentAdapter.(integration.HomePreparer); ok {
				if err := prep.PrepareHome(home); err != nil {
					failures++
					fmt.Fprintf(os.Stderr, "Axivow: %s 准备用户目录失败 (%s): %v\n", agentAdapter.Descriptor().ID, home, err)
					reportUserGap(cfg, ledger.UserFor(home), agentAdapter, home, gapUserHookInstall, "stage=prepare", interval, now)
					continue
				}
			}

			targetState := filepath.Join(home, ".axivow")
			paths := adapterPathsFor(agentAdapter, cfg, home, targetState)
			opts := installOptionsFor(agentAdapter, cfg, home, exePath, userCfg, paths)
			opts.HelperStatePath = helper.StatePath(filepath.Join(targetState, "events.jsonl"))

			user := ledger.UserFor(home)
			product := user.ProductFor(string(agentAdapter.Descriptor().ID))
			product.Detected = true
			needs := true
			if checker, ok := agentAdapter.(integration.InstallChecker); ok {
				needs = checker.NeedsInstall(opts)
			}
			if !product.Installed {
				needs = true
			}
			if needs {
				if product.Installed {
					reportUserGap(cfg, user, agentAdapter, home, gapUserHookMissing, "stage=hooks", interval, now)
				}
				fixes, installErr := installAdapterWithOwnership(agentAdapter, opts, paths)
				switch {
				case integration.IsMissingProductError(installErr), integration.IsUnsupportedProductError(installErr):
					product.Detected = false
					product.Installed = false
					product.LastError = installErr.Error()
				case installErr != nil:
					failures++
					product.Installed = false
					product.LastError = installErr.Error()
					user.LastError = installErr.Error()
					fmt.Fprintf(os.Stderr, "Axivow: %s 安装失败 (%s): %v\n", agentAdapter.Descriptor().ID, home, installErr)
					reportUserGap(cfg, user, agentAdapter, home, gapUserHookInstall, "stage=install", interval, now)
				default:
					product.Installed = true
					product.LastError = ""
					product.LastInstallAt = now
					for _, fix := range fixes {
						failures++
						user.LastError = fix.Error()
						fmt.Fprintf(os.Stderr, "Axivow: %s 已安装但属主修复失败 (%s): %v\n", agentAdapter.Descriptor().ID, home, fix)
					}
				}
			} else {
				product.Installed = true
				product.LastError = ""
			}

			res, helperErr := platform.EnsureHelperForUser(home, exePath, userCfg)
			switch {
			case helperErr != nil:
				failures++
				user.LastError = helperErr.Error()
				fmt.Fprintf(os.Stderr, "Axivow: 注册 %s 的 helper 失败: %v\n", home, helperErr)
				reportUserGap(cfg, user, agentAdapter, home, gapUserHelperMissing, "stage=helper", interval, now)
			default:
				// 之前登记过、这次却被重建，说明用户的 helper 注册曾被删除/篡改；
				// 首次安装不是缺口，未登录用户下次登录自会启动。
				if user.HelperInstalled && res.Created {
					reportUserGap(cfg, user, agentAdapter, home, gapUserHelperMissing, "stage=helper_recreated", interval, now)
				}
				user.HelperInstalled = true
			}
			user.LastRepairAt = now
		}
	}

	for home := range processed {
		stateDir := filepath.Join(home, ".axivow")
		if err := app.WriteUserStateMarker(stateDir, productIDs); err != nil {
			fmt.Fprintf(os.Stderr, "Axivow: 写入 %s 的管理标记失败: %v\n", home, err)
			continue
		}
		_ = platform.ChownToHomeOwner(filepath.Join(stateDir, ".axivow-managed.json"), home)
	}
	ledger.LastRunAt = now
	if err := userledger.Save(ledgerPath, ledger); err != nil {
		failures++
		fmt.Fprintf(os.Stderr, "Axivow: 保存用户集成状态失败: %v\n", err)
	}
	if failures > 0 {
		os.Exit(1)
	}
}

// allUsersTargets filters the discovery homes down to homes that can be
// integrated safely: not a symlink or non-directory, not the machine service
// account's own profile (skipHome), and (for adapters that can tell) actually
// holding the product. A real administrator's home is not special-cased:
// presence filtering already keeps accounts that do not use the product
// untouched, and excluding an admin home would leave that admin's helper
// without a replacement after the legacy machine-wide task is removed.
func allUsersTargets(agentAdapter integration.Adapter, homes []string, skipHome string) []string {
	presence, _ := agentAdapter.(integration.PresenceChecker)
	out := make([]string, 0, len(homes))
	for _, home := range homes {
		if home == "" {
			continue
		}
		if skipHome != "" && sameHome(home, skipHome) {
			continue
		}
		info, err := os.Lstat(home)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if presence != nil && !presence.Present(home) {
			continue
		}
		out = append(out, home)
	}
	return out
}

// sameHome compares two home paths by filesystem identity so case differences
// and short/long path spellings on Windows do not defeat the skip.
func sameHome(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// reportUserGap writes one AxivowCoverageGap to the machine spool. Detail is a
// fixed machine-readable stage plus a hashed home scope; raw errors, user names
// and home paths never leave the endpoint in the event.
func reportUserGap(cfg *config.Config, user *userledger.User, agentAdapter integration.Adapter, home, reason, stage string, throttle time.Duration, now time.Time) {
	if user == nil || !user.ShouldReportGap(reason, throttle, now) {
		return
	}
	detail := fmt.Sprintf("product=%s %s scope_hash=%s", agentAdapter.Descriptor().ID, stage, platform.HashPath(home))
	if err := runtime.RecordCoverageGap(
		cfg.EventSpoolPath(),
		string(agentAdapter.Descriptor().ID),
		agentAdapter.Descriptor().Version,
		agentAdapter.InstanceID(home),
		reason,
		detail,
	); err != nil {
		fmt.Fprintf(os.Stderr, "Axivow: 写入用户集成覆盖缺口失败: %v\n", err)
	}
}
