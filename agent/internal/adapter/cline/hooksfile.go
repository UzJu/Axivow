// Cline 文件式 Hook 的脚本安装、卸载与完整性校验。
//
// 契约见 docs/architecture/cline-adapter-hooks.md §7：
//   - 目录 + 文件名为注册方式；全局 <Documents>/Cline/Hooks，项目
//     <workspace>/.clinerules/hooks；
//   - Unix 使用无扩展名脚本 + 0755 + #!/bin/sh；Windows 使用 <HookName>.ps1；
//   - 所有权只认第 2 行精确 marker `# axivow-managed-hook: cline/v1`；
//     同名非自有文件绝不覆盖，返回明确冲突；
//   - 卸载只删除 marker 与 manifest 中 sha256 都匹配的文件；
//   - 默认不修改 Cline 的 hooksEnabled；显式开启时原子读改写并记录原值。
package cline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
)

const (
	// managedHookMarker 是脚本所有权标记；必须精确位于第 2 行。
	managedHookMarker = "# axivow-managed-hook: cline/v1"

	manifestSchema = "axivow.cline.integration/v1"
	manifestClient = "vscode-extension"

	// scopeGlobal 安装到 <Documents>/Cline/Hooks；scopeWorkspace 安装到每个
	// workspace 的 .clinerules/hooks。
	scopeGlobal    = "global"
	scopeWorkspace = "workspace"

	// windowsShebang 让 marker 在两个平台都稳定位于第 2 行。PowerShell 把
	// 以 # 开头的行当作注释，因此该行在 Windows 上无副作用。
	windowsShebang = "#!/usr/bin/env pwsh"

	conflictReason          = "同名文件已存在且不是 Axivow 托管脚本（缺少第 2 行所有权标记），未覆盖。若全局目录冲突，可改用 install_scope: workspace 安装到项目的 .clinerules/hooks"
	uninstallConflictReason = "以下文件已被修改或不再由 Axivow 管理，未删除；manifest 已保留以便修复后重试"
)

// 文件权限：脚本在 Unix 需要执行位；Windows 只要求可读。
var (
	unixHookMode    os.FileMode = 0o755
	windowsHookMode os.FileMode = 0o644
	hooksDirMode    os.FileMode = 0o755
	stateFileMode   os.FileMode = 0o600
)

// ConflictError 表示安装/卸载遇到同名非自有文件或哈希不匹配的自有文件。
// 这些文件一律保持原样，调用方必须如实上报。
type ConflictError struct {
	Paths  []string
	Reason string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("Cline Hook 冲突（%s）：%s", e.Reason, strings.Join(e.Paths, ", "))
}

// ManifestEntry 记录一个已安装脚本的期望哈希与权限。
type ManifestEntry struct {
	Event  string `json:"event"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Mode   string `json:"mode"`
}

// Manifest 是 <stateDir>/cline-integration.json 的结构（0600）。
type Manifest struct {
	Schema             string `json:"schema"`
	Client             string `json:"client"`
	ClineVersion       string `json:"cline_version"`
	HooksDir           string `json:"hooks_dir"`
	HooksEnabledBefore bool   `json:"hooks_enabled_before"`
	// HooksEnabledChanged 仅在 Axivow 实际改写 hooksEnabled 时为 true；
	// 卸载只有在该值为 true 时才会恢复原值。
	HooksEnabledChanged bool            `json:"hooks_enabled_changed,omitempty"`
	InstalledAt         time.Time       `json:"installed_at"`
	Entries             []ManifestEntry `json:"entries"`
	// CreatedDirs 记录 Axivow 实际创建的空目录（最深层在前），卸载时只删除这些
	// 目录，且只在仍为空时删除。
	CreatedDirs []string `json:"created_dirs,omitempty"`
}

// InstallOptions 是 InstallHooks 的可选行为。缺省保持只读 hooksEnabled。
type InstallOptions struct {
	// ManageHooksEnabled 允许 Axivow 在 hooksEnabled=false 时原子改为 true。
	ManageHooksEnabled bool
	// TargetDirs 直接指定安装目录（覆盖 scope 解析）。CLI 表面使用
	// ~/.cline/hooks，与扩展使用的 Documents 目录互不相同，可同时安装。
	TargetDirs []string
}

// HooksDir 返回 Cline 全局 Hook 目录 <Documents>/Cline/Hooks。Document 目录
// 无法确定时返回错误，由调用方上报 unknown，绝不猜测。
func HooksDir(home string) (string, error) {
	documents, err := Documents(home)
	if err != nil {
		return "", err
	}
	return filepath.Join(documents, "Cline", "Hooks"), nil
}

// ManifestPath 返回 Cline 集成状态文件路径。
func ManifestPath(stateDir string) string {
	return filepath.Join(stateDir, "cline-integration.json")
}

// hookFileName 返回事件在当前平台的脚本文件名。
func hookFileName(event, goos string) string {
	if goos == "windows" {
		return event + ".ps1"
	}
	return event
}

// HookScript 按当前平台生成一个事件的 Hook 脚本。脚本不含密钥、后端地址或
// 策略文本，只调用 axivow-agent hook。
func HookScript(event, exePath, configPath string) []byte {
	return hookScriptFor(runtime.GOOS, event, exePath, configPath)
}

func hookScriptFor(goos, event, exePath, configPath string) []byte {
	if goos == "windows" {
		return []byte(strings.Join([]string{
			windowsShebang,
			managedHookMarker,
			"# 由 axivow-agent 安装器生成，请勿手工修改；卸载会校验本文件哈希。",
			"$ErrorActionPreference = 'Stop'",
			"& " + hookcmd.PowerShellQuote(exePath) + " hook --config " +
				hookcmd.PowerShellQuote(configPath) + " --agent cline --event " + event,
			"exit $LASTEXITCODE",
		}, "\n") + "\n")
	}
	return []byte(strings.Join([]string{
		"#!/bin/sh",
		managedHookMarker,
		"# 由 axivow-agent 安装器生成，请勿手工修改；卸载会校验本文件哈希。",
		"exec " + hookcmd.ShellQuote(exePath) + " hook --config " +
			hookcmd.ShellQuote(configPath) + " --agent cline --event " + event,
	}, "\n") + "\n")
}

// VerifyManagedHook 报告文件是否由 Axivow 管理：第 2 行必须精确等于 marker。
// 文件不存在返回 (false, nil)；存在但不可读返回错误（无法确认所有权）。
func VerifyManagedHook(path string) (owned bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return hasManagedMarker(data), nil
}

func hasManagedMarker(data []byte) bool {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	return len(lines) >= 2 && lines[1] == managedHookMarker
}

// ReadHooksEnabled 读取 ~/.cline/data/globalState.json 的 hooksEnabled。
// 文件或键缺失都视为 true（Cline 自身的默认值）；文件损坏时 known=false，
// 调用方不得把它当作已启用或已禁用。
func ReadHooksEnabled(home string) (enabled bool, known bool) {
	enabled, known, _ = readHooksEnabled(home)
	return enabled, known
}

func readHooksEnabled(home string) (bool, bool, error) {
	data, err := os.ReadFile(GlobalStatePath(home))
	if errors.Is(err, os.ErrNotExist) {
		return true, true, nil
	}
	if err != nil {
		return false, false, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return true, true, nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return false, false, fmt.Errorf("Cline globalState.json 不是有效 JSON 对象: %w", err)
	}
	raw, ok := root["hooksEnabled"]
	if !ok {
		return true, true, nil
	}
	var enabled bool
	if err := json.Unmarshal(raw, &enabled); err != nil {
		return false, false, fmt.Errorf("Cline globalState.json 的 hooksEnabled 不是布尔值: %w", err)
	}
	return enabled, true, nil
}

// writeHooksEnabled 原子合并 hooksEnabled：保留未知键，损坏的 JSON 直接报错，
// 绝不覆盖。写入先落到同目录临时文件再 rename。
func writeHooksEnabled(home string, enabled bool) error {
	path := GlobalStatePath(home)
	original, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	root := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(original)) > 0 {
		if err := json.Unmarshal(original, &root); err != nil {
			return fmt.Errorf("拒绝改写损坏的 Cline globalState.json: %w", err)
		}
		if root == nil {
			root = map[string]json.RawMessage{}
		}
	}
	value, err := json.Marshal(enabled)
	if err != nil {
		return err
	}
	root["hooksEnabled"] = value
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	mode := stateFileMode
	if exists {
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
	}
	return writeFileAtomic(path, append(data, '\n'), mode)
}

// InstallHooks 安装每个事件一个自有脚本并写 manifest。
//
// 幂等：内容一致的文件不重写；升级（exe/config 变化）时原地替换。
// 任何同名非自有文件都会让整个安装失败且不产生副作用。
func InstallHooks(home, stateDir, exePath, configPath string, events []string, scope string, workspaces []string, opts ...InstallOptions) error {
	if home == "" {
		return errors.New("Cline 安装缺少用户 home")
	}
	if stateDir == "" {
		return errors.New("Cline 安装缺少状态目录")
	}
	if exePath == "" || configPath == "" {
		return errors.New("Cline 安装缺少 exePath 或 configPath")
	}
	var options InstallOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	events, err := normalizeEvents(events)
	if err != nil {
		return err
	}
	dirs := options.TargetDirs
	if len(dirs) > 0 {
		dirs = nil
		for _, dir := range options.TargetDirs {
			if dir == "" || !filepath.IsAbs(dir) {
				return fmt.Errorf("Cline 安装目录必须是绝对路径: %q", dir)
			}
			dirs = append(dirs, dir)
		}
		dirs = dedupeStrings(dirs)
	} else {
		// 显式 TargetDirs 优先：平台无法解析默认目录（例如 Windows 上
		// Documents 尚未创建）时，不应阻断调用方指定的安装目录。
		resolved, err := resolveInstallDirs(home, scope, workspaces)
		if err != nil {
			return err
		}
		dirs = resolved
	}

	// 先读 hooksEnabled：损坏时明确失败，绝不覆盖。
	enabledBefore, _, err := readHooksEnabled(home)
	if err != nil {
		return err
	}

	hooksEnabledPath := GlobalStatePath(home)
	originalState, stateReadErr := os.ReadFile(hooksEnabledPath)
	stateExisted := stateReadErr == nil
	if stateReadErr != nil && !errors.Is(stateReadErr, os.ErrNotExist) {
		return stateReadErr
	}

	// 预检冲突：任何非自有同名文件都阻止整个安装。
	type target struct {
		event   string
		path    string
		content []byte
	}
	targets := make([]target, 0, len(dirs)*len(events))
	var conflicts []string
	for _, dir := range dirs {
		for _, event := range events {
			path := filepath.Join(dir, hookFileName(event, runtime.GOOS))
			owned, err := VerifyManagedHook(path)
			if err != nil {
				return fmt.Errorf("检查 Hook 文件 %q: %w", path, err)
			}
			if !owned {
				if _, statErr := os.Stat(path); statErr == nil {
					conflicts = append(conflicts, path)
					continue
				} else if !errors.Is(statErr, os.ErrNotExist) {
					return fmt.Errorf("检查 Hook 文件 %q: %w", path, statErr)
				}
			}
			targets = append(targets, target{event: event, path: path, content: HookScript(event, exePath, configPath)})
		}
	}
	if len(conflicts) > 0 {
		return &ConflictError{Paths: conflicts, Reason: conflictReason}
	}

	// 从这里开始可能产生副作用；任何失败都尽力回滚。
	createdFiles := make([]string, 0, len(targets))
	hooksEnabledChanged := false
	rollback := func() {
		if hooksEnabledChanged {
			if stateExisted {
				_ = writeFileAtomic(hooksEnabledPath, originalState, stateFileMode)
			} else {
				_ = os.Remove(hooksEnabledPath)
			}
		}
		for _, path := range createdFiles {
			_ = os.Remove(path)
		}
	}

	if options.ManageHooksEnabled && !enabledBefore {
		if err := writeHooksEnabled(home, true); err != nil {
			return err
		}
		hooksEnabledChanged = true
	}

	var createdDirs []string
	for _, dir := range dirs {
		created, err := mkdirAllTracked(dir, hooksDirMode)
		if err != nil {
			rollback()
			return err
		}
		createdDirs = append(createdDirs, created...)
	}
	createdDirs = dedupeStrings(createdDirs)

	mode := unixHookMode
	if runtime.GOOS == "windows" {
		mode = windowsHookMode
	}
	entries := make([]ManifestEntry, 0, len(targets))
	for _, item := range targets {
		existing, readErr := os.ReadFile(item.path)
		existed := readErr == nil
		if !existed && !errors.Is(readErr, os.ErrNotExist) {
			rollback()
			return fmt.Errorf("读取 Hook 文件 %q: %w", item.path, readErr)
		}
		if !existed || !bytes.Equal(existing, item.content) {
			if err := writeFileAtomic(item.path, item.content, mode); err != nil {
				rollback()
				return err
			}
			if !existed {
				createdFiles = append(createdFiles, item.path)
			}
		}
		// 安装后重新读取校验：文件必须存在、marker 精确、内容一致。
		actual, err := os.ReadFile(item.path)
		if err != nil {
			rollback()
			return fmt.Errorf("安装后校验 %q: %w", item.path, err)
		}
		if !hasManagedMarker(actual) || !bytes.Equal(actual, item.content) {
			rollback()
			return fmt.Errorf("安装后校验 %q 失败：文件内容与期望不一致", item.path)
		}
		sum := sha256.Sum256(actual)
		entries = append(entries, ManifestEntry{
			Event:  item.event,
			Path:   item.path,
			SHA256: hex.EncodeToString(sum[:]),
			Mode:   modeString(mode),
		})
	}

	version, _ := DetectVersion(home)
	manifest := Manifest{
		Schema:              manifestSchema,
		Client:              manifestClient,
		ClineVersion:        version,
		HooksDir:            dirs[0],
		HooksEnabledBefore:  enabledBefore,
		HooksEnabledChanged: hooksEnabledChanged,
		InstalledAt:         time.Now().UTC(),
		Entries:             entries,
		CreatedDirs:         createdDirs,
	}
	if err := writeManifest(ManifestPath(stateDir), manifest); err != nil {
		rollback()
		return err
	}
	return nil
}

// UninstallHooks 按 manifest 删除 marker 与哈希都匹配的自有脚本，报告冲突，
// 并在 Axivow 改过 hooksEnabled 且已无自有 Hook 时恢复原值。
func UninstallHooks(home, stateDir string) error {
	if stateDir == "" {
		return errors.New("Cline 卸载缺少状态目录")
	}
	path := ManifestPath(stateDir)
	manifest, err := ReadManifest(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	var conflicts []string
	for _, entry := range manifest.Entries {
		if entry.Path == "" {
			continue
		}
		owned, err := VerifyManagedHook(entry.Path)
		if err != nil {
			return fmt.Errorf("检查 Hook 文件 %q: %w", entry.Path, err)
		}
		if !owned {
			// 已不存在的文件说明上次卸载已删除或用户自行删除，不算冲突。
			if _, statErr := os.Stat(entry.Path); errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			conflicts = append(conflicts, entry.Path)
			continue
		}
		sum, err := fileSHA256(entry.Path)
		if err != nil {
			return err
		}
		if sum != entry.SHA256 {
			conflicts = append(conflicts, entry.Path)
			continue
		}
		if err := os.Remove(entry.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	remainingOwned := false
	for _, entry := range manifest.Entries {
		if owned, err := VerifyManagedHook(entry.Path); err == nil && owned {
			remainingOwned = true
			break
		}
	}

	var errs []error
	if manifest.HooksEnabledChanged && !remainingOwned {
		if err := restoreHooksEnabled(home, manifest.HooksEnabledBefore); err != nil {
			errs = append(errs, err)
		}
	}
	// 只删除 Axivow 创建的目录；非空目录的 Remove 会失败，属预期保留。
	removeCreatedDirs(manifest.CreatedDirs)

	if len(conflicts) > 0 {
		errs = append(errs, &ConflictError{Paths: conflicts, Reason: uninstallConflictReason})
		return errors.Join(errs...)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ReadManifest 读取集成状态文件。
func ReadManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("解析 Cline manifest %q: %w", path, err)
	}
	return manifest, nil
}

func writeManifest(path string, manifest Manifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), stateFileMode)
}

// restoreHooksEnabled 只在当前值仍是 Axivow 写入的 true 时恢复原值，避免覆盖
// 用户或其他工具之后的改动。
func restoreHooksEnabled(home string, before bool) error {
	current, known, err := readHooksEnabled(home)
	if err != nil {
		return err
	}
	if !known {
		return errors.New("无法读取 Cline globalState.json，未恢复 hooksEnabled")
	}
	if current == before || current != true {
		return nil
	}
	return writeHooksEnabled(home, before)
}

func normalizeEvents(events []string) ([]string, error) {
	if len(events) == 0 {
		return ManagedHookEvents(), nil
	}
	seen := make(map[string]bool, len(events))
	out := make([]string, 0, len(events))
	for _, event := range events {
		if !wiredEventSet[event] {
			return nil, fmt.Errorf("不支持安装的 Cline 事件 %q（只支持 4.1.26 已接线的 6 个事件）", event)
		}
		if seen[event] {
			continue
		}
		seen[event] = true
		out = append(out, event)
	}
	return out, nil
}

func resolveInstallDirs(home, scope string, workspaces []string) ([]string, error) {
	switch scope {
	case "", scopeGlobal:
		dir, err := HooksDir(home)
		if err != nil {
			return nil, err
		}
		return []string{dir}, nil
	case scopeWorkspace:
		if len(workspaces) == 0 {
			return nil, errors.New("install_scope=workspace 需要至少一个 workspace_roots")
		}
		seen := make(map[string]bool, len(workspaces))
		dirs := make([]string, 0, len(workspaces))
		for _, workspace := range workspaces {
			if workspace == "" || !filepath.IsAbs(workspace) {
				return nil, fmt.Errorf("workspace root 必须是绝对路径: %q", workspace)
			}
			dir := filepath.Join(workspace, ".clinerules", "hooks")
			if seen[dir] {
				continue
			}
			seen[dir] = true
			dirs = append(dirs, dir)
		}
		return dirs, nil
	default:
		return nil, fmt.Errorf("未知 install_scope %q（只支持 global 或 workspace）", scope)
	}
}

// mkdirAllTracked 创建目录并返回本次实际创建的目录（最深层在前）。
func mkdirAllTracked(dir string, mode os.FileMode) ([]string, error) {
	var missing []string
	for path := dir; ; {
		if _, err := os.Stat(path); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, path)
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
	}
	if err := os.MkdirAll(dir, mode); err != nil {
		return nil, err
	}
	return missing, nil
}

// writeFileAtomic 写同目录临时文件后 rename，失败不会留下半写目标文件。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".axivow-cline-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func modeString(mode os.FileMode) string {
	return fmt.Sprintf("%04o", mode.Perm())
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// removeCreatedDirs 按深度从深到浅删除 Axivow 创建的空目录；非空目录保留。
func removeCreatedDirs(dirs []string) {
	sorted := make([]string, len(dirs))
	copy(sorted, dirs)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.Count(sorted[i], string(os.PathSeparator)) > strings.Count(sorted[j], string(os.PathSeparator))
	})
	for _, dir := range sorted {
		_ = os.Remove(dir)
	}
}
