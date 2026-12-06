package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	qoderdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/qoder"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Qoder adapts one Qoder CLI variant (international qoder or CN qoder-cn).
// Hook installation is incremental: only handlers carrying `--managed-by
// axivow` and the variant's `--agent` value are added or removed. Every user
// home is integrated independently by the caller.
type Qoder struct {
	Variant qoderadapter.Variant
	// configDir 是 integrations.qoder(.qoder_cn).config_dir 的覆盖值。
	configDir string
	mu        sync.RWMutex
	outcome   InstallOutcome
}

func NewQoder() *Qoder   { return &Qoder{Variant: qoderadapter.International} }
func NewQoderCN() *Qoder { return &Qoder{Variant: qoderadapter.CN} }

// Configure applies the deployment's config_dir override for discovery.
func (q *Qoder) Configure(configDir string) {
	q.configDir = strings.TrimSpace(configDir)
}

// ConfigureQoder applies integrations.qoder and integrations.qoder_cn config_dir
// overrides to the registered adapters. Missing adapters are a no-op.
func ConfigureQoder(registry *Registry, qoderConfigDir, qoderCNConfigDir string) {
	if registry == nil {
		return
	}
	if a, ok := registry.Get("qoder"); ok {
		if q, ok := a.(*Qoder); ok {
			q.Configure(qoderConfigDir)
		}
	}
	if a, ok := registry.Get("qoder-cn"); ok {
		if q, ok := a.(*Qoder); ok {
			q.Configure(qoderCNConfigDir)
		}
	}
}

func (q *Qoder) Descriptor() adapter.Descriptor { return qoderadapter.New(q.Variant).Descriptor() }

// InstallPerUser preserves the existing per-home install behavior for both
// Qoder variants.
func (*Qoder) InstallPerUser() bool { return true }

// Present reports whether this user has the variant installed or an existing
// config directory. An explicit config_dir override is treated as present so
// the configured single-directory install still runs.
func (q *Qoder) Present(home string) bool {
	if home == "" {
		return false
	}
	if path, _ := qoderadapter.BinaryPathForHome(home, q.Variant); path != "" {
		return true
	}
	if _, err := os.Stat(qoderadapter.ConfigDir(home, q.configDir, q.Variant)); err == nil {
		return true
	}
	return false
}

func (q *Qoder) InstanceID(home string) string { return qoderadapter.InstanceID(home, q.Variant) }

func (q *Qoder) Capabilities(home string) []adapter.Capability {
	return qoderadapter.Capabilities(home, q.Variant)
}

func (q *Qoder) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return qoderdiscovery.Discover(ctx, qoderdiscovery.Options{
		Home:       home,
		Variant:    q.Variant,
		ConfigDir:  q.configDir,
		Workspaces: workspaces,
	})
}

func (q *Qoder) Paths(home, _ string) InstallPaths {
	configDir := qoderadapter.ConfigDir(home, "", q.Variant)
	return InstallPaths{
		SettingsPath:     qoderadapter.SettingsPath(configDir),
		ProductStatePath: qoderadapter.StatePath(configDir),
	}
}

// Install 先确认产品已安装，再检查 Qoder 的旁路开关，最后写入 Hook 与自有状态。
// 未安装时不创建配置目录、settings.json 或状态文件，并清理旧版本留下的自有文件。
func (q *Qoder) Install(opts InstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = qoderadapter.SettingsPath(qoderadapter.ConfigDir(opts.Home, "", q.Variant))
	}
	configDir := filepath.Dir(settingsPath)
	statePath := opts.ProductStatePath
	if statePath == "" {
		statePath = qoderadapter.StatePath(configDir)
	}
	if installed, _ := qoderInstalled(opts.Home, q.Variant, settingsPath, statePath); !installed {
		// settings.json 或状态文件存在即代表旧版本留下了 Axivow 自有产物；清理
		// 后要在 skip 原因中明确说明，避免看起来像什么都没做。
		hadArtifacts := false
		for _, path := range []string{settingsPath, statePath} {
			if _, err := os.Stat(path); err == nil {
				hadArtifacts = true
				break
			}
		}
		if err := q.removeOwnedArtifacts(settingsPath, statePath); err != nil {
			return fmt.Errorf("remove Axivow hooks for uninstalled %s: %w", q.Variant.ProductID, err)
		}
		reason := fmt.Sprintf("not installed (%s CLI or user settings.json not found)", q.Variant.ProductID)
		if hadArtifacts {
			reason += "; removed Axivow-owned hooks"
		}
		q.setOutcome(InstallOutcome{Status: InstallStatusSkipped, Reason: reason})
		return nil
	}
	bypass := qoderadapter.DetectBypass(configDir, q.Variant)
	switch bypass.State {
	case qoderadapter.BypassEnabled, qoderadapter.BypassHeadlessFastMode:
		// headless fast hook 只影响 headless 会话，仍可安装。
	case qoderadapter.BypassUnknown:
		return fmt.Errorf("cannot confirm whether %s hooks are disabled: %s", q.Variant.ProductID, bypass.Reason)
	default:
		return fmt.Errorf("refusing to install %s hooks: %s", q.Variant.ProductID, bypass.Reason)
	}
	timeouts := qoderadapter.HookTimeouts{Normal: opts.HookTimeoutSeconds}
	if err := qoderadapter.InstallHooks(settingsPath, q.Variant, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		return err
	}
	hash := qoderadapter.ExpectedHooksHash(q.Variant, opts.ExePath, opts.AxivowConfigPath, timeouts)
	if err := qoderadapter.WriteIntegrationState(statePath, qoderadapter.NewIntegrationState(opts.Home, hash, q.Variant)); err != nil {
		return err
	}
	// root 服务跨用户安装时把文件与目录属主交还给该用户，否则 Qoder 无法读取。
	chownToDirOwner(settingsPath, opts.Home)
	chownToDirOwner(statePath, opts.Home)
	if opts.Home != "" && strings.HasPrefix(filepath.Clean(configDir), filepath.Clean(opts.Home)+string(os.PathSeparator)) {
		chownToDirOwner(configDir, opts.Home)
	}
	q.setOutcome(InstallOutcome{Status: InstallStatusInstalled, Paths: []string{settingsPath}})
	return nil
}

// LastInstallOutcome reports what the most recent Install actually wrote.
func (q *Qoder) LastInstallOutcome() InstallOutcome {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return q.outcome
}

func (q *Qoder) setOutcome(outcome InstallOutcome) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.outcome = outcome
}

// qoderInstalled 判断该变体是否已安装。CLI、真实 Hook 事件与用户自有的
// settings.json 都是证据；缺失的文件或只含 Axivow 自有 hook 的文件都不是。
func qoderInstalled(home string, v qoderadapter.Variant, settingsPath, statePath string) (bool, string) {
	if path, _ := qoderadapter.BinaryPathForHome(home, v); path != "" {
		return true, ""
	}
	if qoderadapter.HasHookEventEvidence(statePath) {
		return true, ""
	}
	foreign, reason := qoderadapter.SettingsHasForeignContent(settingsPath, v)
	if foreign || reason != "" {
		// 无法确认归属时保守视为已安装：宁可少清理，也不能删除用户配置。
		return true, reason
	}
	return false, "未发现 " + string(v.ProductID) + " CLI 或用户 settings.json"
}

// removeOwnedArtifacts 只移除 Axivow 自有的 Hook 与状态文件。settings.json
// 本身的归属无法从内容反推（用户的注释与空组与 Axivow 写入不可区分），因此
// 保留原文件；发现层不会把只含 Axivow 自有 hook 的文件当作产品证据。
func (q *Qoder) removeOwnedArtifacts(settingsPath, statePath string) error {
	var errs []error
	// UninstallHooks 加锁时会创建父目录；文件不存在时直接跳过，避免为未安装
	// 的产品留下空的配置目录。
	if _, err := os.Stat(settingsPath); err == nil {
		if err := qoderadapter.UninstallHooks(settingsPath, q.Variant); err != nil {
			errs = append(errs, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if err := qoderadapter.RemoveIntegrationState(statePath); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Uninstall removes Axivow-owned hooks first, then the state file, and deletes
// settings.json only when it holds nothing but Axivow handlers. User entries,
// comments and files with foreign content are never removed.
func (q *Qoder) Uninstall(opts UninstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = qoderadapter.SettingsPath(qoderadapter.ConfigDir(opts.Home, "", q.Variant))
	}
	statePath := opts.ProductStatePath
	if statePath == "" {
		statePath = qoderadapter.StatePath(filepath.Dir(settingsPath))
	}
	return q.removeOwnedArtifacts(settingsPath, statePath)
}

func (q *Qoder) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	if err := qoderadapter.HandleHook(stdin, stdout, policy, spoolPath, instanceID, q.Variant); err != nil {
		return err
	}
	// 收到真实事件后刷新安装状态，供能力上报把 pending_review 提升为 supported。
	if spoolPath != "" {
		home, _ := os.UserHomeDir()
		qoderadapter.MarkHookEvent(qoderadapter.StatePath(qoderadapter.ConfigDir(home, "", q.Variant)))
	}
	return nil
}
