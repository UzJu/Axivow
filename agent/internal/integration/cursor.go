package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	Enabled        bool
	Scope          string // both | project | user
	ProjectRoots   []string
	TimeoutSeconds int
	FailClosed     bool
	// StatePath is the Axivow-owned integration marker. HookGate reads the
	// installed product_version from it instead of probing cursor-agent on the
	// synchronous path.
	StatePath string
	// EvidencePath is the hook runtime evidence file in the event spool
	// directory. It is the capability fallback when the state file cannot be
	// updated by the user-level hook process.
	EvidencePath string
}

// DefaultCursorSettings matches config defaults when an adapter is used
// without explicit configuration (tests, offline callers).
func DefaultCursorSettings() CursorSettings {
	return CursorSettings{
		Enabled:        true,
		Scope:          "both",
		TimeoutSeconds: 10,
	}
}

// cursorDetectVersion 是版本探测的注入点：回归测试可以模拟探测失败，而无需
// 依赖宿主机是否存在 Cursor.app。生产路径始终使用 cursor.DetectVersion。
var cursorDetectVersion = cursor.DetectVersion

// Cursor adapts Cursor discovery, hook installation and the synchronous hook
// handler to the generic seam.
type Cursor struct {
	mu       sync.RWMutex
	settings CursorSettings
	outcome  InstallOutcome
}

func NewCursor() *Cursor { return &Cursor{settings: DefaultCursorSettings()} }

// EvidencePathForSpool resolves the hook runtime evidence file that lives next
// to the event spool. Empty spool path yields an empty evidence path.
func EvidencePathForSpool(spoolPath string) string {
	return cursor.EvidencePathFor(spoolPath)
}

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

// LastInstallOutcome reports what the most recent Install actually wrote.
func (c *Cursor) LastInstallOutcome() InstallOutcome {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.outcome
}

func (c *Cursor) setOutcome(outcome InstallOutcome) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.outcome = outcome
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

// Capabilities reads the recorded install state (scope/enabled/version/integrity)
// from the Axivow-owned marker instead of probing cursor-agent on every report.
// hook:runtime falls back to the spool-directory evidence file when the state
// file has no event timestamp.
func (c *Cursor) Capabilities(home string) []adapter.Capability {
	settings := c.Settings()
	return cursor.CapabilitiesFor(home, settings.StatePath, settings.EvidencePath)
}

func (*Cursor) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return cursordiscovery.Discover(ctx, cursordiscovery.Options{Home: home, Workspaces: workspaces})
}

// Paths reports the user-level hooks.json path and the Axivow-owned state file.
// The marker always lives under the user's own ~/.axivow: the hook process
// resolves it from $HOME, and the per-user helper and purge paths write there.
// Deriving it from a custom spool or policy-cache directory makes a freshly
// installed integration look missing and silently skips every hook.
func (*Cursor) Paths(home, _ string) InstallPaths {
	return InstallPaths{
		SettingsPath:     cursor.HooksPath(home),
		ProductStatePath: cursor.IntegrationStatePath(home),
	}
}

// Install checks the enabled flag and the 3.0.0 version gate, then writes the
// user-level file and one file per resolvable project root according to scope.
// When disabled or below the gate no hooks file is written, but the state
// marker keeps the previous user_path/projects so a later Uninstall can still
// remove entries that are already on disk. The outcome distinguishes
// installed/skipped/partial for honest CLI output.
func (c *Cursor) Install(opts InstallOptions) error {
	settings := c.Settings()
	// previousState 内部已按显式诊断处理读取错误。
	previous, _ := c.previousState(opts.ProductStatePath)
	version, versionReason := cursorDetectVersion(opts.Home)

	if !settings.Enabled {
		reason := "disabled in configuration (integrations.cursor.enabled=false)"
		c.setOutcome(InstallOutcome{Status: InstallStatusSkipped, Reason: reason})
		return cursor.WriteIntegrationState(opts.ProductStatePath, skippedState(previous, settings, version, reason))
	}
	if !cursor.VersionAtLeast(version, cursor.MinHooksVersion) {
		reason := fmt.Sprintf("Cursor version is below %s or could not be detected: %s", cursor.MinHooksVersion, versionReason)
		c.setOutcome(InstallOutcome{Status: InstallStatusSkipped, Reason: reason})
		return cursor.WriteIntegrationState(opts.ProductStatePath, skippedState(previous, settings, version, reason))
	}
	if strings.TrimSpace(opts.ExePath) == "" || strings.TrimSpace(opts.AxivowConfigPath) == "" {
		reason := "missing absolute axivow-agent or config path; refusing to write an invalid command"
		c.setOutcome(InstallOutcome{Status: InstallStatusSkipped, Reason: reason})
		return errors.New("Cursor install: " + reason)
	}

	roots := settings.ProjectRoots
	if len(opts.Workspaces) > 0 {
		roots = opts.Workspaces
	}
	resolved := cursor.ResolveProjectRoots(roots)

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
	// both 切到 project 后用户级 Hook 仍然执行。清理失败必须进入安装结果，
	// 不能静默吞掉后仍报告干净的安装。
	var errs []error
	if previous != nil {
		if previous.UserPath != "" && !scopeIncludesUser(settings.Scope) {
			if err := cursor.UninstallHooks(previous.UserPath, previous.CreatedPaths...); err != nil {
				fmt.Fprintf(os.Stderr, "Axivow: failed to remove previous Cursor user hooks %s: %v\n", previous.UserPath, err)
				errs = append(errs, fmt.Errorf("remove %s: %w", previous.UserPath, err))
			}
		}
		for _, project := range previous.Projects {
			if !containsString(resolved, project.Root) {
				if err := cursor.UninstallHooks(project.Path, previous.CreatedPaths...); err != nil {
					fmt.Fprintf(os.Stderr, "Axivow: failed to remove previous Cursor project hooks %s: %v\n", project.Path, err)
					errs = append(errs, fmt.Errorf("remove %s: %w", project.Path, err))
				}
			}
		}
	}

	state := cursor.NewIntegrationState(version)
	state.Scope = settings.Scope
	state.Enabled = true
	state.FailClosed = settings.FailClosed
	state.Skipped = cursor.SkippedRoots(roots)
	if previous != nil {
		// 重复安装时文件已存在，InstallHooksRecording 不会再报告“新建”；沿用上一轮
		// 记录的创建路径，保证之后卸载仍能安全删除本安装器建的空文件/目录。
		state.CreatedPaths = append(state.CreatedPaths, previous.CreatedPaths...)
	}

	var written []string
	if scopeIncludesUser(settings.Scope) {
		created, err := cursor.InstallHooksRecording(userPath, opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeUser))
		if err != nil {
			errs = append(errs, err)
		} else {
			state.UserPath = userPath
			state.CreatedPaths = append(state.CreatedPaths, created...)
			written = append(written, userPath)
		}
	}
	if scopeIncludesProject(settings.Scope) {
		for _, root := range resolved {
			path := cursor.ProjectHooksPath(root)
			tracked := cursor.GitTracked(root)
			created, err := cursor.InstallHooksRecording(path, opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeProject))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", path, err))
				continue
			}
			state.CreatedPaths = append(state.CreatedPaths, created...)
			state.Projects = append(state.Projects, cursor.ProjectState{Root: root, Path: path, GitTracked: tracked})
			state.GitTracked = mergeGitTracked(state.GitTracked, tracked)
			written = append(written, path)
		}
	}
	state.CreatedPaths = dedupeStrings(state.CreatedPaths)
	if scopeIncludesUser(settings.Scope) || scopeIncludesProject(settings.Scope) {
		state.HooksHash = cursor.ExpectedHooksHash(opts.ExePath, opts.AxivowConfigPath, hookOpts(cursor.HookScopeProject))
	}
	if len(errs) > 0 {
		c.setOutcome(InstallOutcome{Status: InstallStatusPartial, Reason: errors.Join(errs...).Error(), Paths: written})
	} else if len(written) == 0 {
		// scope=project 且没有可解析的项目根：没有写入任何文件，不能报告已安装。
		c.setOutcome(InstallOutcome{Status: InstallStatusSkipped, Reason: "no project root to install into"})
	} else {
		c.setOutcome(InstallOutcome{Status: InstallStatusInstalled, Paths: written})
	}
	if err := cursor.WriteIntegrationState(opts.ProductStatePath, state); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// previousState reads the previous marker. A read error is reported explicitly
// and treated as "no history" so one corrupt file cannot block installation.
func (c *Cursor) previousState(path string) (*cursor.IntegrationState, error) {
	previous, err := cursor.ReadIntegrationState(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Axivow: cannot read previous Cursor integration state; treating as no history: %v\n", err)
		return nil, err
	}
	return previous, nil
}

// skippedState keeps the paths recorded by a previous successful install so a
// later Uninstall still removes the hooks that are already on disk. A failed
// version probe must not erase the last known good product_version/hooks_hash:
// only reason and installed_at are refreshed in that case.
func skippedState(previous *cursor.IntegrationState, settings CursorSettings, version, reason string) cursor.IntegrationState {
	state := cursor.NewIntegrationState(version)
	state.Scope = settings.Scope
	state.Enabled = settings.Enabled
	state.FailClosed = settings.FailClosed
	state.Reason = reason
	if previous == nil {
		return state
	}
	state.UserPath = previous.UserPath
	state.Projects = previous.Projects
	state.Skipped = previous.Skipped
	state.GitTracked = previous.GitTracked
	state.HooksHash = previous.HooksHash
	state.CreatedPaths = previous.CreatedPaths
	if version == "" {
		// 探测失败：保留上一轮版本，避免 HookGate 永久拒绝。
		state.ProductVersion = previous.ProductVersion
	}
	return state
}

// Uninstall removes only Axivow-owned hooks entries recorded by Install. When
// the state file is missing it falls back to the user-level path and the
// configured workspace roots, but never deletes files or directories it cannot
// prove this installer created. Project directories that no longer exist are
// skipped with a diagnostic.
func (c *Cursor) Uninstall(opts UninstallOptions) error {
	settings := c.Settings()
	state, stateErr := cursor.ReadIntegrationState(opts.ProductStatePath)
	var paths []string
	var createdPaths []string
	if state != nil {
		createdPaths = state.CreatedPaths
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
			fmt.Fprintf(os.Stderr, "Axivow: skipping Cursor hooks path that no longer exists: %s\n", path)
			continue
		}
		if err := cursor.UninstallHooks(path, createdPaths...); err != nil {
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
func (c *Cursor) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	settings := c.Settings()
	if !settings.Enabled {
		return nil
	}
	return cursor.HandleHookWithOptions(stdin, stdout, policy, spoolPath, instanceID, cursor.RuntimeOptions{
		StatePath:    settings.StatePath,
		EvidencePath: settings.EvidencePath,
	})
}

// HookAllowed implements HookGate. It never probes cursor-agent: the version
// comes from the recorded install state, and a missing state means "not
// installed". Denials record a coverage gap with the CLI event name instead of
// failing silently.
func (c *Cursor) HookAllowed(in HookGateInput) (bool, string) {
	settings := c.Settings()
	code, reason := "", ""
	switch {
	case !settings.Enabled:
		code, reason = "cursor_integration_disabled", "integrations.cursor.enabled=false"
	default:
		state, err := cursor.ReadIntegrationState(settings.StatePath)
		switch {
		case err != nil:
			code, reason = "cursor_state_unreadable", "无法读取 Cursor 安装状态："+err.Error()
		case state == nil:
			code, reason = "cursor_not_installed", "Cursor 集成未安装或状态缺失"
		case !state.Enabled:
			code, reason = "cursor_disabled", "Cursor 集成为禁用状态"
		case !cursor.VersionAtLeast(state.ProductVersion, cursor.MinHooksVersion):
			code = "cursor_version_unsupported"
			reason = fmt.Sprintf("Cursor 安装状态版本 %q 低于 %s", state.ProductVersion, cursor.MinHooksVersion)
		}
	}
	if code == "" {
		return true, ""
	}
	cursor.RecordGateCoverageGap(in.SpoolPath, in.EventName, code, reason, in.InstanceID)
	return false, reason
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
