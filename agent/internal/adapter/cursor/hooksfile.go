// Cursor 用户级/项目级 hooks.json 的安装、卸载与完整性检查。
//
// 所有权只通过命令参数 `--managed-by axivow` 识别：hooks.json 不写自定义元数据。
// 合并是保留式的——未知顶层字段、用户条目和其他事件原样写回，Axivow 只增量管理
// 自有条目；写入通过 installfile.Update 加锁、备份并原子替换。
package cursor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

const (
	// ManagedByMarker 是写入命令的所有权标记，main.go 接受并忽略该参数。
	ManagedByMarker = "--managed-by axivow"
	// MinHooksVersion 是 Axivow 安装 Cursor hooks 的最低客户端版本。
	MinHooksVersion = "3.0.0"
	// hooksSchemaVersion 是 hooks.json 顶层 version 的唯一取值。
	hooksSchemaVersion = 1
	// defaultHookTimeout 是 HookOptions 未指定 timeout 时的兜底值（秒）。
	defaultHookTimeout = 10
)

// HookScope 是单个 hooks.json 的安装层级。
type HookScope string

const (
	HookScopeProject HookScope = "project"
	HookScopeUser    HookScope = "user"
)

// HookOptions 是写入单个 hooks.json 的条目参数。Scope 只用于校验调用方意图，
// 用户级与项目级文件共用同一实现。
type HookOptions struct {
	TimeoutSeconds int
	FailClosed     bool
	Scope          HookScope
}

// ProjectHooksPath 返回项目根下的 Cursor hooks.json 路径。
func ProjectHooksPath(root string) string {
	return filepath.Join(root, ".cursor", "hooks.json")
}

// managedHookEvents 是 Axivow 注册的 21 个官方 Cursor 事件。
var managedHookEvents = []string{
	eventSessionStart, eventSessionEnd, eventPreToolUse, eventPostToolUse,
	eventPostToolUseFailure, eventSubagentStart, eventSubagentStop,
	eventBeforeShellExecution, eventAfterShellExecution,
	eventBeforeMCPExecution, eventAfterMCPExecution, eventBeforeReadFile,
	eventAfterFileEdit, eventBeforeSubmitPrompt, eventPreCompact, eventStop,
	eventAfterAgentResponse, eventAfterAgentThought, eventBeforeTabFileRead,
	eventAfterTabFileEdit, eventWorkspaceOpen,
}

// ManagedEvents 返回 Axivow 注册的事件名副本。
func ManagedEvents() []string {
	return append([]string(nil), managedHookEvents...)
}

// hookEntry 是 Axivow 自有条目的完整结构：只写 command、timeout、failClosed，
// 不写 matcher 或任何自定义字段。
type hookEntry struct {
	Command    string `json:"command"`
	Timeout    int    `json:"timeout"`
	FailClosed bool   `json:"failClosed"`
}

// hookCommand 构造带所有权标记的 Hook 命令。Windows 使用 PowerShell 语法，
// hooks.json 没有单独的 commandWindows 字段。
func hookCommand(exePath, configPath, event string) string {
	return hookCommandForGOOS(runtime.GOOS, exePath, configPath, event)
}

func hookCommandForGOOS(goos, exePath, configPath, event string) string {
	if goos == "windows" {
		return "& " + hookcmd.PowerShellQuote(exePath) +
			" hook --config " + hookcmd.PowerShellQuote(configPath) +
			" --agent cursor --event " + event + " --managed-by axivow"
	}
	return hookcmd.ShellQuote(exePath) +
		" hook --config " + hookcmd.ShellQuote(configPath) +
		" --agent cursor --event " + event + " --managed-by axivow"
}

// isAxivowHookEntry 只按稳定标记识别自有条目，与可执行文件路径无关。
func isAxivowHookEntry(entry hookEntry) bool {
	return isAxivowHookCommand(entry.Command)
}

func isAxivowHookCommand(command string) bool {
	return strings.Contains(command, ManagedByMarker) && strings.Contains(command, " hook ")
}

// InstallHooks 把 21 个受管事件合并进 path。文件不存在时新建；已存在时保留
// 用户条目、未知字段和 version。损坏 JSON 或不受支持的 version 返回错误且
// 不触碰原文件。
func InstallHooks(path, exePath, configPath string, opts HookOptions) error {
	_, err := InstallHooksRecording(path, exePath, configPath, opts)
	return err
}

// InstallHooksRecording 与 InstallHooks 相同，并返回本次调用新建的路径
// （hooks.json 文件及其 .cursor 目录），供集成状态记录与卸载时安全清理。
func InstallHooksRecording(path, exePath, configPath string, opts HookOptions) ([]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("Cursor hooks.json 路径不能为空")
	}
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(configPath) == "" {
		return nil, errors.New("Cursor Hook 命令缺少可执行文件或配置路径，拒绝写入无效命令")
	}
	switch opts.Scope {
	case "", HookScopeProject, HookScopeUser:
	default:
		return nil, fmt.Errorf("未知 Cursor Hook 安装层级 %q", opts.Scope)
	}
	timeout := opts.TimeoutSeconds
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}
	fileExisted := pathExists(path)
	dirExisted := pathExists(filepath.Dir(path))
	err := installfile.Update(path, func(original []byte) ([]byte, error) {
		root, hooks, err := parseHooksDocument(original)
		if err != nil {
			return nil, err
		}
		changed := false
		for _, event := range managedHookEvents {
			want := hookEntry{
				Command:    hookCommand(exePath, configPath, event),
				Timeout:    timeout,
				FailClosed: opts.FailClosed,
			}
			updated, eventChanged, err := mergeManagedEntry(hooks[event], want)
			if err != nil {
				return nil, err
			}
			if eventChanged {
				changed = true
			}
			hooks[event] = updated
		}
		if !changed {
			return nil, nil
		}
		return marshalHooksDocument(root, hooks)
	})
	if err != nil {
		return nil, err
	}
	created := make([]string, 0, 2)
	if !fileExisted {
		created = append(created, path)
	}
	if !dirExisted {
		created = append(created, filepath.Dir(path))
	}
	return created, nil
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// UninstallHooks 删除所有带所有权标记的条目，保留用户条目与其他事件。createdPaths
// 是安装时记录的本安装器新建路径：只有这些路径上“仅剩 version”的文件与变空的
// 目录才会被删除，用户预存的 hooks.json 与 .cursor 目录一律保留。
func UninstallHooks(path string, createdPaths ...string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	removed := false
	err := installfile.Update(path, func(original []byte) ([]byte, error) {
		if original == nil {
			return nil, nil
		}
		root, hooks, err := parseHooksDocument(original)
		if err != nil {
			return nil, err
		}
		changed := false
		for event, entries := range hooks {
			kept := make([]json.RawMessage, 0, len(entries))
			for _, raw := range entries {
				if isOwnedRawEntry(raw) {
					changed = true
					continue
				}
				kept = append(kept, raw)
			}
			if len(kept) == 0 {
				delete(hooks, event)
			} else {
				hooks[event] = kept
			}
		}
		if !changed {
			return nil, nil
		}
		removed = true
		return marshalHooksDocument(root, hooks)
	})
	if err != nil {
		return err
	}
	installfile.RemoveOwnedBackups(path)
	if !removed {
		return nil
	}
	removeFileIfOnlyVersion(path, ownedPathSet(createdPaths))
	return nil
}

func ownedPathSet(paths []string) map[string]bool {
	owned := make(map[string]bool, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		owned[filepath.Clean(path)] = true
	}
	return owned
}

// parseHooksDocument 解析顶层对象与 hooks 映射。BOM 被剥离；version 必须为 1。
// 缺失 version 时只有“仅含 hooks”的文件会被补成 1，含其他顶层字段则拒绝，
// 避免猜错 schema 后覆盖用户配置。
func parseHooksDocument(data []byte) (map[string]json.RawMessage, map[string][]json.RawMessage, error) {
	root := map[string]json.RawMessage{}
	hooks := map[string][]json.RawMessage{}
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, utf8BOM))) == 0 {
		root["version"] = json.RawMessage(strconv.Itoa(hooksSchemaVersion))
		return root, hooks, nil
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, nil, fmt.Errorf("Cursor hooks.json 不是合法 JSON: %w", err)
	}
	if root == nil {
		root = map[string]json.RawMessage{}
	}
	if raw, ok := root["version"]; ok {
		var version int
		if err := json.Unmarshal(raw, &version); err != nil || version != hooksSchemaVersion {
			return nil, nil, fmt.Errorf("Cursor hooks.json 的 version 必须为 %d，实际 %s", hooksSchemaVersion, string(raw))
		}
	} else {
		for key := range root {
			if key != "hooks" {
				return nil, nil, fmt.Errorf("Cursor hooks.json 缺少 version 且含未知顶层字段 %q，拒绝覆盖", key)
			}
		}
		root["version"] = json.RawMessage(strconv.Itoa(hooksSchemaVersion))
	}
	if raw, ok := root["hooks"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return nil, nil, fmt.Errorf("Cursor hooks.json 的 hooks 字段不是对象: %w", err)
		}
	}
	if hooks == nil {
		hooks = map[string][]json.RawMessage{}
	}
	return root, hooks, nil
}

func marshalHooksDocument(root map[string]json.RawMessage, hooks map[string][]json.RawMessage) ([]byte, error) {
	if len(hooks) == 0 {
		delete(root, "hooks")
	} else {
		encoded, err := json.Marshal(hooks)
		if err != nil {
			return nil, err
		}
		root["hooks"] = encoded
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// mergeManagedEntry 让事件的自有条目恰好一个：已存在的原地更新，重复的删除，
// 缺失的追加；其他条目逐字节保留。
func mergeManagedEntry(entries []json.RawMessage, want hookEntry) ([]json.RawMessage, bool, error) {
	desired, err := json.Marshal(want)
	if err != nil {
		return nil, false, err
	}
	out := make([]json.RawMessage, 0, len(entries)+1)
	changed := false
	replaced := false
	for _, raw := range entries {
		entry, ok := parseHookEntry(raw)
		if !ok || !isAxivowHookEntry(entry) {
			out = append(out, raw)
			continue
		}
		if !replaced {
			replaced = true
			if entryMatchesWant(raw, want) {
				out = append(out, raw)
			} else {
				out = append(out, desired)
				changed = true
			}
			continue
		}
		changed = true // 删除重复的自有条目
	}
	if !replaced {
		out = append(out, desired)
		changed = true
	}
	return out, changed, nil
}

// entryMatchesWant 要求自有条目的字段与期望完全一致；多出的字段（例如旧版本
// 写入的 matcher）会在升级时被规范化为只含三个字段。
func entryMatchesWant(raw json.RawMessage, want hookEntry) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 3 {
		return false
	}
	var got hookEntry
	if err := json.Unmarshal(raw, &got); err != nil {
		return false
	}
	return got == want
}

func parseHookEntry(raw json.RawMessage) (hookEntry, bool) {
	var entry hookEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return hookEntry{}, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return hookEntry{}, false
	}
	var command string
	if err := json.Unmarshal(fields["command"], &command); err != nil {
		return hookEntry{}, false
	}
	entry.Command = command
	return entry, true
}

func isOwnedRawEntry(raw json.RawMessage) bool {
	entry, ok := parseHookEntry(raw)
	return ok && isAxivowHookEntry(entry)
}

// removeFileIfOnlyVersion 删除卸载后只剩 version 的 hooks.json，并在 .cursor
// 目录因此变空时删除该目录。只有安装时记录为“本安装器新建”的路径才会被删除：
// 用户预存的仅 version 文件即使不再包含自有条目也保留。目录非空时 os.Remove
// 失败是预期情况。
func removeFileIfOnlyVersion(path string, owned map[string]bool) {
	if !owned[filepath.Clean(path)] {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil || len(root) != 1 {
		return
	}
	if _, ok := root["version"]; !ok {
		return
	}
	if err := os.Remove(path); err != nil {
		return
	}
	dir := filepath.Dir(path)
	if owned[filepath.Clean(dir)] {
		_ = os.Remove(dir)
	}
}
