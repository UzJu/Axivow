// Codex hooks.json 的保留式安装、卸载与完整性校验。
//
// 契约见 docs/architecture/codex-adapter-hooks.md §5：
//   - hooks.json 使用 deny_unknown_fields，只允许 description 与 hooks；
//   - Axivow 只增量管理命令含 `--managed-by axivow` 的 command handler；
//   - 用户条目、description 与其他顶层字段原样保留；
//   - 组空删组、事件空删事件，卸载不删除整个文件；
//   - 写入通过 installfile.Update（加锁、备份、原子替换）；
//   - 损坏的 JSON 返回错误且绝不覆盖原文件。
package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

const (
	// managedMarker 是安装时写入的所有权参数：Codex 的 handler schema 禁止
	// 自定义字段，因此所有权只能编码在命令参数里。
	managedMarker = "--managed-by axivow"

	// managedMarkerPattern 精确识别所有权 token，避免把
	// `--managed-by axivow-custom` 误判为 Axivow 条目。允许 `=` 分隔形式
	// （`--managed-by=axivow`），前后必须是命令边界。
	managedMarkerPattern = `(?:^|[\s"'])--managed-by(?:=|\s+)axivow(?:$|[\s"'])`

	defaultHookTimeoutSeconds      = 10
	defaultHookTimeoutShortSeconds = 3
	minHookTimeoutSeconds          = 1
	maxHookTimeoutSeconds          = 120
	maxHookTimeoutShortSeconds     = 3
)

// managedMarkerRE 编译一次，供所有 handler 判定复用。
var managedMarkerRE = regexp.MustCompile(managedMarkerPattern)

// managedEvents 是契约事件目录中的 14 个官方事件。安装顺序即信任状态
// event_key 的枚举顺序。
var managedEvents = []string{
	"SessionStart",
	"SessionEnd",
	"SubagentStart",
	"SubagentStop",
	"PreToolUse",
	"PermissionRequest",
	"PostToolUse",
	"PreCompact",
	"PostCompact",
	"UserPromptSubmit",
	"Stop",
	"Interrupt",
	"PreModelRequest",
	"PostModelRequest",
}

// shortTimeoutEvents 使用 hook_timeout_short_seconds；Codex 对这两个事件
// 自身的超时上限是 3 秒。
var shortTimeoutEvents = map[string]bool{
	"SessionEnd": true,
	"Interrupt":  true,
}

// HookTimeouts 是安装时写入 handler 的超时（秒）。零值使用配置默认值。
type HookTimeouts struct {
	Normal int
	Short  int
}

// normalized 填充默认值并校验范围。超范围配置在写文件前就被拒绝。
func (t HookTimeouts) normalized() (HookTimeouts, error) {
	out := t
	if out.Normal == 0 {
		out.Normal = defaultHookTimeoutSeconds
	}
	if out.Short == 0 {
		out.Short = defaultHookTimeoutShortSeconds
	}
	if out.Normal < minHookTimeoutSeconds || out.Normal > maxHookTimeoutSeconds {
		return HookTimeouts{}, fmt.Errorf("Codex hook 普通超时必须在 %d 到 %d 秒之间，实际 %d", minHookTimeoutSeconds, maxHookTimeoutSeconds, out.Normal)
	}
	if out.Short < minHookTimeoutSeconds || out.Short > maxHookTimeoutShortSeconds {
		return HookTimeouts{}, fmt.Errorf("Codex hook SessionEnd/Interrupt 短超时必须在 %d 到 %d 秒之间，实际 %d", minHookTimeoutSeconds, maxHookTimeoutShortSeconds, out.Short)
	}
	return out, nil
}

// hookHandler 是 Axivow 写入的 command handler。字段顺序即 JSON 输出顺序；
// 只包含 Codex schema 允许的字段。
type hookHandler struct {
	Type           string `json:"type"`
	Command        string `json:"command"`
	CommandWindows string `json:"commandWindows,omitempty"`
	Timeout        int    `json:"timeout"`
}

// outputGroup 是 Axivow 新建的 matcher 组：省略 matcher 表示匹配全部。
type outputGroup struct {
	Hooks []hookHandler `json:"hooks"`
}

// hookCommand 构造 Unix 与 Windows 两种命令。命令参数顺序固定，便于
// 完整性 hash 与升级比较。
func hookCommand(exePath, configPath, event string) (string, string) {
	unixArgs := fmt.Sprintf("hook --config %s --agent codex --event %s %s",
		hookcmd.ShellQuote(configPath), event, managedMarker)
	windowsArgs := fmt.Sprintf("hook --config %s --agent codex --event %s %s",
		hookcmd.WindowsQuote(configPath), event, managedMarker)
	return hookcmd.ShellQuote(exePath) + " " + unixArgs,
		hookcmd.WindowsQuote(exePath) + " " + windowsArgs
}

// desiredHandlers 返回每个受管事件的期望 handler。
func desiredHandlers(exePath, configPath string, timeouts HookTimeouts) map[string]hookHandler {
	out := make(map[string]hookHandler, len(managedEvents))
	for _, event := range managedEvents {
		command, commandWindows := hookCommand(exePath, configPath, event)
		timeout := timeouts.Normal
		if shortTimeoutEvents[event] {
			timeout = timeouts.Short
		}
		out[event] = hookHandler{
			Type:           "command",
			Command:        command,
			CommandWindows: commandWindows,
			Timeout:        timeout,
		}
	}
	return out
}

// InstallHooks 在 path 中增量安装带 Axivow 标记的 handler。
//
// 幂等：已存在且内容一致的 handler 不触发写入；升级（exe/config/超时变化）
// 时在原位置替换，旧的自有条目会被移除，用户条目与 description 保持不变。
// JSON 损坏时返回错误，原文件不变。成功后清理本次写入产生的自有备份，
// 不在 Codex 配置目录留下 `.axivow.*.bak`。
func InstallHooks(path, exePath, configPath string, opts HookTimeouts) error {
	timeouts, err := opts.normalized()
	if err != nil {
		return err
	}
	desired := desiredHandlers(exePath, configPath, timeouts)
	if err := installfile.Update(path, func(original []byte) ([]byte, error) {
		doc, err := parseHooksDocument(original)
		if err != nil {
			return nil, err
		}
		return applyDesiredHandlers(doc, desired)
	}); err != nil {
		return err
	}
	installfile.RemoveOwnedBackups(path)
	return nil
}

// applyDesiredHandlers 把 desired 中的每个事件合并进文档，返回新的文件内容；
// 没有变化时返回 (nil, nil)。用户条目、description 与其他顶层字段保持不变。
func applyDesiredHandlers(doc *hooksDocument, desired map[string]hookHandler) ([]byte, error) {
	changed := false
	for _, event := range managedEvents {
		want := desired[event]
		if eventUpToDate(doc.hooks[event], want) {
			continue
		}
		groups, err := withManagedHandler(doc.hooks[event], want)
		if err != nil {
			return nil, err
		}
		doc.hooks[event] = groups
		changed = true
	}
	if !changed {
		return nil, nil
	}
	return doc.marshal()
}

// UninstallHooks 只移除命令含 Axivow 标记的 handler；组空删组、事件空删事件，
// 保留 description、用户条目与其他顶层字段。文件不存在时不做任何事。
func UninstallHooks(path string) error {
	if err := installfile.UpdateIfExists(path, func(original []byte) ([]byte, error) {
		if len(bytes.TrimSpace(original)) == 0 {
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
	// 卸载必须清理本安装器创建的备份，避免在 ~/.codex 留下残留。
	installfile.RemoveOwnedBackups(path)
	return nil
}

// VerifyHooks 比较 hooks.json 中 Axivow 自有命令的指纹与 expectedHash。
// 返回 "ok"、"missing"、"modified" 或 "foreign"；文件存在但无法解析时返回
// error，调用方必须按 unknown 处理，不能当作 ok。
func VerifyHooks(path, expectedHash string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "missing", nil
	}
	doc, err := parseHooksDocument(data)
	if err != nil {
		return "", err
	}
	actual := hashManagedHooks(doc.hooks)
	if actual == "" {
		return "foreign", nil
	}
	if expectedHash != "" && actual == expectedHash {
		return "ok", nil
	}
	return "modified", nil
}

// ExpectedHooksHash 与 VerifyHooks 的指纹计算见 integrity.go。

// hooksDocument 是保留式解析结果：顶层字段与 hooks 事件表都保存原始消息。
type hooksDocument struct {
	top   map[string]json.RawMessage
	hooks map[string][]json.RawMessage
}

func parseHooksDocument(data []byte) (*hooksDocument, error) {
	doc := &hooksDocument{
		top:   map[string]json.RawMessage{},
		hooks: map[string][]json.RawMessage{},
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return doc, nil
	}
	if err := json.Unmarshal(data, &doc.top); err != nil {
		return nil, fmt.Errorf("Codex hooks.json 不是有效的 JSON 对象: %w", err)
	}
	if doc.top == nil {
		return nil, errors.New("Codex hooks.json 顶层必须是 JSON 对象")
	}
	raw, ok := doc.top["hooks"]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return doc, nil
	}
	if err := json.Unmarshal(raw, &doc.hooks); err != nil {
		return nil, fmt.Errorf("Codex hooks.json 的 hooks 字段无效: %w", err)
	}
	if doc.hooks == nil {
		doc.hooks = map[string][]json.RawMessage{}
	}
	return doc, nil
}

func (d *hooksDocument) marshal() ([]byte, error) {
	hooksRaw, err := json.Marshal(d.hooks)
	if err != nil {
		return nil, err
	}
	d.top["hooks"] = hooksRaw
	data, err := json.MarshalIndent(d.top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// parsedGroup 是 hook 组的结构化视图；keys 保留全部原始字段。
type parsedGroup struct {
	keys     map[string]json.RawMessage
	handlers []json.RawMessage
	// hasHooks 表示组中存在数组形状的 hooks 字段，可以安全改写。
	hasHooks bool
}

func parseGroup(raw json.RawMessage) (parsedGroup, error) {
	var group parsedGroup
	if err := json.Unmarshal(raw, &group.keys); err != nil {
		return parsedGroup{}, fmt.Errorf("Codex hooks.json 的 hook 组不是 JSON 对象: %w", err)
	}
	if group.keys == nil {
		return parsedGroup{}, errors.New("Codex hooks.json 的 hook 组必须是 JSON 对象")
	}
	hooksRaw, ok := group.keys["hooks"]
	if !ok || string(bytes.TrimSpace(hooksRaw)) == "null" {
		return group, nil
	}
	if err := json.Unmarshal(hooksRaw, &group.handlers); err != nil {
		return parsedGroup{}, fmt.Errorf("Codex hooks.json 的 hook 组 hooks 字段无效: %w", err)
	}
	group.hasHooks = true
	return group, nil
}

// remarshalGroup 只替换 hooks 数组，保留组内其他原始字段。
func remarshalGroup(group parsedGroup, handlers []json.RawMessage) (json.RawMessage, error) {
	if handlers == nil {
		handlers = []json.RawMessage{}
	}
	hooksRaw, err := json.Marshal(handlers)
	if err != nil {
		return nil, err
	}
	group.keys["hooks"] = hooksRaw
	data, err := json.Marshal(group.keys)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// isManagedHandler 只按命令中的精确 `--managed-by axivow` token 判定所有权。
func isManagedHandler(raw json.RawMessage) bool {
	var handler struct {
		Command        string `json:"command"`
		CommandWindows string `json:"commandWindows"`
	}
	if err := json.Unmarshal(raw, &handler); err != nil {
		return false
	}
	return managedMarkerRE.MatchString(handler.Command) ||
		managedMarkerRE.MatchString(handler.CommandWindows)
}

// managedHandlers 返回事件中所有自有 handler（文件顺序）。
func managedHandlers(groups []json.RawMessage) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for _, rawGroup := range groups {
		group, err := parseGroup(rawGroup)
		if err != nil {
			return nil, err
		}
		for _, handler := range group.handlers {
			if isManagedHandler(handler) {
				out = append(out, handler)
			}
		}
	}
	return out, nil
}

// eventUpToDate 报告事件是否恰好有一个内容一致的自有 handler。
func eventUpToDate(groups []json.RawMessage, want hookHandler) bool {
	handlers, err := managedHandlers(groups)
	if err != nil || len(handlers) != 1 {
		return false
	}
	var got hookHandler
	if err := json.Unmarshal(handlers[0], &got); err != nil {
		return false
	}
	return got == want
}

// withManagedHandler 移除事件中的旧自有 handler，并在第一个旧条目位置插入
// 新的 matcher 组；没有旧条目时追加到事件末尾。
func withManagedHandler(groups []json.RawMessage, want hookHandler) ([]json.RawMessage, error) {
	newRaw, err := json.Marshal(outputGroup{Hooks: []hookHandler{want}})
	if err != nil {
		return nil, err
	}
	out := make([]json.RawMessage, 0, len(groups)+1)
	inserted := false
	for _, rawGroup := range groups {
		group, err := parseGroup(rawGroup)
		if err != nil {
			return nil, err
		}
		if !group.hasHooks {
			out = append(out, rawGroup)
			continue
		}
		kept := make([]json.RawMessage, 0, len(group.handlers))
		hadManaged := false
		for _, handler := range group.handlers {
			if isManagedHandler(handler) {
				hadManaged = true
				continue
			}
			kept = append(kept, handler)
		}
		if hadManaged && !inserted {
			out = append(out, newRaw)
			inserted = true
		}
		if hadManaged && len(kept) == 0 {
			continue
		}
		if len(kept) == len(group.handlers) {
			out = append(out, rawGroup)
			continue
		}
		updated, err := remarshalGroup(group, kept)
		if err != nil {
			return nil, err
		}
		out = append(out, updated)
	}
	if !inserted {
		out = append(out, newRaw)
	}
	return out, nil
}

// removeManagedHandlers 移除事件中的所有自有 handler；组空删组。
func removeManagedHandlers(groups []json.RawMessage) ([]json.RawMessage, bool, error) {
	out := make([]json.RawMessage, 0, len(groups))
	removed := false
	for _, rawGroup := range groups {
		group, err := parseGroup(rawGroup)
		if err != nil {
			return nil, false, err
		}
		if !group.hasHooks {
			out = append(out, rawGroup)
			continue
		}
		kept := make([]json.RawMessage, 0, len(group.handlers))
		hadManaged := false
		for _, handler := range group.handlers {
			if isManagedHandler(handler) {
				hadManaged = true
				continue
			}
			kept = append(kept, handler)
		}
		if !hadManaged {
			out = append(out, rawGroup)
			continue
		}
		removed = true
		if len(kept) == 0 {
			continue
		}
		updated, err := remarshalGroup(group, kept)
		if err != nil {
			return nil, false, err
		}
		out = append(out, updated)
	}
	return out, removed, nil
}
