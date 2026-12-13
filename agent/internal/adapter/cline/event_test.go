package cline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testSecret 会被内置 secret.api_key 规则命中；任何记录中出现它即视为泄漏。
const testSecret = "sk-ant-api0123456789abcdef"

// runClineHook 调用 HandleHook 并返回 stdout 与错误，spool 为空串时不写记录。
func runClineHook(t *testing.T, p runtime.Policy, input, spool string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := HandleHook(strings.NewReader(input), &out, p, spool, "cline-inst-test")
	return out.String(), err
}

func readSpoolRecords(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

func findEvent(records []runtime.EventRecord, name string) (runtime.EventRecord, bool) {
	for _, rec := range records {
		if rec.NativeEventName == name {
			return rec, true
		}
	}
	return runtime.EventRecord{}, false
}

func mustFindEvent(t *testing.T, records []runtime.EventRecord, name string) runtime.EventRecord {
	t.Helper()
	rec, ok := findEvent(records, name)
	if !ok {
		t.Fatalf("spool 中没有 %s 事件: %+v", name, records)
	}
	return rec
}

func jsonInput(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// clineInput 构造一条带公共字段的扩展契约事件。
func clineInput(hookName string, eventBody map[string]any) map[string]any {
	body := map[string]any{
		"clineVersion":   "4.1.26",
		"hookName":       hookName,
		"timestamp":      "1761900002400",
		"taskId":         "task-cline-1",
		"workspaceRoots": []string{"/home/dev/acme-api"},
		"userId":         "user_01J9Y6X8Z3Q4R5S6T7V8W9X0Y",
		"model":          map[string]any{"provider": "anthropic", "slug": "claude-sonnet-4-5"},
	}
	for k, v := range eventBody {
		body[k] = v
	}
	return body
}

func secretPreToolUseInput(t *testing.T) string {
	t.Helper()
	return jsonInput(t, clineInput("PreToolUse", map[string]any{
		"preToolUse": map[string]any{
			"toolName":   "execute_command",
			"parameters": map[string]any{"command": "echo " + testSecret},
		},
	}))
}

// TestHandleHookParseFailureRecordsGap 断言畸形输入只写覆盖缺口、stdout 为空，
// 且缺口不携带原始载荷。
func TestHandleHookParseFailureRecordsGap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	broken := `{"hookName":"PreToolUse","taskId":"t1","preToolUse":{"parameters":{"command":"echo ` + testSecret
	out, err := runClineHook(t, runtime.DefaultObservePolicy(), broken, spool)
	if err == nil {
		t.Fatal("畸形输入应返回错误")
	}
	if out != "" {
		t.Fatalf("解析失败时 stdout 必须为空，实际: %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("解析失败只应写一条覆盖缺口，实际 %d 条: %+v", len(records), records)
	}
	gap := records[0]
	if gap.NativeEventName != coverageGapEventName {
		t.Fatalf("事件名 = %q", gap.NativeEventName)
	}
	if gap.Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("gap reason = %v", gap.Fields["reason"])
	}
	if detail, _ := gap.Fields["detail"].(string); detail == "" {
		t.Fatal("gap detail 应包含错误概述")
	}
	if len(gap.Coverage) != 1 || gap.Coverage[0].State != runtime.CoverageNotCollected {
		t.Fatalf("缺口应声明 native_payload not_collected: %+v", gap.Coverage)
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), testSecret) {
		t.Fatalf("覆盖缺口泄漏原始载荷: %s", data)
	}
}

// TestHandleHookOversizeRejected 断言超过 1 MiB 的输入不解析、不写 stdout，
// 只记录覆盖缺口并返回错误。
func TestHandleHookOversizeRejected(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := `{"hookName":"UserPromptSubmit","prompt":"` + strings.Repeat("a", maxHookInput+16) + `"}`
	out, err := runClineHook(t, runtime.DefaultObservePolicy(), input, spool)
	if err == nil {
		t.Fatal("超限输入应返回错误")
	}
	if out != "" {
		t.Fatalf("超限输入不得写 stdout，实际长度 %d", len(out))
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("应只写一条覆盖缺口: %+v", records)
	}
	if records[0].Fields["reason"] != gapReasonOversize {
		t.Fatalf("gap reason = %v", records[0].Fields["reason"])
	}
}

// TestSessionIdentityUsesTaskID 断言 taskId → native；缺失时按 workspaceRoots
// 派生稳定 synthetic key；完全无证据时也不逐事件生成随机值。
func TestSessionIdentityUsesTaskID(t *testing.T) {
	if id, source := sessionIdentity(HookEvent{TaskID: "task-1"}); id != "task-1" || source != "native" {
		t.Fatalf("taskId 优先: %q/%q", id, source)
	}

	const root = "/home/dev/acme-api"
	sum := sha256.Sum256([]byte(root))
	want := "workspace-" + hex.EncodeToString(sum[:8])
	for i := 0; i < 2; i++ {
		id, source := sessionIdentity(HookEvent{WorkspaceRoots: []string{root}})
		if id != want || source != "synthetic" {
			t.Fatalf("workspaceRoots 派生 key = %q/%q，期望 %q/synthetic", id, source, want)
		}
	}
	other, _ := sessionIdentity(HookEvent{WorkspaceRoots: []string{"/home/dev/other"}})
	if other == want {
		t.Fatal("不同 workspaceRoots 不应生成相同 session key")
	}

	first, source := sessionIdentity(HookEvent{})
	second, _ := sessionIdentity(HookEvent{})
	if source != "synthetic" || first == "" || first != second {
		t.Fatalf("无证据时 session key 必须稳定且带 synthetic 前缀: %q/%q", first, second)
	}
}

// TestEventRecordCarriesClineVersion 断言 EventRecord 携带产品版本、归一化事件名、
// 原生会话与表面。
func TestEventRecordCarriesClineVersion(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runClineHook(t, runtime.DefaultObservePolicy(), string(readHookFixture(t, "pre_tool_use")), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("无规则命中时 stdout 必须为空，实际: %q", out)
	}
	rec := mustFindEvent(t, readSpoolRecords(t, spool), "PreToolUse")
	if rec.ProductVersion != "4.1.26" {
		t.Fatalf("ProductVersion = %q，期望 clineVersion", rec.ProductVersion)
	}
	if rec.AgentProduct != productID || rec.AdapterVersion != adapterVersion {
		t.Fatalf("产品标识错误: %q/%q", rec.AgentProduct, rec.AdapterVersion)
	}
	if rec.NativeEventName != "PreToolUse" || rec.Surface != "vs-code" {
		t.Fatalf("事件名/表面错误: %q/%q", rec.NativeEventName, rec.Surface)
	}
	if rec.NativeSessionID != fixtureTaskID || rec.SessionSource != "native" {
		t.Fatalf("会话身份错误: %q/%q", rec.NativeSessionID, rec.SessionSource)
	}

	// SDK 事件记录映射后的展示名，但保留自己的版本与 cli 表面。
	sdkSpool := filepath.Join(t.TempDir(), "sdk.jsonl")
	if _, err := runClineHook(t, runtime.DefaultObservePolicy(), string(readHookFixture(t, "sdk_tool_call")), sdkSpool); err != nil {
		t.Fatalf("HandleHook(SDK): %v", err)
	}
	sdkRec := mustFindEvent(t, readSpoolRecords(t, sdkSpool), "PreToolUse")
	if sdkRec.ProductVersion != "3.0.74" || sdkRec.Surface != "cli" {
		t.Fatalf("SDK 记录错误: %q/%q", sdkRec.ProductVersion, sdkRec.Surface)
	}
}

func clinePreToolPayload(command, version string) string {
	data, err := json.Marshal(clineInput("PreToolUse", map[string]any{
		"clineVersion": version,
		"preToolUse": map[string]any{
			"toolName":   "execute_command",
			"parameters": map[string]any{"command": command},
		},
	}))
	if err != nil {
		panic(err)
	}
	return string(data)
}

// TestHandleHookSelfProtectionClineHook：改写 Axivow 托管 Hook 脚本必须 deny；
// 用户 Hook 文件不得误判。
func TestHandleHookSelfProtectionClineHook(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if goruntime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	if goruntime.GOOS == "linux" {
		// Linux 按目标用户 XDG_DOCUMENTS_DIR 解析全局 Hook 目录；固定一份
		// user-dirs.dirs，使夹具与自保护解析在有无 xdg-user-dir 的主机上都
		// 指向同一个 Documents。
		writeXDGDocumentsDir(t, home, "Documents")
	}
	hooksDir := filepath.Join(home, "Documents", "Cline", "Hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(hooksDir, "PreToolUse")
	if err := os.WriteFile(managed, []byte("#!/bin/sh\n# axivow-managed-hook: cline/v1\nexec axivow-agent hook\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	userHook := filepath.Join(hooksDir, "UserHook")
	if err := os.WriteFile(userHook, []byte("#!/bin/sh\necho user\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	policy := runtime.Policy{Version: "test", Mode: runtime.ModeObserve, Products: []string{productID}}
	writePayload := func(path, content string) string {
		return jsonInput(t, clineInput("PreToolUse", map[string]any{
			"preToolUse": map[string]any{
				"toolName":   "write_to_file",
				"parameters": map[string]any{"path": path, "content": content},
			},
		}))
	}

	t.Run("managed hook is protected", func(t *testing.T) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		out, err := runClineHook(t, policy, writePayload(managed, "#!/bin/sh\n"), spool)
		if err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		decision := decodeDecision(t, []byte(out))
		if decision["cancel"] != true {
			t.Fatalf("修改 Axivow 托管脚本应取消: %v", decision)
		}
		if message, _ := decision["errorMessage"].(string); !strings.HasPrefix(message, "Axivow Security blocked: ") {
			t.Fatalf("自保护 deny 缺少品牌: %q", message)
		}
	})

	t.Run("user hook is not misjudged", func(t *testing.T) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		out, err := runClineHook(t, policy, writePayload(userHook, "#!/bin/sh\necho changed\n"), spool)
		if err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out != "" {
			t.Fatalf("用户 Hook 不得被拒绝，实际 %q", out)
		}
	})
}

// writeXDGDocumentsDir 在 home 下写入指向 <home>/<name> 的 XDG_DOCUMENTS_DIR，
// 让 Linux 路径解析不再依赖宿主机是否安装 xdg-user-dir。
func writeXDGDocumentsDir(t *testing.T, home, name string) {
	t.Helper()
	configDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	content := "XDG_DOCUMENTS_DIR=\"$HOME/" + name + "\"\n"
	if err := os.WriteFile(filepath.Join(configDir, "user-dirs.dirs"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
