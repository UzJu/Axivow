package hermes

import (
	"encoding/json"
	"slices"
)

const extendedShellHooksVersion = "0.22.5"

// shellEventMinVersions 为后续版本新增的事件声明独立最低版本；未列出的
// 扩展事件沿用 extendedShellHooksVersion。0.23.6 的 shell registry 新增
// on_session_open/on_session_prompt/on_session_prompt_settled/post_curator_run，
// 不能把它们安装到未验证的旧版本。
var shellEventMinVersions = map[string]string{
	"on_session_open":           "0.23.6",
	"on_session_prompt":         "0.23.6",
	"on_session_prompt_settled": "0.23.6",
	"post_curator_run":          "0.23.6",
	// 1.0.0 新增 on_tool_start（pre_tool_call 放行后、工具执行前的观察点，
	// 无法阻断）；更早版本会把它当作未知事件丢弃。
	"on_tool_start": "1.0.0",
}

// minShellEventVersion 返回事件可安装的最低 Hermes 版本。
func minShellEventVersion(event string) string {
	if version, ok := shellEventMinVersions[event]; ok {
		return version
	}
	return extendedShellHooksVersion
}

func supportsShellEvent(event, version string) bool {
	if slices.Contains(managedEvents, event) {
		return true
	}
	return compareSemver(version, minShellEventVersion(event)) >= 0
}

func normalizeExtendedFields(e HookEvent, fields map[string]any) {
	// API, gateway, approval and streaming hooks can carry entire requests
	// or platform objects. Keep only scalar correlation and status metadata.
	for _, key := range []string{
		"model", "platform", "task_id", "turn_id", "api_request_id", "tool_call_id",
		"duration_ms", "status", "error_type", "parent_session_id",
	} {
		switch v := e.Extra[key].(type) {
		case string, json.Number:
			fields[key] = v
		}
	}
}
