package agentclients_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

const model = "axivow-local-test"
const markerText = "axivow-client-marker"
const toolCallID = "call_axivow_marker"
const testPrompt = "Use the scripted tool once, then finish the test."

var versionPattern = regexp.MustCompile(`\bv?(\d+\.\d+\.\d+(?:-[a-zA-Z0-9.\-]+)?)\b`)

type clientRun struct {
	product  string
	version  string
	command  string
	prefix   []string
	agent    string
	home     string
	settings string
	config   string
	spool    string
	marker   string
	env      []string
}

func startClientRun(t *testing.T, protected bool) *clientRun {
	t.Helper()
	product := os.Getenv("AXIVOW_TEST_PRODUCT")
	if product == "" {
		t.Skip("请通过 agent-version-matrix.py 在专用 VM 中运行真实客户端")
	}
	switch product {
	case "codex", "hermes", "openclaw", "deepseek-harness", "kilocode", "workbuddy", "qoder", "qoder-cn", "cline":
	default:
		t.Fatalf("未注册的产品 %q", product)
	}
	entry := os.Getenv("AXIVOW_TEST_CLIENT_BIN")
	version := os.Getenv("AXIVOW_TEST_CLIENT_VERSION")
	if !filepath.IsAbs(entry) || version == "" {
		t.Fatal("版本矩阵需要客户端绝对路径和预期版本")
	}
	base := t.TempDir()
	home := filepath.Join(base, "home")
	state := filepath.Join(base, "state")
	for _, path := range []string{home, state, filepath.Join(home, ".axivow")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Hermes 等客户端可能在进程退出后异步落盘。先于 t.TempDir 的清理重试删除，
	// 避免 ENOTEMPTY 把已通过的功能断言标成失败。
	t.Cleanup(func() {
		for attempt := 0; attempt < 20; attempt++ {
			if err := os.RemoveAll(home); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	run := &clientRun{
		product: product, version: version, command: entry, agent: harness.BuildAgent(t), home: home,
		config: filepath.Join(base, "agent.yaml"), spool: filepath.Join(state, "events.jsonl"),
		marker: filepath.Join(home, "marker.txt"),
		env:    harness.IsolatedEnv(t, home, filepath.Join(home, ".claude")),
	}
	if protected {
		// An uncreated configuration file in the synthetic HOME. The same tool
		// used in the observation case would create it if the Hook allowed it.
		run.marker = filepath.Join(home, ".axivow", "agent.yaml")
	}
	switch filepath.Ext(entry) {
	case ".js", ".mjs", ".cjs":
		node, err := exec.LookPath("node")
		if err != nil {
			t.Fatal(err)
		}
		run.command, run.prefix = node, []string{entry}
	}
	for name, value := range map[string]string{
		"OPENAI_API_KEY": "axivow-local-test-only", "CODEX_HOME": filepath.Join(home, ".codex"),
		"HERMES_HOME": filepath.Join(home, ".hermes"), "OPENCLAW_STATE_DIR": filepath.Join(home, ".openclaw"),
		"OPENCLAW_CONFIG_PATH":     filepath.Join(home, ".openclaw", "openclaw.json"),
		"OPENCLAW_DISABLE_BONJOUR": "1", "OPENCLAW_NO_RESPAWN": "1",
		"DSH_HOME": filepath.Join(home, ".dsh"), "XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_STATE_HOME": filepath.Join(home, ".local", "state"), "OPENCODE_DISABLE_MODELS_DEV_FETCH": "1",
		"OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_DEFAULT_PLUGINS": "1", "OPENCODE_DISABLE_LSP_DOWNLOAD": "1",
		// Kilo 在回合前后访问遥测与云服务；专用 VM 到这些域名的连接会
		// 每次等待约 10 秒并重试，单个回合可超过 2 分钟。关掉遥测并把云
		// 端点指向本机死端口，让请求立即失败；本地 fake provider 不受影响。
		"DO_NOT_TRACK":            "1",
		"KILO_API_URL":            "http://127.0.0.1:1",
		"KILO_AI_GATEWAY_URL":     "http://127.0.0.1:1",
		"KILO_AUTO_ROUTING_URL":   "http://127.0.0.1:1",
		"KILO_SESSION_INGEST_URL": "http://127.0.0.1:1",
		"QODER_CONFIG_DIR":        filepath.Join(home, ".qoder"), "QODERCN_CONFIG_DIR": filepath.Join(home, ".qoder-cn"),
	} {
		run.env = harness.SetEnv(run.env, name, value)
	}
	if product == "cline" {
		// CLI 安装器通过 PATH 探测 `cline`，并按 `cline --version` 判定版本；
		// 测试必须把被测入口所在目录放进 PATH。
		run.env = harness.SetEnv(run.env, "PATH", filepath.Dir(entry)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	stdout, stderr, err := run.cli(t, "--version")
	match := versionPattern.FindStringSubmatch(stdout)
	if err != nil || len(match) < 2 || match[1] != version {
		t.Fatalf("%s 预期版本 %s，实际 stdout=%q stderr=%q err=%v", product, version, stdout, stderr, err)
	}
	integration := "  " + strings.ReplaceAll(product, "-", "_") + ":\n    enabled: true\n"
	switch product {
	case "openclaw":
		integration = "  openclaw: {}\n"
	case "cline":
		integration = "  cline:\n    enabled: true\n"
	case "deepseek-harness":
		integration = fmt.Sprintf("  deepseek_harness:\n    enabled: true\n    home: %q\n    profile: headless\n    trust_control_points: true\n",
			filepath.Join(home, ".dsh"))
	}
	config := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
integrations:
%s`, filepath.Join(base, "identity"), filepath.Join(state, "policy.json"), run.spool, integration)
	harness.WriteFile(t, run.config, config, 0o600)
	return run
}

func (run *clientRun) cli(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	return harness.RunCmd(t, run.home, run.env, "", run.command, append(append([]string{}, run.prefix...), args...)...)
}

func (run *clientRun) manage(t *testing.T, action string) {
	t.Helper()
	args := []string{action, "--agent", run.product, "--config", run.config}
	if run.settings != "" {
		args = append(args, "--settings", run.settings)
	}
	stdout, stderr, err := harness.RunCmd(t, run.home, run.env, "", run.agent, args...)
	if err != nil || strings.Contains(stderr, "cannot read config") {
		t.Fatalf("Axivow %s %s: %v\n%s\n%s", action, run.product, err, stdout, stderr)
	}
	t.Logf("Axivow %s %s: %s %s", action, run.product, strings.TrimSpace(stdout), strings.TrimSpace(stderr))
}

func TestClientObserveRoundTrip(t *testing.T) {
	runClientCase(t, false)
}

func TestClientBlockPreToolUse(t *testing.T) {
	runClientCase(t, true)
}

func TestClientIntegrationInstall(t *testing.T) {
	product := os.Getenv("AXIVOW_TEST_PRODUCT")
	if product != "qoder" && product != "qoder-cn" {
		t.Skip("Qoder 安装/卸载用例只在对应的真实版本矩阵中运行")
	}
	run := startClientRun(t, false)
	run.settings = filepath.Join(run.home, "."+run.product, "settings.json")
	harness.WriteFile(t, run.settings, `{"env":{"AXIVOW_FIXTURE":"preserve"}}`+"\n", 0o600)
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(run.settings)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte(`"AXIVOW_FIXTURE"`)) {
			t.Fatal("用户配置未保留")
		}
		return data
	}
	run.manage(t, "install")
	run.auditHooks(t)
	data := read()
	if !bytes.Contains(data, []byte(`"PreToolUse"`)) || !bytes.Contains(data, []byte("--managed-by")) {
		t.Fatalf("该版本未安装 Axivow PreToolUse Hook: %s", data)
	}
	run.manage(t, "uninstall")
	if data := read(); bytes.Contains(data, []byte("--managed-by")) {
		t.Fatalf("卸载后仍保留 Axivow Hook: %s", data)
	}
}

func runClientCase(t *testing.T, protected bool) {
	t.Helper()
	run := startClientRun(t, protected)
	if run.product == "qoder" || run.product == "qoder-cn" {
		t.Skip("真实模型回合需要 Qoder 服务认证；该版本矩阵验证安装和卸载")
	}
	event, tool, input := run.tool(t)
	script := fakellm.Script{Model: model, Turns: []fakellm.Turn{
		{Tool: &fakellm.ToolCall{ID: toolCallID, Name: tool, Input: input}},
		{Text: "AXIVOW_TEST_DONE"},
	}}
	if run.product == "codex" {
		script.Model = "gpt-5"
		script.SelectTool = codexTool
	}
	if run.product == "deepseek-harness" {
		script.Model = "deepseek-flash"
	}
	server, err := fakellm.Start(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	args := run.configure(t, server.URL())
	run.manage(t, "install")
	if run.product == "codex" {
		if _, err := os.Stat(run.settings); err != nil {
			t.Fatalf("临时 CODEX_HOME 没有用户级 hooks.json；若 VM 已有系统托管 Hook，请在干净 VM 或私有挂载命名空间运行: %v", err)
		}
	}
	run.auditHooks(t)
	stdout, stderr, err := run.cli(t, args...)
	t.Logf("%s %s stdout:\n%s\nstderr:\n%s", run.product, run.version, stdout, stderr)
	if run.product == "codex" {
		requests := server.Requests()
		if len(requests) > 0 {
			var tools struct {
				Tools []struct {
					Name string `json:"name"`
					Type string `json:"type"`
				}
			}
			if json.Unmarshal(requests[0].Body, &tools) == nil {
				names := make([]string, 0, len(tools.Tools))
				for _, item := range tools.Tools {
					names = append(names, item.Type+":"+item.Name)
				}
				t.Logf("Codex tools: %v", names)
			}
		}
		for _, request := range server.Requests() {
			var body struct{ Input []json.RawMessage }
			if json.Unmarshal(request.Body, &body) == nil {
				for _, item := range body.Input {
					if bytes.Contains(item, []byte(`"function_call_output"`)) {
						t.Logf("Codex tool result: %s", item)
					}
				}
			}
		}
	}
	if err != nil {
		t.Fatalf("%s %s: %v\nstdout:\n%s\nstderr:\n%s", run.product, run.version, err, stdout, stderr)
	}
	// OpenClaw 2026.4.15 把回合结果 JSON 写到 stderr，较新版本写 stdout，
	// 两个通道都接受；模型回合必须以收尾文本完成为准。
	if !strings.Contains(stdout, "AXIVOW_TEST_DONE") && !strings.Contains(stderr, "AXIVOW_TEST_DONE") {
		// Cline CLI 对 tool_call 的 cancel:true 会中止整轮（run_aborted），不会
		// 像其他客户端那样把拒绝作为工具结果回传给模型；受保护用例只要求
		// 拒绝记录与副作用缺失，不要求模型收尾。
		if run.product != "cline" || !protected {
			t.Fatalf("%s 模型回合未完成\nstdout:\n%s\nstderr:\n%s", run.product, stdout, stderr)
		}
	}
	records := run.records(t)
	t.Logf("%s %s native events: %v", run.product, run.version, eventNames(records))
	verifyAdditionalHooks(t, run, records, protected)
	if protected && run.product == "deepseek-harness" {
		event = "tools/pre-execute"
	}
	observed := findEvent(t, records, event, "")
	toolName, _ := observed.Fields["tool_name"].(string)
	if observed.SessionID == "" || toolName == "" || observed.ID == "" {
		t.Fatalf("工具事件缺少来源: %+v", observed)
	}
	if protected {
		if _, err := os.Stat(run.marker); !os.IsNotExist(err) {
			t.Fatalf("受保护的测试文件被写入（stat err=%v）", err)
		}
		denial := findEvent(t, records, "AxivowPolicyDecision", "self-protection")
		if denial.Fields["action"] != "denied" || denial.Fields["target_event_id"] != observed.ID {
			t.Fatalf("Axivow 未记录同步拒绝: %+v", denial.Fields)
		}
		if run.product == "cline" {
			// cancel:true 中止整轮，客户端不会再向模型回传工具结果。
			return
		}
	} else {
		value, err := os.ReadFile(run.marker)
		if err != nil || !strings.Contains(string(bytes.ReplaceAll(value, []byte{0}, nil)), markerText) {
			t.Fatalf("工具没有写出标记文件: err=%v, data=%q\n%s\n%s", err, value, stdout, stderr)
		}
	}
	if run.product == "openclaw" {
		id, _ := observed.Fields["tool_call_id"].(string)
		for _, record := range records {
			if record.Event != "after_tool_call" || record.SessionID != observed.SessionID || id == "" || record.Fields["tool_call_id"] != id {
				continue
			}
			failure, _ := record.Fields["error"].(string)
			deniedReason, _ := record.Fields["tool_denied_reason"].(string)
			if (!protected && failure == "" && deniedReason == "") ||
				(protected && strings.Contains(failure+deniedReason, "Axivow Security")) {
				return
			}
			t.Logf("OpenClaw after_tool_call: error=%q denied_reason=%q", failure, deniedReason)
		}
	}
	for _, request := range server.Requests() {
		if run.product == "openclaw" && openClawToolResult(request.Body, run.marker, protected) {
			return
		}
		if bytes.Contains(request.Body, []byte(toolCallID)) &&
			(bytes.Contains(request.Body, []byte(`"function_call_output"`)) || bytes.Contains(request.Body, []byte(`"tool_call_id"`)) ||
				bytes.Contains(request.Body, []byte(`"tool_result"`))) {
			if !protected || bytes.Contains(request.Body, []byte("Axivow Security")) {
				return
			}
		}
	}
	t.Fatal("客户端没有向假模型回传预期的工具结果")
}

// OpenClaw can rewrite provider call IDs. Match the returned result to the
// assistant tool call that names our fixture path, using the client's own ID.
func openClawToolResult(body []byte, marker string, protected bool) bool {
	var request struct {
		Messages []struct {
			Role       string
			ToolCallID string `json:"tool_call_id"`
			Content    json.RawMessage
			ToolCalls  []struct {
				ID       string
				Function struct{ Name, Arguments string }
			} `json:"tool_calls"`
		}
	}
	if json.Unmarshal(body, &request) != nil {
		return false
	}
	callIDs := map[string]bool{}
	for _, message := range request.Messages {
		for _, call := range message.ToolCalls {
			var args struct{ Path string }
			if call.Function.Name == "write" && json.Unmarshal([]byte(call.Function.Arguments), &args) == nil &&
				filepath.Clean(args.Path) == filepath.Clean(marker) {
				callIDs[call.ID] = true
			}
		}
		if message.Role == "tool" && message.ToolCallID != "" && callIDs[message.ToolCallID] &&
			(!protected || bytes.Contains(message.Content, []byte("Axivow Security"))) {
			return true
		}
	}
	return false
}

type clientEvent struct {
	ID        string         `json:"event_id"`
	Product   string         `json:"agent_product"`
	Event     string         `json:"native_event_name"`
	SessionID string         `json:"session_id"`
	Fields    map[string]any `json:"fields"`
}

func (run *clientRun) records(t *testing.T) []clientEvent {
	t.Helper()
	data, err := os.ReadFile(run.spool)
	if err != nil {
		t.Fatalf("客户端未写出 Axivow 事件队列: %v", err)
	}
	var records []clientEvent
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var event clientEvent
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("无法读取事件队列: %v", err)
		}
		if event.Product == run.product {
			records = append(records, event)
		}
	}
	return records
}

func eventNames(records []clientEvent) []string {
	seen := map[string]bool{}
	names := make([]string, 0, len(records))
	for _, record := range records {
		if seen[record.Event] {
			continue
		}
		seen[record.Event] = true
		names = append(names, record.Event)
	}
	return names
}

func findEvent(t *testing.T, records []clientEvent, event, rule string) clientEvent {
	t.Helper()
	for _, record := range records {
		if record.Event == event && (rule == "" || record.Fields["rule_id"] == rule) {
			return record
		}
	}
	var names []string
	for _, record := range records {
		names = append(names, record.Event)
	}
	t.Fatalf("队列缺少事件 %q（rule=%q），已有事件 %v", event, rule, names)
	return clientEvent{}
}
