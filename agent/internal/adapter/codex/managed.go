// Codex 托管策略检测：决定用户级 hooks.json 是否会被 Codex 加载。
//
// 用户级配置与托管策略都可能禁用 hooks：
//   - $CODEX_HOME/config.toml 的 [features].hooks=false 会让所有 hook 失效；
//   - requirements.toml（Unix /etc/codex/requirements.toml、
//     legacy /etc/codex/managed_config.toml；Windows %ProgramData%\OpenAI\Codex\
//     requirements.toml）的 allow_managed_hooks_only=true 会跳过用户级 hook。
//
// 任一命中即拒绝安装并报告原因。requirements 文件存在但无法解析时返回明确
// 错误（失败关闭），不能把无法确认的托管策略当作允许。
package codex

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// HooksDisabledError 表示当前端点的 Codex 配置或托管策略不允许用户级 hooks。
type HooksDisabledError struct {
	Reason string
}

func (e *HooksDisabledError) Error() string {
	return "Codex hooks 不可安装：" + e.Reason
}

// HooksAllowed 在安装 hooks.json 前检查用户配置与托管策略。返回 nil 表示可以
// 安装；*HooksDisabledError 表示明确的禁用；其他 error 表示无法确认（失败关闭）。
func HooksAllowed(home string) error {
	return hooksAllowedWithPaths(home, RequirementsPaths())
}

// hooksAllowedWithPaths 是 HooksAllowed 的可注入版本；requirements 路径由调用方
// 给出，测试使用临时目录，不读取真实 /etc/codex 或 %ProgramData%。
func hooksAllowedWithPaths(home string, requirements []string) error {
	disabled, err := configHooksDisabled(ConfigPath(home))
	if err != nil {
		return err
	}
	if disabled {
		return &HooksDisabledError{Reason: "config.toml 的 [features].hooks=false"}
	}
	for _, path := range requirements {
		disabled, reason, err := requirementsDisabled(path)
		if err != nil {
			return err
		}
		if disabled {
			return &HooksDisabledError{Reason: reason + "（" + path + "）"}
		}
	}
	return nil
}

// configHooksDisabled 读取用户级 config.toml 的 [features].hooks。文件不存在
// 视为未禁用；读取失败返回错误（无法确认时不安装）。用户配置文件可能包含
// 大量 TOML 语法，解析保持宽容：只关心 [features] 段的 hooks 键。
func configHooksDisabled(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取 Codex config.toml %q: %w", path, err)
	}
	section := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(stripTOMLComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = tomlSection(line)
			continue
		}
		key, value, ok := splitTOMLAssignment(line)
		if !ok {
			continue
		}
		if (section == "features" && key == "hooks") || (section == "" && key == "features.hooks") {
			if disabled, ok := tomlBool(value); ok && !disabled {
				return true, nil
			}
		}
	}
	return false, nil
}

// requirementsDisabled 读取一个托管策略文件。文件不存在视为未配置；存在但
// 解析失败时返回错误，避免把无法确认的托管策略当作允许安装。
func requirementsDisabled(path string) (bool, string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("读取 Codex 托管策略 %q: %w", path, err)
	}
	section := ""
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(stripTOMLComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return false, "", fmt.Errorf("Codex 托管策略 %q 第 %d 行无效: %s", path, i+1, line)
			}
			section = tomlSection(line)
			continue
		}
		key, value, ok := splitTOMLAssignment(line)
		if !ok {
			return false, "", fmt.Errorf("Codex 托管策略 %q 第 %d 行无法解析: %s", path, i+1, line)
		}
		switch {
		case section == "" && key == "allow_managed_hooks_only":
			managedOnly, ok := tomlBool(value)
			if !ok {
				return false, "", fmt.Errorf("Codex 托管策略 %q 的 allow_managed_hooks_only 必须是 true 或 false", path)
			}
			if managedOnly {
				return true, "托管策略 allow_managed_hooks_only=true", nil
			}
		case section == "features" && key == "hooks", section == "" && key == "features.hooks":
			enabled, ok := tomlBool(value)
			if !ok {
				return false, "", fmt.Errorf("Codex 托管策略 %q 的 features.hooks 必须是 true 或 false", path)
			}
			if !enabled {
				return true, "托管策略 [features].hooks=false", nil
			}
		}
	}
	return false, "", nil
}

// stripTOMLComment 去掉引号外的 # 注释；引号内的 # 是普通字符。
func stripTOMLComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

// tomlSection 返回去掉方括号、引号与空白的段名；不是合法段头时返回空串。
func tomlSection(line string) string {
	if !strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]") {
		return ""
	}
	name := strings.TrimSpace(line[1 : len(line)-1])
	return strings.Trim(name, `"'`)
}

// splitTOMLAssignment 在引号外按第一个 = 拆分键值。
func splitTOMLAssignment(line string) (key, value string, ok bool) {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '=':
			if inSingle || inDouble {
				continue
			}
			key = strings.Trim(strings.TrimSpace(line[:i]), `"'`)
			value = strings.TrimSpace(line[i+1:])
			if key == "" {
				return "", "", false
			}
			return key, value, true
		}
	}
	return "", "", false
}

// tomlBool 只接受未加引号的 true/false。
func tomlBool(value string) (bool, bool) {
	switch value {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}
