package rulepack

import "github.com/UzJu/Axivow/agent/internal/runtime"

// memoryEventFields 列出 InstructionsLoaded / FileChanged 标准化后的字段。
// 这些字段用于把记忆加载/变更关联到会话与文件哈希；缺失时必须显式记录
// not_collected，而不是当成“没有风险”。本文件只补充采集覆盖，不新增规则 ID。
var memoryEventFields = map[string][]string{
	"InstructionsLoaded": {
		"file_path", "memory_type", "load_reason", "globs",
		"trigger_file_path", "parent_file_path", "file_hash",
	},
	"FileChanged": {
		"file_path", "event", "directory",
		"trigger_file_path", "parent_file_path", "file_hash",
	},
}

// fieldReasons 为缺失字段提供可读原因；未知字段使用通用原因。
var memoryFieldReasons = map[string]string{
	"file_path":         "事件未提供 file_path，无法把记忆加载/变更关联到具体文件",
	"memory_type":       "事件未提供 memory_type，无法区分用户/项目/规则/自动记忆",
	"load_reason":       "事件未提供 load_reason，无法判断记忆加载触发原因",
	"globs":             "事件未提供 globs，无法判断规则文件的匹配范围",
	"trigger_file_path": "事件未提供 trigger_file_path，无法关联触发来源文件",
	"parent_file_path":  "事件未提供 parent_file_path，无法关联父级指令文件",
	"event":             "事件未提供 event，无法区分文件变更类型",
	"directory":         "事件未提供 directory，无法关联变更目录",
	"file_hash":         "未取得文件内容哈希（文件不可读、超限或非绝对路径）",
}

// collectMemoryCoverage 为记忆事件记录字段级采集覆盖。只有确实带有非空值的
// 字段才算 observed；字段缺失、为空或类型不符都记录 not_collected。
func collectMemoryCoverage(f *facts) {
	expected, ok := memoryEventFields[f.event.NativeEventName]
	if !ok {
		return
	}
	for _, name := range expected {
		if hasFieldEvidence(f.event.Fields, name) {
			f.addCoverage(name, runtime.CoverageObserved, "")
			continue
		}
		reason := memoryFieldReasons[name]
		if reason == "" {
			reason = "事件未提供该字段"
		}
		f.addCoverage(name, runtime.CoverageNotCollected, reason)
	}
}

// hasFieldEvidence 判断字段是否带有可用的非空证据。
func hasFieldEvidence(fields map[string]any, name string) bool {
	value, ok := fields[name]
	if !ok {
		return false
	}
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}
