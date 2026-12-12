package claudecode

import (
	"bytes"
	"encoding/json"
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
)

// manageHooks 的首选路径：用 jsonc 的外科式编辑只改 Axivow 自己的 matcher
// group，保留其他键的顺序、缩进与用户组原文。无法安全外科编辑时（同一组内
// 混有用户 handler，或客户端降级后需要删除不支持的 Axivow 组）由调用方回退
// 到整文件重写。
func canUseSurgicalHooks(hooks map[string][]settingsGroup, install bool, version string) bool {
	for _, groups := range hooks {
		for _, group := range groups {
			owned, user := 0, 0
			for _, handler := range group.Hooks {
				if handler.owned() {
					owned++
				} else {
					user++
				}
			}
			if owned > 0 && user > 0 {
				return false
			}
		}
	}
	if !install {
		return true
	}
	// 不受支持的事件需要按事件删除旧的 Axivow 组；jsonc 当前只提供全量删除，
	// 交给回退路径以免误删其他事件。
	for _, event := range settingsEvents() {
		if settingsEventSupported(event, version) {
			continue
		}
		for _, group := range hooks[event] {
			for _, handler := range group.Hooks {
				if handler.owned() {
					return false
				}
			}
		}
	}
	return true
}

func manageHooksSurgical(data []byte, hooks map[string][]settingsGroup, exePath, configPath, version string, install bool) ([]byte, error) {
	if !install {
		next, err := jsonc.RemoveManagedGroups(data, ownedSettingsGroup)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(next, data) {
			return nil, nil
		}
		return next, nil
	}
	out := data
	for _, event := range settingsEvents() {
		if !settingsEventSupported(event, version) {
			continue
		}
		want := desiredSettingsHook(exePath, configPath, event, version, runtime.GOOS)
		if eventHooksMatch(hooks[event], event, want) {
			continue
		}
		group := settingsGroup{Hooks: []settingsHook{want}}
		switch event {
		case "PreToolUse", "PostToolUse":
			group.Matcher = "*"
		case "FileChanged":
			group.Matcher = fileChangedMatcher
		}
		raw, err := json.Marshal(group)
		if err != nil {
			return nil, err
		}
		next, err := jsonc.UpsertManagedGroup(out, event, ownedSettingsGroup, raw)
		if err != nil {
			return nil, err
		}
		out = next
	}
	if bytes.Equal(out, data) {
		return nil, nil
	}
	return out, nil
}

// ownedSettingsGroup 判断一个 matcher group 是否完全由 Axivow handler 组成。
// 混有用户 handler 的组必须整体保留，交由回退路径处理。
func ownedSettingsGroup(raw []byte) bool {
	var group settingsGroup
	if json.Unmarshal(raw, &group) != nil || len(group.Hooks) == 0 {
		return false
	}
	for _, handler := range group.Hooks {
		if !handler.owned() {
			return false
		}
	}
	return true
}

// eventHooksMatch 报告某个事件是否已正好包含一个与期望一致的 Axivow
// handler，且没有多余的 Axivow handler。
func eventHooksMatch(groups []settingsGroup, event string, want settingsHook) bool {
	count := 0
	for _, group := range groups {
		for _, handler := range group.Hooks {
			if !handler.owned() {
				continue
			}
			count++
			if !handler.matches(want) || !settingsMatcherMatches(event, group.Matcher) {
				return false
			}
		}
	}
	return count == 1
}
