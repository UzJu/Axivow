// Codex hooks.json 完整性指纹。
//
// 指纹只覆盖命令含 `--managed-by axivow` 的 handler，用户条目不影响结果。
// 安装时把 ExpectedHooksHash 写入 codex-integration.json；后续 VerifyHooks
// 用同一算法比较实际文件，发现命令被改写（modified）或条目丢失（missing/
// foreign）。事件按字典序、handler 按文件顺序参与计算，保证跨平台稳定。
package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// ExpectedHooksHash 返回一次成功安装后 hooks.json 自有命令集合的 SHA-256。
// 非法超时按默认值处理，与 InstallHooks 的规范化结果保持一致。
func ExpectedHooksHash(exePath, configPath string, opts HookTimeouts) string {
	timeouts, err := opts.normalized()
	if err != nil {
		timeouts, _ = HookTimeouts{}.normalized()
	}
	return hashManagedHooks(handlerGroups(desiredHandlers(exePath, configPath, timeouts)))
}

// handlerGroups 把期望 handler 转换为与文件结构一致的组列表，供 hash 复用。
func handlerGroups(handlers map[string]hookHandler) map[string][]json.RawMessage {
	out := make(map[string][]json.RawMessage, len(handlers))
	for event, handler := range handlers {
		group, err := json.Marshal(outputGroup{Hooks: []hookHandler{handler}})
		if err != nil {
			continue
		}
		out[event] = []json.RawMessage{group}
	}
	return out
}

// hashManagedHooks 对所有事件中带 Axivow 标记的 handler 计算稳定指纹。
// 事件按字典序、handler 按文件顺序参与计算；没有任何自有 handler 时返回空串。
func hashManagedHooks(hooks map[string][]json.RawMessage) string {
	events := make([]string, 0, len(hooks))
	for event := range hooks {
		events = append(events, event)
	}
	sort.Strings(events)
	var lines []string
	for _, event := range events {
		handlers, err := managedHandlers(hooks[event])
		if err != nil {
			// VerifyHooks 已先通过 parseHooksDocument 验证顶层结构；组内形状
			// 无法解析时不把它计入自有指纹，使其与期望值不等。
			continue
		}
		for _, raw := range handlers {
			var handler hookHandler
			if err := json.Unmarshal(raw, &handler); err != nil {
				continue
			}
			lines = append(lines, strings.Join([]string{
				event,
				handler.Type,
				handler.Command,
				handler.CommandWindows,
				strconv.Itoa(handler.Timeout),
			}, "\x00"))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}
