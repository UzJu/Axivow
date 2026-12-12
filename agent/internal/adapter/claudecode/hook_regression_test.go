package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func hookEventJSON(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码 Hook 输入失败: %v", err)
	}
	return data
}

// 自保护必须在 DLP 截断（64 KiB）之前看到完整 command：1 MiB 输入上限内、
// 前缀被大量注释填充时，尾部的删除命令仍必须被拒绝；短命令同样拒绝，普通
// 命令放行。未脱敏的完整 command 不得写入 spool。
func TestPreToolUseSelfProtectionSeesCommandBeyondDLPTruncation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")

	longCommand := "#" + strings.Repeat("x", 70<<10) + "\nrm -rf ~/.axivow"
	input := hookEventJSON(t, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      "s1",
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": longCommand},
		"cwd":             cwd,
	})
	var out bytes.Buffer
	var diagnostics bytes.Buffer
	prevWriter := hookErrorWriter
	hookErrorWriter = &diagnostics
	t.Cleanup(func() { hookErrorWriter = prevWriter })
	if err := HandleHook(bytes.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if strings.Contains(diagnostics.String(), "rm -rf ~/.axivow") {
		t.Fatalf("stderr 不得包含未脱敏命令: %q", diagnostics.String())
	}
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Fatalf("超长前缀后的删除命令必须被拒绝，输出: %q", out.String())
	}
	spoolData, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	if strings.Contains(string(spoolData), "rm -rf ~/.axivow") {
		t.Fatal("未脱敏的完整 command 不得写入 spool")
	}
	if !strings.Contains(string(spoolData), "已截断") {
		t.Fatal("超长 command 应带截断标记")
	}
}

func TestPreToolUseSelfProtectionShortCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	event := func(command string) string {
		data := hookEventJSON(t, map[string]any{
			"hook_event_name": "PreToolUse",
			"session_id":      "s1",
			"tool_name":       "Bash",
			"tool_input":      map[string]any{"command": command},
			"cwd":             cwd,
		})
		var out bytes.Buffer
		if err := HandleHook(bytes.NewReader(data), &out, runtime.DefaultObservePolicy(), "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		return out.String()
	}
	if got := event("rm -rf ~/.axivow"); !strings.Contains(got, `"permissionDecision":"deny"`) {
		t.Fatalf("短删除命令必须被拒绝，输出: %q", got)
	}
	if got := event("echo hi"); got != "" {
		t.Fatalf("普通命令应放行，输出: %q", got)
	}
}

// ConfigChange 的原生 file_path 必须进入规范化字段，并使 Axivow 自有配置的
// 改写命中自保护；普通用户文件不命中。
func TestConfigChangeFilePathNormalizedAndProtected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	input := hookEventJSON(t, map[string]any{
		"hook_event_name": "ConfigChange",
		"session_id":      "s1",
		"file_path":       "/etc/axivow/agent.yaml",
	})
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if !strings.Contains(out.String(), `"decision":"block"`) {
		t.Fatalf("改写 Axivow 配置必须被阻断，输出: %q", out.String())
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil || len(records) == 0 {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	if got := records[0].Fields["file_path"]; got != "/etc/axivow/agent.yaml" {
		t.Fatalf("ConfigChange file_path 未规范化: %#v", records[0].Fields)
	}

	benign := hookEventJSON(t, map[string]any{
		"hook_event_name": "ConfigChange",
		"session_id":      "s2",
		"file_path":       filepath.Join(dir, "user-config.json"),
	})
	out.Reset()
	if err := HandleHook(bytes.NewReader(benign), &out, runtime.DefaultObservePolicy(), "", "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("普通用户配置不应命中自保护，输出: %q", out.String())
	}
}

// Hook 进程只写 O(1) 的 hook 类记录，不在同步预算内枚举进程表。
func TestHandleHookRecordsHookPIDWithoutResolution(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	input := `{"hook_event_name":"UserPromptSubmit","session_id":"sess-pid","prompt":"hi"}`
	if err := HandleHook(strings.NewReader(input), &bytes.Buffer{}, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	rec, err := runtime.LoadSessionPID(dir, "sess-pid")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != os.Getpid() || rec.PIDKind != runtime.PIDKindHook {
		t.Fatalf("Hook 进程记录不符: %+v", rec)
	}
	if rec.LastResolveFailedAt != nil {
		t.Fatalf("Hook 路径不应尝试解析客户端进程: %+v", rec)
	}
}

// spool 写入失败必须写到 stderr，且只包含错误摘要、不含载荷；决策不受影响。
func TestHookReportsSpoolWriteFailureWithoutPayload(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := os.Mkdir(spool, 0o700); err != nil {
		t.Fatal(err)
	}

	var errs bytes.Buffer
	prevWriter := hookErrorWriter
	hookErrorWriter = &errs
	prevLog := lastSpoolErrorLog.Load()
	lastSpoolErrorLog.Store(0)
	t.Cleanup(func() {
		hookErrorWriter = prevWriter
		lastSpoolErrorLog.Store(prevLog)
	})

	const marker = "spool-marker-9f3a"
	input := hookEventJSON(t, map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": "echo " + marker},
	})
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("spool 写入失败不得改变 Hook 结果: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("spool 写入失败不得产生决策: %q", out.String())
	}
	if !strings.Contains(errs.String(), "写入失败") {
		t.Fatalf("应报告 spool 写入失败，stderr: %q", errs.String())
	}
	if strings.Contains(errs.String(), marker) {
		t.Fatalf("stderr 不得包含载荷内容: %q", errs.String())
	}
}
