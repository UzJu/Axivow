// Codex 信任状态读取：只读 $CODEX_HOME/config.toml 的 [hooks.state]。
//
// state key 是 "<HooksPath>:<event_key>:<group_index>:<handler_index>"。组/处理器
// 索引必须来自 hooks.json 的实际结构：用户在同一个事件里已有 matcher 组时，
// Axivow 的组不是索引 0。Axivow 只读取信任，不写 trusted_hash，也不自动执行
// /hooks 信任。

package codex

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// evaluateTrust 读取 config.toml [hooks.state]，要求 12 个事件都有非空
// trusted_hash 且 enabled 不为 false，并且 hooks.json 当前定义仍与安装指纹一致。
// state key 中的组/处理器索引必须来自 hooks.json 的实际位置，不能假定为 0:0。
func evaluateTrust(home string, integrity capabilityResult) capabilityResult {
	positions, err := managedHandlerPositions(home)
	if err != nil {
		return capabilityResult{adapter.CapabilityUnknown, "无法读取 hooks.json 定位 Axivow handler，无法确认 hook 信任状态：" + err.Error()}
	}
	entries, err := readHooksState(home)
	if err != nil {
		return capabilityResult{adapter.CapabilityUnknown, "无法读取 Codex config.toml，无法确认 hook 信任状态：" + err.Error()}
	}
	untrusted, disabled := 0, 0
	for _, event := range managedEvents {
		position, ok := positions[event]
		if !ok {
			untrusted++
			continue
		}
		entry, ok := entries[HooksPath(home)+":"+eventStateKey(event)+":"+position]
		switch {
		case !ok || entry.trustedHash == "":
			untrusted++
		case entry.hasEnabled && !entry.enabled:
			disabled++
		}
	}
	if untrusted > 0 {
		return capabilityResult{adapter.CapabilityUnsupported, fmt.Sprintf(
			"untrusted：12 个事件中有 %d 个未在 config.toml [hooks.state] 记录非空 trusted_hash", untrusted)}
	}
	if disabled > 0 {
		return capabilityResult{adapter.CapabilityUnsupported, fmt.Sprintf(
			"untrusted：%d 个事件的 [hooks.state] enabled=false，Codex 不会执行这些 hook", disabled)}
	}
	switch integrity.State {
	case adapter.CapabilitySupported:
		return capabilityResult{State: adapter.CapabilitySupported}
	case adapter.CapabilityUnknown:
		return capabilityResult{adapter.CapabilityUnknown, "无法确认 hooks.json 当前定义与信任时一致：" + integrity.Reason}
	default:
		return capabilityResult{adapter.CapabilityUnsupported, "modified：hooks 定义在信任后发生变化：" + integrity.Reason}
	}
}

// managedHandlerPositions 返回每个事件中 Axivow handler 的真实
// "<group_index>:<handler_index>"，用于拼出 Codex [hooks.state] 的 key。用户
// 在同事件已有 matcher 组时，Axivow 组不是索引 0，因此索引必须来自 hooks.json
// 实际内容。安装器每个事件只维护一个自有 handler；被手工改写出现多个时取首个。
func managedHandlerPositions(home string) (map[string]string, error) {
	data, err := os.ReadFile(HooksPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	doc, err := parseHooksDocument(data)
	if err != nil {
		return nil, err
	}
	positions := make(map[string]string, len(doc.hooks))
	for event, groups := range doc.hooks {
		for groupIndex, rawGroup := range groups {
			group, err := parseGroup(rawGroup)
			if err != nil {
				return nil, err
			}
			found := false
			for handlerIndex, rawHandler := range group.handlers {
				if !isManagedHandler(rawHandler) {
					continue
				}
				positions[event] = strconv.Itoa(groupIndex) + ":" + strconv.Itoa(handlerIndex)
				found = true
				break
			}
			if found {
				break
			}
		}
	}
	return positions, nil
}

// hooksStateEntry 是 config.toml 中一个 [hooks.state."..."] 条目的关注字段。
type hooksStateEntry struct {
	trustedHash string
	enabled     bool
	hasEnabled  bool
}

// readHooksState 读取 config.toml 的 hooks 信任状态。文件不存在视为没有任何
// 信任条目（untrusted）；读取失败返回错误，调用方必须报告 unknown。
func readHooksState(home string) (map[string]hooksStateEntry, error) {
	data, err := os.ReadFile(ConfigPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]hooksStateEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	return parseHooksState(data), nil
}

// parseHooksState 宽容解析 [hooks.state."<key>"] 段，只关心 trusted_hash 与
// enabled。其他 TOML 段落与无法识别的行直接跳过，不尝试完整 TOML 语义。
func parseHooksState(data []byte) map[string]hooksStateEntry {
	entries := map[string]hooksStateEntry{}
	current := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(stripTOMLComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			current = hooksStateSectionKey(line)
			if current != "" {
				if _, ok := entries[current]; !ok {
					entries[current] = hooksStateEntry{enabled: true}
				}
			}
			continue
		}
		if current == "" {
			continue
		}
		key, value, ok := splitTOMLAssignment(line)
		if !ok {
			continue
		}
		entry := entries[current]
		switch key {
		case "trusted_hash":
			if text, ok := tomlStringValue(value); ok {
				entry.trustedHash = text
			}
		case "enabled":
			if enabled, ok := tomlBool(value); ok {
				entry.enabled = enabled
				entry.hasEnabled = true
			}
		}
		entries[current] = entry
	}
	return entries
}

// hooksStateSectionKey 提取 [hooks.state."<key>"] 的 key；不是该形式时返回空串。
func hooksStateSectionKey(line string) string {
	if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
		return ""
	}
	const prefix = "hooks.state."
	inner := strings.TrimSpace(line[1 : len(line)-1])
	if !strings.HasPrefix(inner, prefix) {
		return ""
	}
	quoted := strings.TrimSpace(inner[len(prefix):])
	if len(quoted) < 2 {
		return ""
	}
	quote := quoted[0]
	if (quote != '"' && quote != '\'') || quoted[len(quoted)-1] != quote {
		return ""
	}
	key := quoted[1 : len(quoted)-1]
	if quote == '"' {
		return unescapeTOMLBasic(key)
	}
	return key
}

// tomlStringValue 解析带引号的字符串值；其他形状返回 false。
func tomlStringValue(value string) (string, bool) {
	if len(value) < 2 {
		return "", false
	}
	quote := value[0]
	if (quote != '"' && quote != '\'') || value[len(value)-1] != quote {
		return "", false
	}
	text := value[1 : len(value)-1]
	if quote == '\'' {
		return text, true
	}
	return unescapeTOMLBasic(text), true
}

// unescapeTOMLBasic 处理 key 中可能出现的 Windows 路径转义；未知转义保持原样。
func unescapeTOMLBasic(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			switch text[i+1] {
			case '\\', '"':
				b.WriteByte(text[i+1])
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}
