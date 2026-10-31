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
	"github.com/UzJu/Axivow/agent/internal/adapter/cursor"
	cursordiscovery "github.com/UzJu/Axivow/agent/internal/discovery/cursor"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// CursorSettings mirrors the Agent YAML integrations.cursor block. It is kept
// out of InstallOptions so product settings never leak into the generic seam.
type CursorSettings struct {
	Enabled                 bool
	Scope                   string // both | project | user
	ProjectRoots            []string
	TimeoutSeconds          int
	FailClosed              bool
	RedactAllowUpdatedInput bool
}

// DefaultCursorSettings matches config defaults when an adapter is used
// without explicit configuration (tests, offline callers).
func DefaultCursorSettings() CursorSettings {
	return CursorSettings{
		Enabled:                 true,
		Scope:                   "both",
		TimeoutSeconds:          10,
		RedactAllowUpdatedInput: true,
	}
}

// Cursor adapts Cursor discovery, hook installation and the synchronous hook
// handler to the generic seam.
type Cursor struct {
	mu       sync.RWMutex
	settings CursorSettings
}

func NewCursor() *Cursor { return &Cursor{settings: DefaultCursorSettings()} }

// Configure replaces the adapter settings. Callers must do this before
// Install/HandleHook; HookHandler and HookGate read the value concurrently.
func (c *Cursor) Configure(settings CursorSettings) {
	if strings.TrimSpace(settings.Scope) == "" {
		settings.Scope = "both"
	}
	if settings.TimeoutSeconds <= 0 {
		settings.TimeoutSeconds = 10
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings = settings
}

// Settings returns a copy of the current configuration.
func (c *Cursor) Settings() CursorSettings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.settings
}

// ConfigureCursor applies settings to the registered Cursor adapter when
// present. The core calls it after loading config; a missing adapter is a no-op.
func ConfigureCursor(registry *Registry, settings CursorSettings) {
	if registry == nil {
		return
	}
	agentAdapter, ok := registry.Get("cursor")
	if !ok {
		return
	}
	if c, ok := agentAdapter.(*Cursor); ok {
		c.Configure(settings)
	}
}

func (*Cursor) Descriptor() adapter.Descriptor { return cursor.New().Descriptor() }

func (*Cursor) InstanceID(home string) string { return cursor.CursorInstanceID(home) }

func (*Cursor) Capabilities(home string) []adapter.Capability { return cursor.Capabilities(home) }

func (*Cursor) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return cursordiscovery.Discover(ctx, cursordiscovery.Options{Home: home, Workspaces: workspaces})
}

// Paths reports the user-level hooks.json path and the Axivow-owned state file.
func (*Cursor) Paths(home, axivowStateDir string) InstallPaths {
	return InstallPaths{
		SettingsPath:     cursor.HooksPath(home),
		ProductStatePath: filepath.Join(axivowStateDir, "cursor-integration.json"),
	}
}

// Install checks the enabled flag and the 3.0.0 version gate, then writes the
// user-level file and one file per resolvable project root according to scope.
// When disabled or below the gate no hooks file is written; the Axivow state
// marker still records the decision for capability reporting.
func (c *Cursor) Install(opts InstallOptions) error {
	settings := c.Settings()
	version, versionReason := cursor.DetectVersion(opts.Home)
	state := cursor.NewIntegrationState(version)
	state.Scope = settings.Scope
	state.Enabled = settings.Enabled
	state.FailClosed = settings.FailClosed

	if !settings.Enabled {
		state.Reason = "integrations.cursor.enabled=false，未安装任何 hooks"
		return cursor.WriteIntegrationState(opts.ProductStatePath, state)
	}
	if !cursor.VersionAtLeast(version, cursor.MinHooksVersion) {
		state.Reason = fmt.Sprintf("Cursor 版本低于 %s 或无法探测：%s", cursor.MinHooksVersion, versionReason)
		return cursor.WriteIntegrationState(opts.ProductStatePath, state)
	}
	if strings.TrimSpace(opts.ExePath) == "" || strings.TrimSpace(opts.AxivowConfigPath) == "" {
		return errors.New("Cursor 安装缺少 axivow-agent 绝对路径或配置文件路径，拒绝写入无效命令")
	}

	roots := settings.ProjectRoots
	if len(opts.Workspaces) > 0 {
		roots = opts.Workspaces
	}
	resolved := cursor.ResolveProjectRoots(roots)
	state.Skipped = cursor.SkippedRoots(roots)

	hookOpts := func(scope cursor.HookScope) cursor.HookOptions {
		return cursor.HookOptions{
			TimeoutSeconds: settings.TimeoutSeconds,
			FailClosed:     settings.FailClosed,
			Scope:          scope,
		}
	}
	userPath := opts.SettingsPath
	if userPath == "" {
		userPath = cursor.HooksPath(opts.Home)
	}

	// 上一次安装记录的文件在本轮不再属于 scope 时必须清理，避免 scope 从
	// both 切到 project 后用户级 Hook 仍然执行。
	previous, _ := cursor.ReadIntegrationState(opts.ProductStatePath)
	if previous != nil {
		if previous.UserPath != "" && !scopeIncludesUser(settings.Scope) {
			_ = cursor.UninstallHooks(previous.UserPath)
		}
		for _, project := range previous.Projects {
			if !containsString(resolved, project.Root) {
				_ = cursor.UninstallHooks(project.Path)
			}
		}
	}

	var errs []error
	if scopeIncludesUser(settings.Scope) {
		if err := cursor.InstallHooks(userPath, opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeUser)); err != nil {
			errs = append(errs, err)
		} else {
			state.UserPath = userPath
		}
	}
	if scopeIncludesProject(settings.Scope) {
		for _, root := range resolved {
			path := cursor.ProjectHooksPath(root)
			tracked := cursor.GitTracked(root)
			if err := cursor.InstallHooks(path, opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeProject)); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", path, err))
				continue
			}
			state.Projects = append(state.Projects, cursor.ProjectState{Root: root, Path: path, GitTracked: tracked})
			state.GitTracked = mergeGitTracked(state.GitTracked, tracked)
		}
	}
	if scopeIncludesUser(settings.Scope) || scopeIncludesProject(settings.Scope) {
		state.HooksHash = cursor.ExpectedHooksHash(opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeProject))
	}
	if err := cursor.WriteIntegrationState(opts.ProductStatePath, state); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Uninstall removes only Axivow-owned hooks entries recorded by Install. When
// the state file is missing it falls back to the user-level path and the
// configured workspace roots. Project directories that no longer exist are
// skipped with a diagnostic.
func (c *Cursor) Uninstall(opts UninstallOptions) error {
	settings := c.Settings()
	state, stateErr := cursor.ReadIntegrationState(opts.ProductStatePath)
	var paths []string
	if state != nil {
		if state.UserPath != "" {
			paths = append(paths, state.UserPath)
		} else if scopeIncludesUser(state.Scope) {
			paths = append(paths, cursor.HooksPath(opts.Home))
		}
		for _, project := range state.Projects {
			paths = append(paths, project.Path)
		}
	} else {
		// 状态缺失时按配置尽力清理；无法证明的路径不会被删除。
		paths = append(paths, cursor.HooksPath(opts.Home))
		roots := settings.ProjectRoots
		if len(opts.Workspaces) > 0 {
			roots = opts.Workspaces
		}
		for _, root := range cursor.ResolveProjectRoots(roots) {
			paths = append(paths, cursor.ProjectHooksPath(root))
		}
	}

	var errs []error
	for _, path := range dedupeStrings(paths) {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "Axivow：跳过已不存在的 Cursor hooks 路径 %s\n", path)
			continue
		}
		if err := cursor.UninstallHooks(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	if err := cursor.RemoveIntegrationState(opts.ProductStatePath); err != nil {
		errs = append(errs, err)
	}
	if stateErr != nil {
		errs = append(errs, stateErr)
	}
	return errors.Join(errs...)
}

// HandleHook delegates to the Cursor adapter. A disabled integration writes no
// decision; the process exits 0 so a stale hook entry cannot block the IDE.
func (c *Cursor) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error {
	settings := c.Settings()
	if !settings.Enabled {
		return nil
	}
	return cursor.HandleHookWithOptions(stdin, stdout, policy, spoolPath, instanceID, cursor.RuntimeOptions{
		RedactAllowUpdatedInput: settings.RedactAllowUpdatedInput,
	})
}

// HookAllowed implements HookGate: disabled integrations and unsupported
// client versions exit 0 without reading the payload or writing a decision.
func (c *Cursor) HookAllowed(home string) (bool, string) {
	settings := c.Settings()
	if !settings.Enabled {
		return false, "integrations.cursor.enabled=false"
	}
	version, reason := cursor.DetectVersion(home)
	if !cursor.VersionAtLeast(version, cursor.MinHooksVersion) {
		if reason == "" {
			reason = "未探测到 Cursor 版本"
		}
		return false, fmt.Sprintf("Cursor 版本低于 %s：%s", cursor.MinHooksVersion, reason)
	}
	return true, ""
}

func scopeIncludesUser(scope string) bool    { return scope != "project" }
func scopeIncludesProject(scope string) bool { return scope != "user" }

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func dedupeStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// mergeGitTracked keeps the strongest repository signal for the state summary.
func mergeGitTracked(current, next string) string {
	if current == "" {
		return next
	}
	rank := map[string]int{
		cursor.GitTrackedUnknown: 0,
		cursor.GitTrackedNo:      1,
		cursor.GitTrackedYes:     2,
	}
	if rank[next] > rank[current] {
		return next
	}
	return current
}
