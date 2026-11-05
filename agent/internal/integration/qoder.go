package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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

// Install checks Qoder's bypass switches first, then installs hooks.json-like
// entries into settings.json, and only records Axivow state after both
// succeeded.
func (q *Qoder) Install(opts InstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = qoderadapter.SettingsPath(qoderadapter.ConfigDir(opts.Home, "", q.Variant))
	}
	configDir := filepath.Dir(settingsPath)
	bypass := qoderadapter.DetectBypass(configDir, q.Variant)
	switch bypass.State {
	case qoderadapter.BypassEnabled, qoderadapter.BypassHeadlessFastMode:
		// headless fast hook 只影响 headless 会话，仍可安装。
	case qoderadapter.BypassUnknown:
		return fmt.Errorf("无法确认 %s 的 hooks 是否被禁用：%s", q.Variant.ProductID, bypass.Reason)
	default:
		return fmt.Errorf("拒绝安装 %s hooks：%s", q.Variant.ProductID, bypass.Reason)
	}
	timeouts := qoderadapter.HookTimeouts{Normal: opts.HookTimeoutSeconds}
	if err := qoderadapter.InstallHooks(settingsPath, q.Variant, opts.ExePath, opts.AxivowConfigPath, timeouts); err != nil {
		return err
	}
	statePath := opts.ProductStatePath
	if statePath == "" {
		statePath = qoderadapter.StatePath(configDir)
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
	return nil
}

// Uninstall removes Axivow-owned hooks first, then the state file. It never
// deletes settings.json or unrelated user entries.
func (q *Qoder) Uninstall(opts UninstallOptions) error {
	settingsPath := opts.SettingsPath
	if settingsPath == "" {
		settingsPath = qoderadapter.SettingsPath(qoderadapter.ConfigDir(opts.Home, "", q.Variant))
	}
	statePath := opts.ProductStatePath
	if statePath == "" {
		statePath = qoderadapter.StatePath(filepath.Dir(settingsPath))
	}
	var errs []error
	if err := qoderadapter.UninstallHooks(settingsPath, q.Variant); err != nil {
		errs = append(errs, err)
	}
	if err := qoderadapter.RemoveIntegrationState(statePath); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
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
