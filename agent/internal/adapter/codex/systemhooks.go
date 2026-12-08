// Codex 系统托管 hooks 安装（Linux/macOS）。
//
// Codex 0.174 会把 /etc/codex/hooks.json 标记为 source=system、isManaged=true、
// trustStatus=managed，不进入用户审核队列，`codex exec` 无头场景也能执行。
// 系统 hooks 与用户 hooks 默认叠加，因此 scope 必须互斥：scope=system 时只写
// 系统文件，scope=user 时只写 $CODEX_HOME/hooks.json。
//
// 文件约定见 docs/architecture/codex-adapter-hooks.md §11：
//   - 命令指向 Agent 可执行文件同目录的 axivow-codex-hook 包装器；包装器按
//     调用者 $HOME 解析用户配置，系统文件里不写死任何用户路径；
//   - 只增量管理命令含 `--managed-by axivow` 的 handler，保留管理员条目、
//     description 与其他顶层字段；
//   - 写入前拒绝符号链接、非 root 所有的系统文件与组/其他可写目录；
//   - 写入通过 installfile.Update（加锁、备份、原子替换），之后强制
//     0644 root:root；
//   - 状态记录写入 /var/lib/axivow/codex-system-integration.json（0600）。
package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

const (
	// systemCodexDir 与 systemHooksFile 是 Codex 在 Linux/macOS 上的系统
	// hooks 位置。
	systemCodexDir  = "/etc/codex"
	systemHooksFile = systemCodexDir + "/hooks.json"
	// systemStateDir/systemStatePath 是 Axivow 自己的系统安装记录；不写任何
	// 用户目录。
	systemStateDir  = "/var/lib/axivow"
	systemStatePath = systemStateDir + "/codex-system-integration.json"
	// systemWrapperName 是安装到 Agent 可执行文件同目录的包装器文件名。
	systemWrapperName = "axivow-codex-hook"
)

// SystemHooksSupported 报告当前 OS 是否支持系统托管 hooks。Windows 的 Codex
// 系统 hooks 位于 %ProgramData%，Axivow 尚未实现，必须明确返回不支持而不是
// 静默成功。
func SystemHooksSupported() error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("%w: Codex 系统托管 hooks 不支持 Windows（Codex 的系统 hooks 位于 ProgramData，Axivow 尚未实现该安装路径）", adapter.ErrProductUnsupported)
	}
	return nil
}

// SystemHooksPath 返回当前 OS 的系统 hooks.json 路径。
func SystemHooksPath() (string, error) {
	if err := SystemHooksSupported(); err != nil {
		return "", err
	}
	return systemHooksFile, nil
}

// SystemIntegrationStatePath 返回系统安装记录文件路径。
func SystemIntegrationStatePath() string { return systemStatePath }

// SystemHooksOptions 是系统 hooks 安装/卸载的可注入参数。生产入口必须使用
// DefaultSystemHooksOptions 并保持 EnforceOwnership=true；测试使用临时目录。
type SystemHooksOptions struct {
	HooksPath        string
	WrapperPath      string
	StatePath        string
	ExePath          string
	Timeouts         HookTimeouts
	EnforceOwnership bool
}

// DefaultSystemHooksOptions 解析生产路径：/etc/codex/hooks.json、Agent 可执行
// 文件同目录的包装器与 /var/lib/axivow 状态文件。
func DefaultSystemHooksOptions(exePath string) (SystemHooksOptions, error) {
	if err := SystemHooksSupported(); err != nil {
		return SystemHooksOptions{}, err
	}
	absExe, err := filepath.Abs(exePath)
	if err != nil {
		return SystemHooksOptions{}, fmt.Errorf("解析 axivow-agent 路径 %q: %w", exePath, err)
	}
	return SystemHooksOptions{
		HooksPath:        systemHooksFile,
		WrapperPath:      filepath.Join(filepath.Dir(absExe), systemWrapperName),
		StatePath:        systemStatePath,
		ExePath:          absExe,
		EnforceOwnership: true,
	}, nil
}

// SystemIntegrationState 是 root 写入的系统 hooks 安装记录。它只保存
// Axivow 自有证据，不是 Codex 的 trusted_hash。
type SystemIntegrationState struct {
	Product          string    `json:"product"`
	AdapterVersion   string    `json:"adapter_version"`
	Scope            string    `json:"scope"`
	HooksPath        string    `json:"hooks_path"`
	WrapperPath      string    `json:"wrapper_path"`
	ExePath          string    `json:"exe_path"`
	HooksHash        string    `json:"hooks_hash"`
	CreatedHooksFile bool      `json:"created_hooks_file"`
	InstalledAt      time.Time `json:"installed_at"`
}

// ReadSystemIntegrationState 读取系统安装记录。调用方必须把错误当作“无法确认
// 安装状态”，不能当作已安装。
func ReadSystemIntegrationState(path string) (SystemIntegrationState, error) {
	var state SystemIntegrationState
	data, err := os.ReadFile(path)
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return SystemIntegrationState{}, fmt.Errorf("解析 Codex 系统集成状态 %q: %w", path, err)
	}
	return state, nil
}

// desiredSystemHandlers 返回每个受管事件的系统 handler。命令只引用包装器，
// 不写 commandWindows（Windows 不支持系统托管安装）。
func desiredSystemHandlers(wrapperPath string, timeouts HookTimeouts) map[string]hookHandler {
	out := make(map[string]hookHandler, len(managedEvents))
	quoted := hookcmd.ShellQuote(wrapperPath)
	for _, event := range managedEvents {
		timeout := timeouts.Normal
		if shortTimeoutEvents[event] {
			timeout = timeouts.Short
		}
		out[event] = hookHandler{
			Type:    "command",
			Command: quoted + " " + event + " " + managedMarker,
			Timeout: timeout,
		}
	}
	return out
}

// ExpectedSystemHooksHash 返回系统 hooks 自有命令集合的稳定指纹。
func ExpectedSystemHooksHash(wrapperPath string, opts HookTimeouts) string {
	timeouts, err := opts.normalized()
	if err != nil {
		timeouts, _ = HookTimeouts{}.normalized()
	}
	return hashManagedHooks(handlerGroups(desiredSystemHandlers(wrapperPath, timeouts)))
}

// systemWrapperScript 生成包装器脚本。约束：
//   - 使用绝对路径调用 Agent，不依赖 PATH；
//   - HOME 为空或 $HOME/.axivow/agent.yaml 不存在时读取并丢弃 stdin 后 exit 0
//     （fail-open，不能让 Codex 因 Axivow 未配置而报错）；
//   - $1 只接受 12 个官方事件名，其他值同样 fail-open；
//   - 所有变量加引号，不展开未定义变量。
func systemWrapperScript(exePath string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("# Axivow Codex system hook wrapper. Managed by `axivow-agent system-install`; do not edit.\n")
	b.WriteString("set -u\n")
	b.WriteString("axivow_consume_stdin() {\n")
	b.WriteString("  while IFS= read -r axivow_line; do :; done\n")
	b.WriteString("  exit 0\n")
	b.WriteString("}\n")
	b.WriteString("event=${1-}\n")
	b.WriteString("case \"$event\" in\n")
	for _, event := range managedEvents {
		b.WriteString("  " + event + ") ;;\n")
	}
	b.WriteString("  *) axivow_consume_stdin ;;\n")
	b.WriteString("esac\n")
	b.WriteString("home=${HOME-}\n")
	b.WriteString("[ -n \"$home\" ] || axivow_consume_stdin\n")
	b.WriteString("config=\"$home/.axivow/agent.yaml\"\n")
	b.WriteString("[ -f \"$config\" ] || axivow_consume_stdin\n")
	b.WriteString("exec " + hookcmd.ShellQuote(exePath) + " hook --config \"$config\" --agent codex --event \"$event\" --managed-by axivow\n")
	return b.String()
}

// InstallSystemHooks 安装/修复系统 hooks、包装器与状态记录。幂等：内容一致
// 时不重写 hooks.json；升级时只替换自有条目。
func InstallSystemHooks(opts SystemHooksOptions) (SystemIntegrationState, error) {
	if err := SystemHooksSupported(); err != nil {
		return SystemIntegrationState{}, err
	}
	if err := opts.validate(); err != nil {
		return SystemIntegrationState{}, err
	}
	timeouts, err := opts.Timeouts.normalized()
	if err != nil {
		return SystemIntegrationState{}, err
	}
	if err := ensureSystemCodexDir(filepath.Dir(opts.HooksPath), opts.EnforceOwnership); err != nil {
		return SystemIntegrationState{}, err
	}
	if err := checkWrapperDirectory(filepath.Dir(opts.WrapperPath), opts.EnforceOwnership); err != nil {
		return SystemIntegrationState{}, err
	}
	created, err := checkSystemHooksTarget(opts.HooksPath, opts.EnforceOwnership)
	if err != nil {
		return SystemIntegrationState{}, err
	}
	if err := writeSystemWrapper(opts.WrapperPath, systemWrapperScript(opts.ExePath), opts.EnforceOwnership); err != nil {
		return SystemIntegrationState{}, err
	}
	desired := desiredSystemHandlers(opts.WrapperPath, timeouts)
	if err := installfile.Update(opts.HooksPath, func(original []byte) ([]byte, error) {
		doc, err := parseHooksDocument(original)
		if err != nil {
			return nil, err
		}
		return applyDesiredHandlers(doc, desired)
	}); err != nil {
		return SystemIntegrationState{}, err
	}
	installfile.RemoveOwnedBackups(opts.HooksPath)
	if err := secureSystemHooksFile(opts.HooksPath, opts.EnforceOwnership); err != nil {
		return SystemIntegrationState{}, err
	}
	state := SystemIntegrationState{
		Product:          productID,
		AdapterVersion:   adapterVersion,
		Scope:            ScopeSystem,
		HooksPath:        opts.HooksPath,
		WrapperPath:      opts.WrapperPath,
		ExePath:          opts.ExePath,
		HooksHash:        ExpectedSystemHooksHash(opts.WrapperPath, timeouts),
		CreatedHooksFile: created,
		InstalledAt:      time.Now().UTC(),
	}
	if err := writeSystemState(opts.StatePath, state, opts.EnforceOwnership); err != nil {
		return SystemIntegrationState{}, err
	}
	return state, nil
}

// UninstallSystemHooks 只移除带 Axivow 标记的系统条目与 Axivow 自有包装器/
// 状态文件；保留管理员条目与 /etc/codex 目录。仅当 hooks.json 由 Axivow 创建
// 且只剩空 hooks 时才删除该文件。
func UninstallSystemHooks(opts SystemHooksOptions) error {
	if err := SystemHooksSupported(); err != nil {
		return err
	}
	if err := opts.validate(); err != nil {
		return err
	}
	state, stateErr := ReadSystemIntegrationState(opts.StatePath)
	created := stateErr == nil && state.CreatedHooksFile
	if _, err := os.Lstat(opts.HooksPath); err == nil {
		if _, err := checkSystemHooksTarget(opts.HooksPath, opts.EnforceOwnership); err != nil {
			return err
		}
		if err := installfile.Update(opts.HooksPath, func(original []byte) ([]byte, error) {
			if len(strings.TrimSpace(string(original))) == 0 {
				return nil, nil
			}
			doc, err := parseHooksDocument(original)
			if err != nil {
				return nil, err
			}
			changed := false
			for event, groups := range doc.hooks {
				updated, removed, err := removeManagedHandlers(groups)
				if err != nil {
					return nil, err
				}
				if !removed {
					continue
				}
				changed = true
				if len(updated) == 0 {
					delete(doc.hooks, event)
				} else {
					doc.hooks[event] = updated
				}
			}
			if !changed {
				return nil, nil
			}
			return doc.marshal()
		}); err != nil {
			return err
		}
		installfile.RemoveOwnedBackups(opts.HooksPath)
		if created {
			if empty, err := systemHooksDocumentEmpty(opts.HooksPath); err == nil && empty {
				if err := os.Remove(opts.HooksPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := os.Lstat(opts.WrapperPath); err == nil {
		if info.IsDir() {
			return fmt.Errorf("Codex 系统 hook 包装器路径是目录，拒绝删除：%s", opts.WrapperPath)
		}
		if info.Mode()&os.ModeSymlink == 0 && opts.EnforceOwnership && !systemFileOwnerIsRoot(info) {
			return fmt.Errorf("Codex 系统 hook 包装器不是 root 所有，拒绝删除：%s", opts.WrapperPath)
		}
		if err := os.Remove(opts.WrapperPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(opts.StatePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SystemHooksManaged 报告 hooks.json 是否含至少一个 Axivow 标记 handler。
// 文件不存在返回 (false, nil)；存在但无法解析返回错误。
func SystemHooksManaged(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	doc, err := parseHooksDocument(data)
	if err != nil {
		return false, err
	}
	for _, groups := range doc.hooks {
		handlers, err := managedHandlers(groups)
		if err != nil {
			return false, err
		}
		if len(handlers) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (o SystemHooksOptions) validate() error {
	if strings.TrimSpace(o.ExePath) == "" {
		return errors.New("Codex 系统 hooks：axivow-agent 路径不能为空")
	}
	for name, path := range map[string]string{
		"hooks.json": o.HooksPath,
		"包装器":        o.WrapperPath,
		"状态文件":       o.StatePath,
	} {
		if path == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("Codex 系统 hooks：%s 路径必须是绝对路径，实际 %q", name, path)
		}
	}
	return nil
}

// ensureSystemCodexDir 校验已有 /etc/codex 目录，不存在时创建 0755。
func ensureSystemCodexDir(dir string, enforce bool) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建 Codex 系统配置目录 %s: %w", dir, err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			return fmt.Errorf("设置 Codex 系统配置目录权限 %s: %w", dir, err)
		}
		if enforce {
			if err := systemChownRoot(dir); err != nil {
				return fmt.Errorf("设置 Codex 系统配置目录属主 %s: %w", dir, err)
			}
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查 Codex 系统配置目录 %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Codex 系统配置目录是符号链接，拒绝安装：%s", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("Codex 系统配置路径不是目录：%s", dir)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("Codex 系统配置目录对组或其他用户可写，拒绝安装：%s", dir)
	}
	if enforce && !systemFileOwnerIsRoot(info) {
		return fmt.Errorf("Codex 系统配置目录不是 root 所有，拒绝安装：%s", dir)
	}
	return nil
}

// checkWrapperDirectory 校验 Agent 安装目录；不创建它。
func checkWrapperDirectory(dir string, enforce bool) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("检查 Axivow 安装目录 %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Axivow 安装目录是符号链接，拒绝写入系统 hook 包装器：%s", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("Axivow 安装目录不是目录：%s", dir)
	}
	if enforce && !systemFileOwnerIsRoot(info) {
		return fmt.Errorf("Axivow 安装目录不是 root 所有，拒绝写入系统 hook 包装器：%s", dir)
	}
	return nil
}

// checkSystemHooksTarget 校验已有 hooks.json；返回文件是否由本次调用新建
// （即调用前不存在）。符号链接、非常规文件与非 root 属主一律拒绝。
func checkSystemHooksTarget(path string, enforce bool) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("检查 Codex 系统 hooks 文件 %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("Codex 系统 hooks 文件是符号链接，拒绝安装：%s", path)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("Codex 系统 hooks 文件不是常规文件：%s", path)
	}
	if enforce && !systemFileOwnerIsRoot(info) {
		return false, fmt.Errorf("Codex 系统 hooks 文件不是 root 所有，拒绝安装：%s", path)
	}
	return false, nil
}

func secureSystemHooksFile(path string, enforce bool) error {
	if err := os.Chmod(path, 0o644); err != nil {
		return fmt.Errorf("设置 Codex 系统 hooks 文件权限 %s: %w", path, err)
	}
	if enforce {
		if err := systemChownRoot(path); err != nil {
			return fmt.Errorf("设置 Codex 系统 hooks 文件属主 %s: %w", path, err)
		}
	}
	return nil
}

func writeSystemWrapper(path, content string, enforce bool) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("Codex 系统 hook 包装器是符号链接，拒绝写入：%s", path)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("Codex 系统 hook 包装器不是常规文件：%s", path)
		}
		if enforce && !systemFileOwnerIsRoot(info) {
			return fmt.Errorf("Codex 系统 hook 包装器不是 root 所有，拒绝写入：%s", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".axivow-codex-hook-*")
	if err != nil {
		return fmt.Errorf("创建 Codex 系统 hook 包装器临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if enforce {
		if err := systemChownRoot(tmpName); err != nil {
			return fmt.Errorf("设置 Codex 系统 hook 包装器属主: %w", err)
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("安装 Codex 系统 hook 包装器 %s: %w", path, err)
	}
	return nil
}

func writeSystemState(path string, state SystemIntegrationState, enforce bool) error {
	if err := writeJSONState(path, state); err != nil {
		return fmt.Errorf("写入 Codex 系统集成状态 %s: %w", path, err)
	}
	if enforce {
		if err := systemChownRoot(path); err != nil {
			return fmt.Errorf("设置 Codex 系统集成状态属主 %s: %w", path, err)
		}
	}
	return nil
}

// SystemHooksInstalled 只读报告当前 OS 的系统 hooks 文件是否含 Axivow 标记。
// 用户级安装据此跳过，避免系统与用户 hooks 叠加执行两次。无法确认时不宣称
// 已安装。
func SystemHooksInstalled() bool {
	path, err := SystemHooksPath()
	if err != nil {
		return false
	}
	managed, err := SystemHooksManaged(path)
	return err == nil && managed
}

// systemHooksDocumentEmpty 报告文件是否只剩空 hooks 顶层字段；无法解析时
// 返回 false，绝不误删。
func systemHooksDocumentEmpty(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	doc, err := parseHooksDocument(data)
	if err != nil {
		return false, err
	}
	if len(doc.hooks) != 0 {
		return false, nil
	}
	if len(doc.top) == 0 {
		return true, nil
	}
	_, ok := doc.top["hooks"]
	return ok && len(doc.top) == 1, nil
}
