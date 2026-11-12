package qoder

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
)

// SettingsHasForeignContent 报告 settings.json 是否包含 Axivow 自有 handler 之外的内容。
//
// 安装器只在产品已安装时才写 settings.json；一个只含 Axivow managed group 的
// 文件不能证明产品存在——旧版本会为未安装的产品创建它。无法解析的文件按
// 「有外来内容」处理，调用方必须保留原文件，绝不删除。
func SettingsHasForeignContent(path string, v Variant) (bool, string) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, ""
	}
	if err != nil {
		return true, "无法读取 settings.json: " + err.Error()
	}
	top, err := jsonc.TopLevel(data)
	if err != nil {
		return true, "settings.json 无法解析，无法确认内容归属"
	}
	for key := range top {
		if key != "hooks" {
			return true, ""
		}
	}
	hooks, err := jsonc.ParseHooks(data)
	if err != nil {
		return true, "settings.json 的 hooks 无法解析，无法确认内容归属"
	}
	managed := managedEventSet()
	owned := ownedGroup(v)
	for event, raw := range hooks {
		if !managed[event] {
			return true, ""
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
			return true, ""
		}
		for _, item := range items {
			if !owned(item) {
				return true, ""
			}
		}
	}
	return false, ""
}

// managedEventSet 返回 Axivow 会写入的事件名集合。
func managedEventSet() map[string]bool {
	set := make(map[string]bool, len(managedEvents))
	for _, event := range managedEvents {
		set[event] = true
	}
	return set
}

// HasHookEventEvidence 报告是否已收到过该变体的真实 Hook 事件。事件证明产品
// 确实在运行，即使 CLI 与配置文件都无法观测。
func HasHookEventEvidence(statePath string) bool {
	state, ok := ReadIntegrationState(statePath)
	return ok && state.LastHookEventAt != nil
}
