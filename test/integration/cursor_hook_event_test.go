// Cursor Hook 的事件链路、第三方导入保护与同步门禁黑盒测试。共享的构建/
// 临时环境/文件解析辅助函数在 cursor_hook_test.go。
package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestCursorHookEventPipeline 验证 Cursor 原生 stdin 经真实二进制落到 spool：
// 产品、事件名、原生工具 ID 与会话 ID 保留，测试凭证被 DLP 脱敏，Observe 模式
// 不产生 deny。
func TestCursorHookEventPipeline(t *testing.T) {
	e := newCursorEnv(t)
	if r := e.install(t); r.code != 0 {
		t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}

	payload := cursorPayload(t, e)
	r := e.hook(t, payload, "cursor", "preToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstdout=%s\nstderr=%s", r.code, r.stdout, r.stderr)
	}

	records, raw := cursorReadSpool(t, e.spool)
	var matches []cursorSpoolRecord
	for _, record := range records {
		if record.NativeEventName == "preToolUse" && record.AgentProduct == "cursor" {
			matches = append(matches, record)
		}
	}
	if len(matches) == 0 {
		t.Fatalf("spool 中没有 agent_product=cursor 的 preToolUse 事件；实际记录: %+v", records)
	}
	if len(matches) > 1 {
		t.Fatalf("preToolUse 事件被重复记录 %d 次", len(matches))
	}
	event := matches[0]
	if event.EventID == "" {
		t.Error("spool 事件缺少 event_id")
	}
	if event.NativeToolID != cursorFixtureToolUseID {
		t.Errorf("native_tool_id = %q，期望 %q", event.NativeToolID, cursorFixtureToolUseID)
	}
	if event.NativeSessionID != cursorFixtureConversationID {
		t.Errorf("session_id = %q，期望 conversation_id %q", event.NativeSessionID, cursorFixtureConversationID)
	}
	if got, _ := event.Fields["tool_name"].(string); got != "Shell" {
		t.Errorf("fields.tool_name = %v，期望 Shell", event.Fields["tool_name"])
	}
	// 没有策略缓存时按 Observe 运行，不得产生任何 deny 结论。
	for _, record := range records {
		if action, _ := record.Fields["action"].(string); action == "deny" {
			t.Fatalf("Observe 模式下不应产生 deny 决定: %+v", record.Fields)
		}
	}
	if bytes.Contains(raw, []byte(cursorSecret)) {
		t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
	}
}

// TestCursorHookRejectsThirdPartyImport 验证 Cursor 形状的 stdin 走 Claude Code
// handler 时被静默忽略：退出 0、无决策输出、不产生与该载荷 hook_event_name
// 同名的 Claude 运行时事件。
func TestCursorHookRejectsThirdPartyImport(t *testing.T) {
	e := newCursorEnv(t)
	payload := cursorPayload(t, e)

	// 从载荷本身取事件名，避免断言常量与小写 Cursor 事件名不一致而假通过。
	var payloadEvent struct {
		HookEventName string `json:"hook_event_name"`
	}
	if err := json.Unmarshal(payload, &payloadEvent); err != nil || payloadEvent.HookEventName == "" {
		t.Fatalf("载荷缺少 hook_event_name: %v", err)
	}

	before, _ := cursorReadSpool(t, e.spool)
	r := e.hook(t, payload, "claude-code", "PreToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "" {
		t.Fatalf("第三方导入保护不应输出决策，实际 %q", r.stdout)
	}

	after, raw := cursorReadSpool(t, e.spool)
	fresh := after[len(before):]
	for _, record := range fresh {
		if record.AgentProduct == "claude-code" && record.NativeEventName == payloadEvent.HookEventName {
			t.Fatalf("Cursor 形状载荷（hook_event_name=%q）被 Claude Code handler 记录为事件: %+v",
				payloadEvent.HookEventName, record)
		}
		// 仅允许 helper 不可用或覆盖缺口这类诊断记录。
		if record.NativeEventName != "AxivowHelperUnavailable" && len(record.Coverage) == 0 {
			t.Fatalf("出现非诊断记录 %q（agent_product=%q）", record.NativeEventName, record.AgentProduct)
		}
	}
	if bytes.Contains(raw, []byte(cursorSecret)) {
		t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
	}
}

// TestClaudeShapedEventStillRecorded 是反向对照：真实的 Claude Code 形状 stdin
// 仍应被正常解析并记录，证明第三方导入保护不是把所有 Claude 事件都过滤掉。
func TestClaudeShapedEventStillRecorded(t *testing.T) {
	e := newCursorEnv(t)
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"claude-session-1","tool_name":"Bash","tool_input":{"command":"echo hello"}}`)

	before, _ := cursorReadSpool(t, e.spool)
	r := e.hook(t, payload, "claude-code", "PreToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}

	after, _ := cursorReadSpool(t, e.spool)
	var recorded *cursorSpoolRecord
	for i := range after[len(before):] {
		record := &after[len(before)+i]
		if record.AgentProduct == "claude-code" && record.NativeEventName == "PreToolUse" {
			recorded = record
		}
	}
	if recorded == nil {
		t.Fatalf("真实 Claude 形状事件未被记录；新增记录: %+v", after[len(before):])
	}
	if recorded.NativeSessionID != "claude-session-1" {
		t.Errorf("session_id = %q，期望 claude-session-1", recorded.NativeSessionID)
	}
}

// cursorAssertGateSkipped 断言同步门禁跳过时退出 0、零输出、只写一条覆盖缺口，
// 且绝不产生策略决定。覆盖缺口记录把门禁代码放在 fields.reason、人类可读说明
// 放在 fields.detail，两者都要校验：代码证明命中了预期分支，说明保留可读原因。
func cursorAssertGateSkipped(t *testing.T, e *cursorEnv, payload []byte, wantCode, wantDetail string) {
	t.Helper()
	before, _ := cursorReadSpool(t, e.spool)
	r := e.hook(t, payload, "cursor", "preToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "" {
		t.Fatalf("门禁跳过时不应输出决策（尤其不能 deny），实际 %q", r.stdout)
	}
	after, raw := cursorReadSpool(t, e.spool)
	fresh := after[len(before):]
	if len(fresh) != 1 {
		t.Fatalf("门禁跳过应只写 1 条覆盖缺口，实际 %d 条: %+v", len(fresh), fresh)
	}
	record := fresh[0]
	if record.AgentProduct != "cursor" {
		t.Errorf("覆盖缺口 agent_product = %q，期望 cursor", record.AgentProduct)
	}
	if len(record.Coverage) == 0 || record.Coverage[0].Path != "native_payload" || record.Coverage[0].State != "not_collected" {
		t.Fatalf("覆盖缺口缺少 native_payload/not_collected 声明: %+v", record.Coverage)
	}
	if reason, _ := record.Fields["reason"].(string); reason != wantCode {
		t.Errorf("覆盖缺口 reason = %q，期望门禁代码 %q", reason, wantCode)
	}
	if detail, _ := record.Fields["detail"].(string); !strings.Contains(detail, wantDetail) {
		t.Errorf("覆盖缺口 detail = %q，期望包含 %q", detail, wantDetail)
	}
	if _, hasAction := record.Fields["action"]; hasAction {
		t.Fatalf("门禁跳过不应产生策略决定记录: %+v", record.Fields)
	}
	if bytes.Contains(raw, []byte(cursorSecret)) {
		t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
	}
}

// TestCursorHookGateSkipsWhenDisabledOrNotInstalled 验证 enabled=false、版本门槛
// 与缺失状态三种同步门禁：退出 0、零输出、只写覆盖缺口，绝不产生 deny。
func TestCursorHookGateSkipsWhenDisabledOrNotInstalled(t *testing.T) {
	t.Run("enabled-false", func(t *testing.T) {
		disabled := false
		e := newCursorEnvWith(t, cursorEnvOptions{CursorEnabled: &disabled})
		// 禁用时 Install 只写 skipped 状态，不写 hooks.json，但仍以 0 退出。
		if r := e.install(t); r.code != 0 {
			t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
		}
		if _, err := os.Stat(e.hooksPath); !os.IsNotExist(err) {
			t.Fatalf("enabled=false 时不应写入 hooks.json: %v", err)
		}
		cursorAssertGateSkipped(t, e, cursorPayload(t, e), "cursor_integration_disabled", "enabled=false")
	})

	t.Run("version-below-minimum", func(t *testing.T) {
		e := newCursorEnv(t)
		if r := e.install(t); r.code != 0 {
			t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
		}
		var state map[string]any
		data, err := os.ReadFile(e.stateFile)
		if err != nil {
			t.Fatalf("读取集成状态失败: %v", err)
		}
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatalf("解析集成状态失败: %v", err)
		}
		state["product_version"] = "2.9.0"
		updated, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			t.Fatalf("编码集成状态失败: %v", err)
		}
		if err := os.WriteFile(e.stateFile, append(updated, '\n'), 0o600); err != nil {
			t.Fatalf("改写集成状态失败: %v", err)
		}
		cursorAssertGateSkipped(t, e, cursorPayload(t, e), "cursor_version_unsupported", "2.9.0")
	})

	t.Run("state-missing", func(t *testing.T) {
		e := newCursorEnv(t)
		if r := e.install(t); r.code != 0 {
			t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
		}
		if err := os.Remove(e.stateFile); err != nil {
			t.Fatalf("删除集成状态失败: %v", err)
		}
		cursorAssertGateSkipped(t, e, cursorPayload(t, e), "cursor_not_installed", "未安装")
	})
}
