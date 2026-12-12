package runtime

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// detected reports whether the DLP result contains any detection for category.
func detected(result DLPResult, category string) bool {
	for _, d := range result.Detections {
		if d.Category == category {
			return true
		}
	}
	return false
}

func TestScrubDetectsSecretInNestedToolInput(t *testing.T) {
	fields := map[string]any{
		"tool_name": "Bash",
		"tool_input": map[string]any{
			"command": "export TOKEN=sk-ant-0123456789abcdef && run",
			"args":    []any{"--key", "ghp_abcdefghijklmnopqrstuvwxyz012345"},
		},
	}
	result := ScrubFields(fields)

	rendered := mustJSONString(t, result.Fields)
	if strings.Contains(rendered, "sk-ant-0123456789abcdef") || strings.Contains(rendered, "ghp_abcdefghijklmnopqrstuvwxyz012345") {
		t.Fatalf("脱敏后仍含密钥: %s", rendered)
	}
	if !strings.Contains(rendered, "[已脱敏:secret.api_key]") {
		t.Fatalf("缺少脱敏占位符: %s", rendered)
	}
	if !detected(result, "secret.api_key") {
		t.Fatal("应记录分类匹配")
	}
	found := false
	for _, d := range result.Detections {
		if d.Category == "secret.api_key" && strings.HasPrefix(d.Field, "tool_input") {
			found = true
		}
	}
	if !found {
		t.Fatalf("检测应定位到 tool_input 下的字段: %+v", result.Detections)
	}
	// 输入不被原地修改。
	if !strings.Contains(fields["tool_input"].(map[string]any)["command"].(string), "sk-ant-") {
		t.Fatal("ScrubFields 不应修改输入 map")
	}
}

func TestScrubURLUserinfoKeepsStructureWithoutSecret(t *testing.T) {
	fields := map[string]any{
		"tool_name": "WebFetch",
		"tool_input": map[string]any{
			"url": "https://alice:s3cret@example.com/upload",
		},
	}
	result := ScrubFieldsWith(emailDetectorSet(t, false), fields)
	url := result.Fields["tool_input"].(map[string]any)["url"].(string)
	if strings.Contains(url, "s3cret") {
		t.Fatalf("脱敏后仍含 URL 口令: %s", url)
	}
	// 保留 @host，否则 rt.egress.userinfo 无法判断 URL 是否携带 userinfo。
	if !strings.Contains(url, "@example.com/") {
		t.Fatalf("脱敏不应移除 userinfo 的 @host 结构: %s", url)
	}
	if !strings.Contains(url, "redacted") {
		t.Fatalf("缺少 URL 安全的脱敏标记: %s", url)
	}
}

func TestScrubCreditCardUsesLuhn(t *testing.T) {
	valid := "4111 1111 1111 1111" // Luhn 有效
	invalid := "4111 1111 1111 1112"
	result := ScrubFields(map[string]any{"prompt": "card " + valid + " other " + invalid})
	text := result.Fields["prompt"].(string)
	if strings.Contains(text, "4111 1111 1111 1111") {
		t.Fatal("Luhn 有效卡号未被脱敏")
	}
	if !strings.Contains(text, invalid) {
		t.Fatal("Luhn 无效数字不应被误判为卡号")
	}
	if !detected(result, "pii.credit_card") {
		t.Fatal("应记录 pii.credit_card 匹配")
	}
}

func TestScrubPhoneIgnoresDatesAndTimestamps(t *testing.T) {
	fields := map[string]any{
		"observedAt": "2026-10-31T14:07:22.571Z",
		"date":       "2026-10-31",
		"sessionId":  "910c2ddc-4806-4f0e-97e2-868917d25806",
		"turnId":     "4806-4f0e-97e2-868917d25806",
		"requestId":  "collapsed-26cd14b3-83eb-4d59-a2ae-d1234567890",
		"hexId":      "516f87be-b28b-462c-99f0-12345678fe5",
		"version":    "0.0.13800138000-gd44904",
		"urlId":      "https://release-assets.example/155-12345678/abc",
		"phone":      "+86 138 0013 8000",
		"intl":       "+8613800138000",
		"mobile":     "13800138000",
		"landline":   "010-12345678",
		"us":         "(555) 123-4567",
	}
	result := ScrubFields(fields)
	for _, key := range []string{
		"date",
		"observedAt",
		"sessionId",
		"turnId",
		"requestId",
		"hexId",
		"version",
		"urlId",
	} {
		if got := result.Fields[key].(string); got != fields[key] {
			t.Fatalf("%s 不应被当作电话脱敏: %q", key, got)
		}
	}
	for _, key := range []string{"phone", "intl", "mobile", "landline", "us"} {
		if strings.Contains(result.Fields[key].(string), "138") ||
			strings.Contains(result.Fields[key].(string), "12345678") ||
			strings.Contains(result.Fields[key].(string), "123-4567") {
			t.Fatalf("%s 应被脱敏: %q", key, result.Fields[key])
		}
	}
}

func TestDLPMetadataIncludesDetections(t *testing.T) {
	result := ScrubFields(map[string]any{"prompt": "电话 +86 138 0013 8000"})
	meta := result.Metadata(false)
	if meta == nil {
		t.Fatal("命中时 Metadata 不应为 nil")
	}
	detections, ok := meta["detections"].([]any)
	if !ok || len(detections) == 0 {
		t.Fatalf("Metadata 应包含 detections: %#v", meta)
	}
	first, _ := detections[0].(map[string]any)
	if first["category"] != "pii.phone" || first["field"] != "prompt" {
		t.Fatalf("detections 字段不正确: %#v", first)
	}
	if count, _ := first["count"].(int); count != 1 {
		t.Fatalf("命中次数应为 1，得到 %#v", first["count"])
	}
}

func TestScrubCreditCardIgnoresIdentifierSlices(t *testing.T) {
	// 4111111111111111 通过 Luhn，但嵌在 UUID/哈希片段里不应被当作卡号。
	result := ScrubFields(map[string]any{
		"uuid": "a4111111111111111b6c-9345-6b69a59d7af7",
	})
	if got := result.Fields["uuid"].(string); got != "a4111111111111111b6c-9345-6b69a59d7af7" {
		t.Fatalf("标识符内的数字不应被当作卡号脱敏: %q", got)
	}
	if detected(result, "pii.credit_card") {
		t.Fatal("不应记录 pii.credit_card 匹配")
	}
}

func TestScrubJSONPreservesStructureAndScrubs(t *testing.T) {
	raw := []byte(`{"hook_event_name":"PreToolUse","unknown_future_field":{"nested":1},"prompt":"key sk-ant-0123456789abcdef"}`)
	out, detections, ok := ScrubJSON(raw)
	if !ok {
		t.Fatal("有效 JSON 应解析成功")
	}
	if strings.Contains(string(out), "sk-ant-0123456789abcdef") {
		t.Fatalf("原始载荷未脱敏: %s", out)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsed["unknown_future_field"]; !ok {
		t.Fatal("未知字段应保留")
	}
	foundCategory := false
	for key, d := range detections {
		if d.Category == "secret.api_key" && strings.HasPrefix(key, "native_payload") {
			foundCategory = true
		}
	}
	if !foundCategory {
		t.Fatalf("应记录原始载荷中的分类: %+v", detections)
	}
}

func TestScrubJSONDropsUnparseable(t *testing.T) {
	out, _, ok := ScrubJSON([]byte("not-json sk-ant-0123456789abcdef"))
	if ok || out != nil {
		t.Fatal("无法解析的载荷必须丢弃，避免凭证泄漏")
	}
}

func TestCoverageMarksAbsentFieldsNotObserved(t *testing.T) {
	result := ScrubFields(map[string]any{"prompt": "hi"})
	states := map[string]CoverageState{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
	}
	if states["prompt"] != CoverageObserved {
		t.Fatal("prompt 应为 observed")
	}
	if states["tool_input"] != CoverageNotObserved {
		t.Fatal("缺失的 tool_input 必须显式 not_observed，不能视为已检查")
	}
	// permission 不是 normalize 会产生的字段，不应进入覆盖清单，避免永远 not_observed。
	if _, ok := states["permission"]; ok {
		t.Fatal("permission 不应出现在已知字段/覆盖清单中")
	}
}

func TestKnownFieldNamesPerProduct(t *testing.T) {
	codex := KnownFieldNamesFor("codex")
	// 契约 docs/architecture/codex-adapter-hooks.md §4.3：必须且仅必须覆盖
	// normalize 实际会产生的字段。
	if len(codex) != 19 {
		t.Fatalf("Codex 已知字段应为 19 个，得到 %d: %v", len(codex), codex)
	}
	codexSet := map[string]bool{}
	for _, name := range codex {
		codexSet[name] = true
	}
	for _, name := range []string{
		"prompt", "tool_name", "tool_use_id", "tool_input", "tool_response",
		"cwd", "model", "permission_mode", "turn_id", "source", "reason",
		"trigger", "agent_id", "agent_type", "stop_hook_active",
		"last_assistant_message", "status", "error", "token_usage",
	} {
		if !codexSet[name] {
			t.Errorf("KnownFieldNamesFor(codex) 缺少 %s", name)
		}
	}
	for _, name := range []string{"session_id", "hook_event_name", "transcript_path", "agent_transcript_path", "prompt_id", "scratchpad_dir"} {
		if codexSet[name] {
			t.Errorf("KnownFieldNamesFor(codex) 不应包含 %s", name)
		}
	}

	// Claude Code 保持原有集合，KnownFieldNames 作为默认值不被破坏。
	claude := KnownFieldNamesFor("claude-code")
	if !reflect.DeepEqual(claude, KnownFieldNames) {
		t.Fatalf("KnownFieldNamesFor(claude-code) 应与 KnownFieldNames 一致，得到 %v", claude)
	}

	if got := KnownFieldNamesFor("unknown-product"); got != nil {
		t.Fatalf("未知产品应返回 nil（不声明覆盖），得到 %v", got)
	}
	// 返回副本：调用方修改不应污染注册表。
	codex[0] = "tampered"
	if KnownFieldNamesFor("codex")[0] == "tampered" {
		t.Fatal("KnownFieldNamesFor 应返回副本")
	}
}

func TestKnownFieldNamesForKilo(t *testing.T) {
	// 契约 docs/architecture/kilocode-adapter-hooks.md §6.1：字段集必须与 normalize
	// 实际产生的字段一致；session_id/event/call_id/tool 映射为原生 ID/事件名，
	// 不作为普通字段重复上报。
	want := []string{
		"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
		"cwd", "error", "permission_type", "permission_patterns", "permission_reply",
		"bus_event", "status", "file_path", "command", "arguments", "attachments",
		"agent", "model", "message_id", "plugin_version", "surface",
	}
	got := KnownFieldNamesFor("kilocode")
	if len(got) != len(want) {
		t.Fatalf("Kilo 已知字段应为 %d 个，得到 %d: %v", len(want), len(got), got)
	}
	gotSet := make(map[string]bool, len(got))
	for _, name := range got {
		gotSet[name] = true
	}
	for _, name := range want {
		if !gotSet[name] {
			t.Errorf("KnownFieldNamesFor(kilocode) 缺少 %s", name)
		}
	}
	for _, forbidden := range []string{
		"session_id", "event", "call_id", "tool", "args", "output",
		"hook_event_name", "properties", "parts", "permission", "message",
		"name", "type", "file", "retryable", "status_code",
	} {
		if gotSet[forbidden] {
			t.Errorf("KnownFieldNamesFor(kilocode) 不应包含 %s", forbidden)
		}
	}

	// 覆盖清单只来自 Kilo 自己的字段集，不借用 Claude Code/Codex 的字段。
	result := ScrubFieldsFor("kilocode", map[string]any{
		"prompt": "token sk-ant-0123456789abcdef",
		"cwd":    "/tmp/project",
	})
	if len(result.Coverage) != len(want) {
		t.Fatalf("Kilo 覆盖项应只来自 Kilo 字段集，得到 %d 项", len(result.Coverage))
	}
	states := map[string]CoverageState{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
	}
	for _, name := range []string{"prompt", "cwd"} {
		if states[name] != CoverageObserved {
			t.Errorf("%s 应为 observed", name)
		}
	}
	if states["tool_input"] != CoverageNotObserved {
		t.Error("缺失的 tool_input 必须显式 not_observed")
	}
	for _, name := range []string{"scratchpad_dir", "permission_mode", "turn_id"} {
		if _, ok := states[name]; ok {
			t.Errorf("%s 不应出现在 Kilo 覆盖清单中", name)
		}
	}
	if !strings.Contains(result.Fields["prompt"].(string), "[已脱敏:secret.api_key]") {
		t.Fatalf("Kilo 字段同样需要脱敏: %v", result.Fields["prompt"])
	}

	// 返回副本：调用方修改不应污染注册表。
	got[0] = "tampered"
	if KnownFieldNamesFor("kilocode")[0] == "tampered" {
		t.Fatal("KnownFieldNamesFor 应返回副本")
	}
}

func TestKnownFieldNamesForCline(t *testing.T) {
	// 契约 docs/architecture/cline-adapter-hooks.md §4.3：必须且仅必须覆盖
	// normalize 实际会产生的字段；hookName/taskId/userId/attachments 映射到原生
	// ID 或恒为空，不进入字段表。
	want := []string{
		"prompt", "tool_name", "tool_input", "tool_response", "success",
		"execution_time_ms", "workspace_roots", "cline_version",
		"model_provider", "model_slug", "task_ulid", "initial_task",
		"completion_status", "task_result", "event_timestamp",
	}
	got := KnownFieldNamesFor("cline")
	if len(got) != len(want) {
		t.Fatalf("Cline 已知字段应为 %d 个，得到 %d: %v", len(want), len(got), got)
	}
	gotSet := make(map[string]bool, len(got))
	for _, name := range got {
		gotSet[name] = true
	}
	for _, name := range want {
		if !gotSet[name] {
			t.Errorf("KnownFieldNamesFor(cline) 缺少 %s", name)
		}
	}
	for _, name := range []string{
		"hookName", "hook_name", "taskId", "task_id", "userId", "user_id",
		"attachments", "native_payload", "clineVersion", "workspaceRoots",
	} {
		if gotSet[name] {
			t.Errorf("KnownFieldNamesFor(cline) 不应包含 %s", name)
		}
	}
	// 返回副本：调用方修改不应污染注册表。
	got[0] = "tampered"
	if KnownFieldNamesFor("cline")[0] == "tampered" {
		t.Fatal("KnownFieldNamesFor 应返回副本")
	}
}

func TestScrubFieldsForCodexCoverage(t *testing.T) {
	fields := map[string]any{
		"model":     "gpt-5-codex",
		"turn_id":   "turn-1",
		"prompt":    "token sk-ant-0123456789abcdef",
		"tool_name": "Bash",
	}
	result := ScrubFieldsFor("codex", fields)

	states := map[string]CoverageState{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
	}
	if len(result.Coverage) != len(KnownFieldNamesFor("codex")) {
		t.Fatalf("覆盖率应只覆盖 Codex 已知字段，得到 %d 项", len(result.Coverage))
	}
	for _, name := range []string{"model", "turn_id", "prompt", "tool_name"} {
		if states[name] != CoverageObserved {
			t.Errorf("%s 应为 observed", name)
		}
	}
	if states["trigger"] != CoverageNotObserved {
		t.Error("缺失的 trigger 必须显式 not_observed")
	}
	if _, ok := states["scratchpad_dir"]; ok {
		t.Error("Claude Code 专属字段不应出现在 Codex 覆盖清单中")
	}
	if !strings.Contains(result.Fields["prompt"].(string), "[已脱敏:secret.api_key]") {
		t.Fatalf("Codex 字段同样需要脱敏: %v", result.Fields["prompt"])
	}
	if !detected(result, "secret.api_key") {
		t.Fatal("应记录分类匹配")
	}
}

func TestScrubFieldsMatchesClaudeProductWrapper(t *testing.T) {
	fields := map[string]any{"prompt": "hi", "permission_mode": "default"}
	got := ScrubFieldsFor("claude-code", fields)
	want := ScrubFields(fields)
	if !reflect.DeepEqual(got.Coverage, want.Coverage) {
		t.Fatalf("ScrubFields 应等价于 ScrubFieldsFor(claude-code): %v vs %v", got.Coverage, want.Coverage)
	}
	if !reflect.DeepEqual(got.Fields, want.Fields) {
		t.Fatalf("字段结果应一致: %v vs %v", got.Fields, want.Fields)
	}
}

func TestScrubFieldsWithForAppliesPolicyDetectorsPerProduct(t *testing.T) {
	// 平台策略新增的 detector 对 Codex 同样生效；字段覆盖仍只按该产品自己的
	// 字段集生成，不借用 Claude Code 的覆盖声明。
	set, err := CompileDetectorSet([]DetectorSpec{{
		Category: "custom.employee_id",
		Pattern:  `EMP-\d{6}`,
	}})
	if err != nil {
		t.Fatalf("自定义 detector 应可编译: %v", err)
	}

	codex := ScrubFieldsWithFor(set, "codex", map[string]any{
		"prompt": "员工 EMP-000123 请求访问",
		"model":  "gpt-5-codex",
	})
	if !strings.Contains(codex.Fields["prompt"].(string), "[已脱敏:custom.employee_id]") {
		t.Fatalf("Codex 字段应命中策略 detector: %v", codex.Fields["prompt"])
	}
	if !detected(codex, "custom.employee_id") {
		t.Fatal("应记录策略分类匹配")
	}
	if len(codex.Coverage) != len(KnownFieldNamesFor("codex")) {
		t.Fatalf("Codex 覆盖项应只来自 Codex 字段集，得到 %d 项", len(codex.Coverage))
	}
	for _, c := range codex.Coverage {
		if c.Path == "scratchpad_dir" || c.Path == "effort_level" {
			t.Fatalf("Claude Code 专属字段不应出现在 Codex 覆盖清单: %s", c.Path)
		}
	}

	claude := ScrubFieldsWithFor(set, "claude-code", map[string]any{"prompt": "员工 EMP-000123"})
	if !strings.Contains(claude.Fields["prompt"].(string), "[已脱敏:custom.employee_id]") {
		t.Fatalf("Claude Code 字段应命中同一策略 detector: %v", claude.Fields["prompt"])
	}
	if len(claude.Coverage) != len(KnownFieldNamesFor("claude-code")) {
		t.Fatalf("Claude Code 覆盖项数量不应被 Codex 字段集改变，得到 %d 项", len(claude.Coverage))
	}
	// ScrubFieldsWith 保持 Claude 默认包装语义。
	wrapped := ScrubFieldsWith(set, map[string]any{"prompt": "员工 EMP-000123"})
	if !reflect.DeepEqual(wrapped.Coverage, claude.Coverage) {
		t.Fatal("ScrubFieldsWith 应等价于 ScrubFieldsWithFor(claude-code)")
	}
}

func TestKnownFieldNamesForWorkBuddy(t *testing.T) {
	names := KnownFieldNamesFor("workbuddy")
	if !slices.Contains(names, "tool_input") || !slices.Contains(names, "generation_id") {
		t.Fatalf("unexpected field names: %v", names)
	}
}

// TestWorkBuddyKnownFieldNamesMatchAdapterContract 固定字段表与
// agent/internal/adapter/workbuddy/hook.go 的 KnownFieldNames 逐项、逐序一致。
func TestWorkBuddyKnownFieldNamesMatchAdapterContract(t *testing.T) {
	want := []string{
		"prompt", "tool_name", "tool_use_id", "call_id", "tool_input", "tool_response",
		"cwd", "permission_mode", "generation_id", "model", "client", "version",
		"source", "reason", "trigger", "custom_instructions", "compact_summary",
		"notification_type", "message", "agent_id", "agent_type",
		"stop_hook_active", "last_assistant_message",
	}
	if got := KnownFieldNamesFor("workbuddy"); !slices.Equal(got, want) {
		t.Fatalf("WorkBuddy 字段表应与 adapter 逐项、逐序一致:\n得到 %v\n期望 %v", got, want)
	}
}

func TestKnownDetectorCategories(t *testing.T) {
	cats := KnownDetectorCategories()
	want := map[string]bool{
		"secret.private_key":      true,
		"secret.api_key":          true,
		"secret.jwt":              true,
		"cloud.aws_access_key":    true,
		"cloud.aliyun_access_key": true,
		"cloud.github_token":      true,
		"credential.password":     true,
		"finance.iban":            true,
		"finance.crypto_wallet":   true,
		"pii.phone":               true,
		"pii.credit_card":         true,
		"pii.cn_id":               true,
		"pii.us_ssn":              true,
		"pii.passport":            true,
	}
	if len(cats) < 30 {
		t.Fatalf("内置分类数量不足: %v", cats)
	}
	for i, c := range cats {
		if !strings.HasPrefix(c, "secret.") && !strings.HasPrefix(c, "cloud.") &&
			!strings.HasPrefix(c, "credential.") && !strings.HasPrefix(c, "finance.") &&
			!strings.HasPrefix(c, "pii.") {
			t.Fatalf("出现未预期分类: %q", c)
		}
		if i > 0 && cats[i-1] > c {
			t.Fatalf("分类清单应按字典序排序: %v", cats)
		}
	}
	for c := range want {
		if !slices.Contains(cats, c) {
			t.Fatalf("缺少内置分类 %q: %v", c, cats)
		}
	}
	// 返回副本：修改结果不应影响后续调用。
	cats[0] = "tampered"
	if KnownDetectorCategories()[0] == "tampered" {
		t.Fatal("KnownDetectorCategories 应返回副本")
	}
}

func TestCursorKnownFieldNames(t *testing.T) {
	// 契约 docs/architecture/cursor-adapter-hooks.md §4.4 是唯一来源：必须且仅必须
	// 返回 normalize 实际会产生的 51 个字段，避免出现永远 not_observed 的伪覆盖项。
	want := []string{
		"agent_message", "attachments", "command", "composer_mode", "content",
		"context_tokens", "context_usage_percent", "context_window_size", "cwd",
		"description", "duration", "duration_ms", "edits", "error_message",
		"failure_type", "file_path", "final_status", "generation_id", "git_branch",
		"is_background_agent", "is_first_compaction", "is_interrupt",
		"is_parallel_worker", "loop_count", "mcp_server_name", "mcp_server_url",
		"message_count", "messages_to_compact", "model", "model_id", "model_params",
		"modified_files", "output", "parent_conversation_id", "prompt", "reason",
		"result_json", "sandbox", "status", "subagent_model", "subagent_type",
		"summary", "task", "text", "tool_call_count", "tool_input", "tool_name",
		"tool_output", "trigger", "url", "workspace_roots",
	}
	got := KnownFieldNamesFor("cursor")
	if len(got) != len(want) {
		t.Fatalf("Cursor 已知字段应为 %d 个，得到 %d: %v", len(want), len(got), got)
	}
	wantSet := make(map[string]bool, len(want))
	for _, name := range want {
		wantSet[name] = true
	}
	gotSet := make(map[string]bool, len(got))
	for _, name := range got {
		gotSet[name] = true
	}
	// 契约清单中的字段一个都不能缺。
	for _, name := range want {
		if !gotSet[name] {
			t.Errorf("KnownFieldNamesFor(cursor) 缺少 %s", name)
		}
	}
	// 同样不能多：多出来的字段会让覆盖度声称检查了 normalize 不产生的字段。
	for _, name := range got {
		if !wantSet[name] {
			t.Errorf("KnownFieldNamesFor(cursor) 不应包含 %s", name)
		}
	}
	// 原生 ID、事件名、版本、路径证据与 schema 版本不进入字段表。
	for _, excluded := range []string{
		"conversation_id", "session_id", "hook_event_name", "cursor_version",
		"user_email", "transcript_path", "agent_transcript_path",
		"tool_use_id", "tool_call_id", "subagent_id", "schema_version",
	} {
		if gotSet[excluded] {
			t.Errorf("KnownFieldNamesFor(cursor) 不应包含 %s", excluded)
		}
	}
	// 返回副本：调用方修改不应污染注册表。
	got[0] = "tampered"
	if KnownFieldNamesFor("cursor")[0] == "tampered" {
		t.Fatal("KnownFieldNamesFor 应返回副本")
	}
	// 注册 Cursor 不得改变既有产品的字段集。
	if !reflect.DeepEqual(KnownFieldNamesFor("claude-code"), KnownFieldNames) {
		t.Fatal("KnownFieldNamesFor(claude-code) 应保持 KnownFieldNames 不变")
	}
	if len(KnownFieldNamesFor("codex")) != 19 {
		t.Fatalf("Codex 已知字段应为 19 个，得到 %v", KnownFieldNamesFor("codex"))
	}
}

func mustJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHermesKnownFieldNames(t *testing.T) {
	// 契约：Hermes 字段表为 shell hook 载荷实际暴露的 32 个字段。
	want := []string{
		"prompt", "response", "tool_name", "tool_input", "tool_result",
		"command", "task_id", "turn_id", "tool_call_id", "api_request_id",
		"model", "platform", "sender_id", "parent_session_id",
		"child_session_id", "child_role", "child_goal", "child_summary",
		"child_status", "duration_ms", "status", "error_type",
		"error_message", "completed", "failed", "interrupted",
		"turn_exit_reason", "coding", "attempt", "final_response",
		"changed_paths", "cwd",
	}
	got := KnownFieldNamesFor("hermes")
	if len(got) != len(want) {
		t.Fatalf("Hermes 已知字段应为 %d 个，得到 %d: %v", len(want), len(got), got)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hermes 已知字段应为 %v，得到 %v", want, got)
	}
	// 返回副本：调用方修改不应污染注册表。
	got[0] = "tampered"
	if KnownFieldNamesFor("hermes")[0] == "tampered" {
		t.Fatal("KnownFieldNamesFor 应返回副本")
	}
	// 未知产品仍然返回 nil。
	if got := KnownFieldNamesFor("hermes-unknown"); got != nil {
		t.Fatalf("未知产品应返回 nil，得到 %v", got)
	}
}

// TestScrubURLUserinfoQuerySecretIsRedacted 是 Critical 回归：`@` 之后的查询参数
// 命中曾被 userinfo 特殊分支原样写回，导致密钥落盘且 URL 被重复拼接。
func TestScrubURLUserinfoQuerySecretIsRedacted(t *testing.T) {
	const input = "https://user:pass@example.com/fetch?api_key=sk-ant-abcdefgh12345678&x=1"
	const want = "https://user:redacted@example.com/fetch?api_key=[已脱敏:secret.api_key]&x=1"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"url": input})
	got := res.Fields["url"].(string)
	if got != want {
		t.Fatalf("URL 脱敏结果不符\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "sk-ant-abcdefgh12345678") {
		t.Fatalf("查询参数中的密钥未脱敏: %q", got)
	}
	if strings.Count(got, "example.com") != 1 || strings.Count(got, "https://") != 1 {
		t.Fatalf("URL 被重复拼接: %q", got)
	}
	if !detected(res, "secret.api_key") {
		t.Fatalf("应记录 secret.api_key: %+v", res.Detections)
	}
}

// TestScrubURLUserinfoMultipleQuerySecrets 覆盖同一字段内多个 `@` 之后的命中。
func TestScrubURLUserinfoMultipleQuerySecrets(t *testing.T) {
	const input = "https://user:pass@example.com/a?k1=sk-ant-abcdefgh12345678&k2=sk-ant-abcdefgh87654321"
	got := ScrubFieldsWith(DefaultDetectorSet(), map[string]any{"url": input}).Fields["url"].(string)
	if strings.Contains(got, "sk-ant-") {
		t.Fatalf("密钥残留: %q", got)
	}
	if strings.Count(got, "[已脱敏:secret.api_key]") != 2 {
		t.Fatalf("应替换两个密钥: %q", got)
	}
	if strings.Count(got, "example.com") != 1 || strings.Count(got, "https://") != 1 {
		t.Fatalf("URL 被重复拼接: %q", got)
	}
}

// TestScrubURLUserinfoPathHits 覆盖 userinfo 之后 path 中的命中（普通替换）。
func TestScrubURLUserinfoPathHits(t *testing.T) {
	const input = "https://user:pass@example.com/contact/alice@internal.example.org?x=1"
	got := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"url": input}).Fields["url"].(string)
	if strings.Contains(got, "alice@internal.example.org") || strings.Contains(got, "pass@") {
		t.Fatalf("path 或 userinfo 命中残留: %q", got)
	}
	if !strings.Contains(got, "redacted@example.com/contact/") {
		t.Fatalf("URL 结构未保留: %q", got)
	}
	if strings.Count(got, "[已脱敏:pii.email]") != 1 {
		t.Fatalf("path 命中应普通替换: %q", got)
	}
	if strings.Count(got, "example.com") != 1 || strings.Count(got, "https://") != 1 {
		t.Fatalf("URL 被重复拼接: %q", got)
	}
}

// TestScrubURLUserinfoPlainHitKeepsStructure 是原有场景的逐字回归。
func TestScrubURLUserinfoPlainHitKeepsStructure(t *testing.T) {
	got := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{
		"url": "https://alice:s3cret@example.com/upload",
	}).Fields["url"].(string)
	if want := "https://alice:redacted@example.com/upload"; got != want {
		t.Fatalf("URL 结构改写回归\n got: %q\nwant: %q", got, want)
	}
}

// TestScrubURLUserinfoPasswordRedactedWithoutDetectorHit 覆盖没有任何检测规则
// 命中 userinfo 的场景：URL 口令本身仍必须脱敏，不能因为规则未覆盖而落盘。
func TestScrubURLUserinfoPasswordRedactedWithoutDetectorHit(t *testing.T) {
	got := ScrubFieldsWith(DefaultDetectorSet(), map[string]any{
		"url": "https://user:pass@example.com/fetch?x=1",
	}).Fields["url"].(string)
	if want := "https://user:redacted@example.com/fetch?x=1"; got != want {
		t.Fatalf("URL userinfo 口令未脱敏\n got: %q\nwant: %q", got, want)
	}
}

// TestScrubJSONURLUserinfoQuerySecretIsRedacted 覆盖 raw 路径（native_payload.url）。
func TestScrubJSONURLUserinfoQuerySecretIsRedacted(t *testing.T) {
	raw := []byte(`{"tool_input":{"url":"https://user:pass@example.com/fetch?api_key=sk-ant-abcdefgh12345678&x=1"}}`)
	out, detections, ok := ScrubJSONWith(emailDetectorSet(t, false), raw)
	if !ok {
		t.Fatal("有效 JSON 应解析成功")
	}
	if strings.Contains(string(out), "sk-ant-abcdefgh12345678") {
		t.Fatalf("raw 中密钥残留: %s", out)
	}
	if strings.Contains(string(out), "?redacted@example.com/fetch") {
		t.Fatalf("raw 中 URL 被重复拼接: %s", out)
	}
	if !strings.Contains(string(out), "redacted@example.com/fetch?api_key=[已脱敏:secret.api_key]") {
		t.Fatalf("raw 未按预期脱敏: %s", out)
	}
	if len(detections) == 0 {
		t.Fatal("raw 应记录检测")
	}
}

// TestScrubJSONRejectsTrailingContent 确认只接受单个完整 JSON 值：尾部内容必须
// 返回 ok=false，调用方据此标 not_collected 而不是当作已检查。
func TestScrubJSONRejectsTrailingContent(t *testing.T) {
	cases := []string{
		`{"a":1}garbage`,
		`{"a":1}{"b":2}`,
		`{"a":"x"} sk-ant-abcdefgh12345678`,
		`{"a":1} true`,
	}
	for _, raw := range cases {
		out, _, ok := ScrubJSON([]byte(raw))
		if ok || out != nil {
			t.Fatalf("尾部内容必须视为无法解析并丢弃: %q -> ok=%v out=%q", raw, ok, out)
		}
		memo := NewScanMemo()
		if _, _, ok := ScrubJSONWithMemo(DefaultDetectorSet(), memo, []byte(raw)); ok {
			t.Fatalf("ScrubJSONWithMemo 也必须拒绝尾部内容: %q", raw)
		}
	}
	// 仅尾部空白仍是合法载荷。
	out, _, ok := ScrubJSON([]byte(" {\"a\":1}\n\t"))
	if !ok || len(out) == 0 {
		t.Fatalf("尾部空白不应视为多余内容: ok=%v out=%q", ok, out)
	}
}
