// 跨产品事实映射：把各 adapter 的原生工具事件转换成 rulepack 检测器理解的
// Claude Code 形状（事件名、工具名、tool_input 键），并在评估后按原始事件
// 重新判定同步点，保证不会因为映射而把不可阻断的事件记成已阻断。
//
// 本文件只做只读视图转换，不修改 adapter.RuntimeEvent 的原字段，也不读取
// 文件或执行外部命令。

package ruleexec

import (
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// canonicalForRulepack 返回用于 rulepack 检测的事件视图。未映射的产品原样
// 返回，保持 Claude Code/Codex 的既有行为不变。
func canonicalForRulepack(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	switch string(e.Product) {
	case "cursor":
		return canonicalCursor(e)
	case "kilocode":
		return canonicalKilo(e)
	case "cline":
		return canonicalCline(e)
	case "hermes":
		return canonicalHermes(e)
	case "openclaw":
		return canonicalOpenClaw(e)
	case "deepseek-harness":
		return canonicalDeepSeekHarness(e)
	default:
		return e
	}
}

// cloneFields 复制顶层字段与 tool_input，避免映射修改 adapter 原事件。
func cloneFields(fields map[string]any) map[string]any {
	if fields == nil {
		return nil
	}
	out := make(map[string]any, len(fields))
	for key, value := range fields {
		if key == "tool_input" {
			if input, ok := value.(map[string]any); ok {
				copied := make(map[string]any, len(input))
				for name, item := range input {
					copied[name] = item
				}
				out[key] = copied
				continue
			}
		}
		out[key] = value
	}
	return out
}

// cloneEvent 复制事件的信封与字段，供映射使用。
func cloneEvent(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := e
	out.Fields = cloneFields(e.Fields)
	return out
}

// canonicalCursor 映射 Cursor 的同步工具事件。
func canonicalCursor(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	switch e.NativeEventName {
	case "preToolUse":
		out.NativeEventName = "PreToolUse"
		canonicalizeCursorTool(out.Fields)
	case "beforeShellExecution":
		// beforeShellExecution 把完整命令放在顶层 command，没有 tool_name。
		command := stringField(e.Fields, "command")
		if strings.TrimSpace(command) == "" {
			return out
		}
		out.NativeEventName = "PreToolUse"
		out.Fields["tool_name"] = "bash"
		out.Fields["tool_input"] = map[string]any{"command": command}
	case "beforeReadFile":
		out.NativeEventName = "PreToolUse"
		if path := stringField(e.Fields, "file_path"); path != "" {
			out.Fields["tool_name"] = "read"
			out.Fields["tool_input"] = map[string]any{"file_path": path}
		}
	case "postToolUse":
		out.NativeEventName = "PostToolUse"
		// Cursor 原生字段名是 tool_output；rulepack 的注入检测读取 tool_response。
		if _, exists := out.Fields["tool_response"]; !exists {
			if value, ok := out.Fields["tool_output"]; ok {
				out.Fields["tool_response"] = value
			}
		}
	case "beforeSubmitPrompt":
		out.NativeEventName = "UserPromptSubmit"
	}
	return out
}

// canonicalizeCursorTool 把 Cursor 工具类型与参数键映射到 rulepack 事实提取器
// 认识的名字。未识别的工具保持原样，由检测器记录覆盖缺口或跳过。
func canonicalizeCursorTool(fields map[string]any) {
	tool := strings.ToLower(stringField(fields, "tool_name"))
	input, _ := fields["tool_input"].(map[string]any)
	switch tool {
	case "shell":
		fields["tool_name"] = "bash"
	case "write":
		fields["tool_name"] = "write"
		canonicalFilePath(input)
	case "edit":
		fields["tool_name"] = "edit"
		canonicalFilePath(input)
	case "read":
		fields["tool_name"] = "read"
		canonicalFilePath(input)
	}
}

// canonicalKilo 映射 Kilo Code 的插件工具事件。
func canonicalKilo(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	switch e.NativeEventName {
	case "tool.execute.before":
		out.NativeEventName = "PreToolUse"
		canonicalizeKiloTool(out.Fields)
	case "tool.execute.after":
		out.NativeEventName = "PostToolUse"
		canonicalizeKiloTool(out.Fields)
	case "chat.message":
		out.NativeEventName = "UserPromptSubmit"
	case "command.execute.before":
		// command.execute.before 只观察；映射后仍由同步点重算保持 would_block。
		// command 是模板名而不是可执行命令，arguments 才是实际传入的文本；
		// 把模板名拼进命令会让命令规则把整段当成一个未知程序，漏掉其中的
		// curl|bash 等危险片段。因此优先用 arguments，缺失时退回 command。
		command := stringField(e.Fields, "command")
		if text, ok := e.Fields["arguments"].(string); ok && strings.TrimSpace(text) != "" {
			command = strings.TrimSpace(text)
		}
		if strings.TrimSpace(command) == "" {
			return out
		}
		out.NativeEventName = "PreToolUse"
		out.Fields["tool_name"] = "bash"
		out.Fields["tool_input"] = map[string]any{"command": command}
	}
	return out
}

// canonicalizeKiloTool 把 Kilo 的 filePath 等参数键映射为 file_path。Kilo 工具名
// 已是 bash/edit/write/read 等小写形式，无需改名。
func canonicalizeKiloTool(fields map[string]any) {
	input, _ := fields["tool_input"].(map[string]any)
	canonicalFilePath(input)
}

// canonicalCline 映射 Cline 的工具类型与参数键。事件名本身已是 PascalCase，
// 只改工具名与 file_path。
func canonicalCline(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	switch e.NativeEventName {
	case "PreToolUse", "PostToolUse":
		canonicalizeClineTool(out.Fields)
	}
	return out
}

// canonicalizeClineTool 把 Cline 工具名映射为 rulepack 事实提取器认识的名字。
func canonicalizeClineTool(fields map[string]any) {
	tool := strings.ToLower(stringField(fields, "tool_name"))
	input, _ := fields["tool_input"].(map[string]any)
	switch tool {
	case "execute_command":
		fields["tool_name"] = "bash"
	case "write_to_file":
		fields["tool_name"] = "write"
		canonicalFilePath(input)
	case "replace_in_file", "insert_content":
		fields["tool_name"] = "edit"
		canonicalFilePath(input)
	case "read_file":
		fields["tool_name"] = "read"
		canonicalFilePath(input)
	}
}

// canonicalFilePath 在 file_path 缺失时从常见替代键复制。只接受字符串值，
// 避免把对象或数组当成路径。
func canonicalFilePath(input map[string]any) {
	if input == nil {
		return
	}
	if _, exists := input["file_path"]; exists {
		return
	}
	for _, key := range []string{"filePath", "path", "file"} {
		if value, ok := input[key].(string); ok && strings.TrimSpace(value) != "" {
			input["file_path"] = value
			return
		}
	}
}

// canonicalHermes 映射 Hermes shell hook 的工具/事件形状。
func canonicalHermes(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	switch e.NativeEventName {
	case "pre_tool_call":
		out.NativeEventName = "PreToolUse"
		canonicalizeHermesTool(out.Fields)
	case "post_tool_call":
		out.NativeEventName = "PostToolUse"
		canonicalizeHermesTool(out.Fields)
		// Hermes 把结果放在 extra.result → tool_result；注入检测读取 tool_response。
		if _, exists := out.Fields["tool_response"]; !exists {
			if value, ok := out.Fields["tool_result"]; ok {
				out.Fields["tool_response"] = value
			}
		}
	case "pre_llm_call":
		// pre_llm_call 只观察，不构成可阻断控制点。
		out.NativeEventName = "UserPromptSubmit"
	}
	return out
}

// canonicalizeHermesTool 只映射有源码/契约证据的 terminal 工具；其他工具保持
// 原名并由 canonicalCoverage 显式声明未检查。
func canonicalizeHermesTool(fields map[string]any) {
	if strings.ToLower(stringField(fields, "tool_name")) != "terminal" {
		return
	}
	fields["tool_name"] = "bash"
	input, _ := fields["tool_input"].(map[string]any)
	if input == nil {
		if command := stringField(fields, "command"); command != "" {
			fields["tool_input"] = map[string]any{"command": command}
		}
	}
}

// canonicalOpenClaw 映射 OpenClaw typed hook 的工具/事件形状。
func canonicalOpenClaw(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	// OpenClaw 的 before_tool_call 没有顶层 cwd；插件从同会话的
	// before_agent_run/llm_input 缓存 workspaceDir 后写入该字段。规则事实
	// 统一使用 cwd。
	if _, ok := out.Fields["cwd"]; !ok {
		if workspace, ok := out.Fields["workspace_dir"].(string); ok && workspace != "" {
			out.Fields["cwd"] = workspace
		}
	}
	switch e.NativeEventName {
	case "before_tool_call":
		out.NativeEventName = "PreToolUse"
		canonicalizeOpenClawTool(out.Fields)
	case "after_tool_call":
		out.NativeEventName = "PostToolUse"
		canonicalizeOpenClawTool(out.Fields)
		if _, exists := out.Fields["tool_response"]; !exists {
			if value, ok := out.Fields["tool_result"]; ok {
				out.Fields["tool_response"] = value
			}
		}
	case "before_agent_run":
		out.NativeEventName = "UserPromptSubmit"
	}
	return out
}

// canonicalizeOpenClawTool 映射 OpenClaw 常见工具名与参数键。exec 是最关键的
// 命令工具；read/write/edit/apply_patch 复用于文件事实提取。
func canonicalizeOpenClawTool(fields map[string]any) {
	tool := strings.ToLower(stringField(fields, "tool_name"))
	input, _ := fields["tool_input"].(map[string]any)
	switch tool {
	case "exec":
		fields["tool_name"] = "bash"
	case "read":
		fields["tool_name"] = "read"
		canonicalFilePath(input)
	case "write":
		fields["tool_name"] = "write"
		canonicalFilePath(input)
	case "edit", "apply_patch":
		fields["tool_name"] = "edit"
		canonicalFilePath(input)
	case "web_fetch":
		fields["tool_name"] = "webfetch"
	}
}

// canonicalDeepSeekHarness 把 DSH 的原生事件映射到 rulepack 事实形状。只映射
// 有源码证据的事件与工具：
//   - tools/pre-execute → PreToolUse（同步控制点；参数已冻结，不可改写）
//   - tool/result → PostToolUse，并把原生 tool_result 补成 tool_response
//   - user/message → UserPromptSubmit，仅当来源是真实用户输入；skill-catalog /
//     skill-invocation 由系统生成，不能冒充用户意图
//   - agent/pre-step 不映射：它混合了历史工具文本，不能当新用户意图
//
// 工具名按上游 0.2.1-rc.5 打包源码核对：bash/read/write/edit 是已确认事实形状；
// str_replace_editor、web_fetch 只映射到对应事实名；其余工具保持原名，由
// canonicalCoverage 显式声明未检查。
func canonicalDeepSeekHarness(e adapter.RuntimeEvent) adapter.RuntimeEvent {
	out := cloneEvent(e)
	switch e.NativeEventName {
	case "tools/pre-execute":
		out.NativeEventName = "PreToolUse"
		canonicalizeDeepSeekTool(out.Fields)
	case "tool/result":
		out.NativeEventName = "PostToolUse"
		canonicalizeDeepSeekTool(out.Fields)
		if _, exists := out.Fields["tool_response"]; !exists {
			if value, ok := out.Fields["tool_result"]; ok {
				out.Fields["tool_response"] = value
			}
		}
	case "user/message":
		switch stringField(e.Fields, "source_kind") {
		case "", "user":
			out.NativeEventName = "UserPromptSubmit"
		}
	case "session/created":
		// 只有显式 origin=subagent + parentSession 才是委派；普通 fork、缺父
		// 关系保持原样，由覆盖缺口说明。
		parent := stringField(e.Fields, "parent_session_id")
		if stringField(e.Fields, "origin") == "subagent" && parent != "" {
			out.NativeEventName = "ModsAgentSpawn"
			out.Fields["parent_agent_id"] = parent
			if e.NativeAgentID != "" {
				out.Fields["agent_id"] = e.NativeAgentID
			}
		}
	}
	return out
}

// canonicalizeDeepSeekTool 把 DSH 工具名与参数键映射为 rulepack 事实提取器
// 认识的名字。未识别的工具保持原样。
func canonicalizeDeepSeekTool(fields map[string]any) {
	tool := strings.ToLower(stringField(fields, "tool_name"))
	input, _ := fields["tool_input"].(map[string]any)
	switch tool {
	case "bash", "read", "write", "edit":
		canonicalFilePath(input)
	case "str_replace_editor":
		fields["tool_name"] = "edit"
		canonicalFilePath(input)
	case "web_fetch":
		fields["tool_name"] = "webfetch"
	}
}

// canonicalCoverage 声明映射视图无法交给内置规则检查的工具参数。已映射的
// 工具由 rulepack 自己补充字段覆盖；未映射工具必须显式标 not_collected，
// 不能把“规则没有事实可查”当成通过。
func canonicalCoverage(e adapter.RuntimeEvent) []runtime.FieldCoverage {
	switch string(e.Product) {
	case "cursor", "kilocode", "cline", "hermes", "openclaw", "deepseek-harness":
	default:
		// Claude Code/Codex 的既有覆盖语义保持不变。
		return nil
	}
	view := canonicalForRulepack(e)
	if view.NativeEventName != "PreToolUse" {
		return nil
	}
	switch strings.ToLower(stringField(view.Fields, "tool_name")) {
	case "bash", "write", "edit", "multiedit", "read", "notebookread", "webfetch":
		return nil
	}
	tool := stringField(e.Fields, "tool_name")
	if tool == "" {
		tool = "unknown"
	}
	return []runtime.FieldCoverage{{
		Path:   "tool_input",
		State:  runtime.CoverageNotCollected,
		Reason: "工具 " + tool + " 的参数形状尚未映射到内置规则事实",
	}}
}

// reconcileFindings 把 rulepack 在映射视图上得到的命中改写回原始事件：
// control point 使用原生事件名，deny 是否成立按原始产品/事件和逐规则验证
// 状态重新判定。
func reconcileFindings(e adapter.RuntimeEvent, res rulepack.Result, blockable bool, verifiedRules map[string]bool, unverified bool) rulepack.Result {
	syncPoint := runtime.IsSynchronousEvent(string(e.Product), e.NativeEventName)
	for i := range res.Findings {
		finding := &res.Findings[i]
		finding.ControlPoint = e.NativeEventName
		canBlock := blockable && syncPoint
		if canBlock && unverified {
			canBlock = verifiedRules[finding.RuleID]
		}
		switch {
		case finding.Action == runtime.ActionDeny && !canBlock:
			finding.Action = ""
			finding.WouldAction = runtime.ActionDeny
		case finding.WouldAction == runtime.ActionDeny && finding.Action == "" && canBlock && finding.Mode == runtime.ModeBlock:
			finding.Action = runtime.ActionDeny
			finding.WouldAction = ""
		}
	}
	res.Decision = decisionFromFindings(res.Findings)
	return res
}

// decisionFromFindings 与 rulepack 的决策合并规则保持一致：实际 deny 优先；
// 否则记录 would_block；只有信息性命中时只观察，不声明阻断。
func decisionFromFindings(findings []rulepack.Finding) runtime.Decision {
	if len(findings) == 0 {
		return runtime.Decision{}
	}
	blocking := make([]rulepack.Finding, 0, len(findings))
	for _, finding := range findings {
		if finding.Action == runtime.ActionDeny || finding.WouldAction == runtime.ActionDeny {
			blocking = append(blocking, finding)
		}
	}
	if len(blocking) == 0 {
		top := findings[0]
		return runtime.Decision{
			Action: runtime.ActionAllow,
			RuleID: top.RuleID,
			Reason: "builtin rule observed without enforcement: " + top.RuleID + " — " + top.Reason,
		}
	}
	for _, finding := range blocking {
		if finding.Action != runtime.ActionDeny {
			continue
		}
		return runtime.Decision{
			Action: runtime.ActionDeny,
			RuleID: finding.RuleID,
			Reason: "builtin rule matched: " + finding.RuleID + " — " + finding.Reason,
		}
	}
	top := blocking[0]
	reason := "builtin rule matched in observe mode; recorded as would_block: " + top.RuleID
	if top.Mode == runtime.ModeBlock {
		reason = "blocking is not verified for this product/control point; recorded as would_block: " + top.RuleID
	}
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionDeny,
		RuleID:      top.RuleID,
		Reason:      reason,
	}
}

// stringField 只返回字符串字段的去空白值。
func stringField(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return strings.TrimSpace(value)
}
