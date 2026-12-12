//go:build !windows

package agentclients_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// TestOpenClawGatewayLifecycle 通过本地 Gateway 覆盖会话级事件：
// session_start、before/after_compaction 与 session_end。CLI 单回合与
// --local 路径不创建会话记录，无法产生这些事件。
func TestOpenClawGatewayLifecycle(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "openclaw" {
		t.Skip("OpenClaw Gateway 生命周期用例只在 openclaw 版本矩阵中运行")
	}
	t.Run("gateway-session", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startOpenClawFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{
				{Tool: &fakellm.ToolCall{ID: toolCallID, Name: "write", Input: openClawWriteInput(t, run)}},
				{Text: "AXIVOW_OPENCLAW_GATEWAY_DONE"},
				{Text: "AXIVOW_OPENCLAW_SUMMARY"},
			},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		port := freeTCPPort(t)
		setOpenClawGatewayPort(t, run, port)
		startOpenClawGateway(t, run, port)

		const sessionKey = "agent:main:axivow-gw"
		stdout, stderr, err := run.cli(t, "agent", "--session-key", sessionKey,
			"--message", testPrompt, "--timeout", "75", "--json")
		if err != nil || !strings.Contains(stdout, "AXIVOW_OPENCLAW_GATEWAY_DONE") {
			t.Fatalf("OpenClaw 网关回合未完成: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		key := openClawSessionKey(t, run, sessionKey)
		compact, compactErr, _ := run.cli(t, "sessions", "compact", key, "--json", "--timeout", "60000")
		t.Logf("OpenClaw compact (err=%v):\n%s", compactErr, compact)
		deleted, deleteErr, _ := run.cli(t, "sessions", "delete", key, "--yes", "--json", "--timeout", "60000")
		t.Logf("OpenClaw delete (err=%v):\n%s", deleteErr, deleted)
		records := run.records(t)
		t.Logf("OpenClaw gateway native events: %v", eventNames(records))
		for _, event := range []string{
			"session_start", "before_agent_run", "llm_input", "before_tool_call",
			"after_tool_call", "llm_output", "agent_end", "before_compaction",
			"after_compaction", "session_end",
		} {
			findEvent(t, records, event, "")
		}
		start := findEvent(t, records, "session_start", "")
		end := findEvent(t, records, "session_end", "")
		if start.SessionID == "" || start.SessionID != end.SessionID {
			t.Fatalf("session_start/session_end 缺少同一会话关联: %q, %q", start.SessionID, end.SessionID)
		}
	})

	t.Run("a2a-message", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startOpenClawFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{{Text: "AXIVOW_OPENCLAW_A2A_DONE"}},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		port := freeTCPPort(t)
		const token = "axivow-a2a-test-token"
		updateOpenClawConfig(t, run, func(config map[string]any) {
			gateway, _ := config["gateway"].(map[string]any)
			if gateway == nil {
				gateway = map[string]any{}
			}
			gateway["port"] = port
			gateway["mode"] = "local"
			config["gateway"] = gateway
			channels, _ := config["channels"].(map[string]any)
			if channels == nil {
				channels = map[string]any{}
			}
			channels["a2a"] = map[string]any{
				"enabled": true,
				"peers":   map[string]any{"axivow": map[string]any{"token": token}},
			}
			config["channels"] = channels
		})
		startOpenClawGateway(t, run, port)
		waitForOpenClawA2A(t, port)

		var reply string
		var err error
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			reply, err = sendOpenClawA2A(port, token, testPrompt)
			if err != nil || strings.Contains(reply, "AXIVOW_OPENCLAW_A2A_DONE") {
				break
			}
			time.Sleep(2 * time.Second)
		}
		if err != nil || !strings.Contains(reply, "AXIVOW_OPENCLAW_A2A_DONE") {
			t.Fatalf("OpenClaw A2A 回合未完成: %v\n%s", err, reply)
		}
		records := waitForOpenClawEvents(t, run, "message_received")
		t.Logf("OpenClaw A2A native events: %v", eventNames(records))
		received := findEvent(t, records, "message_received", "")
		if content, _ := received.Fields["content"].(string); !strings.Contains(content, testPrompt) {
			t.Fatalf("message_received 未记录入站正文: %+v", received.Fields)
		}
	})

	t.Run("a2a-outbound", func(t *testing.T) {
		run := startClientRun(t, false)
		run.configure(t, "http://127.0.0.1:1")
		peer := startOpenClawA2APeer(t)
		updateOpenClawConfig(t, run, func(config map[string]any) {
			channels, _ := config["channels"].(map[string]any)
			if channels == nil {
				channels = map[string]any{}
			}
			channels["a2a"] = map[string]any{
				"enabled": true,
				"peers": map[string]any{"axivowpeer": map[string]any{
					"token": "axivow-inbound-token", "url": peer + "/a2a/v1", "outboundToken": "axivow-outbound-token",
				}},
			}
			config["channels"] = channels
		})
		run.manage(t, "install")
		run.auditHooks(t)
		port := freeTCPPort(t)
		setOpenClawGatewayPort(t, run, port)
		startOpenClawGateway(t, run, port)
		stdout, stderr, err := run.cli(t, "gateway", "call", "send", "--port", strconv.Itoa(port),
			"--params", `{"channel":"a2a","to":"a2a:axivowpeer","message":"AXIVOW_OUTBOUND","idempotencyKey":"axivow-rpc-1"}`,
			"--json")
		t.Logf("OpenClaw A2A outbound (err=%v):\n%s\n%s", err, stdout, stderr)
		records := waitForOpenClawEvents(t, run, "message_sent")
		t.Logf("OpenClaw A2A outbound native events: %v", eventNames(records))
		sent := findEvent(t, records, "message_sent", "")
		if success, ok := sent.Fields["success"].(bool); !ok || !success {
			t.Fatalf("message_sent 未记录成功投递: %+v", sent.Fields)
		}
	})

	t.Run("subagent", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startOpenClawFixture(t, fakellm.Script{
			Model: model,
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				if seq == 0 {
					return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "call_spawn", Name: "sessions_spawn",
						Input: encode(t, map[string]any{
							"task":  "reply with AXIVOW_CHILD_DONE",
							"label": "axivow child",
						})}}, true
				}
				return fakellm.Turn{Text: "AXIVOW_OPENCLAW_SUBAGENT_DONE"}, true
			},
		})
		run.configure(t, server.URL())
		updateOpenClawConfig(t, run, func(config map[string]any) {
			tools, _ := config["tools"].(map[string]any)
			if tools == nil {
				tools = map[string]any{}
			}
			allow, _ := tools["allow"].([]any)
			tools["allow"] = append(allow, "sessions_spawn", "sessions_yield")
			tools["toolSearch"] = false
			config["tools"] = tools
		})
		run.manage(t, "install")
		run.auditHooks(t)
		port := freeTCPPort(t)
		setOpenClawGatewayPort(t, run, port)
		startOpenClawGateway(t, run, port)

		stdout, stderr, err := run.cli(t, "agent", "--session-key", "agent:main:axivow-sub",
			"--message", testPrompt, "--timeout", "75", "--json")
		if err != nil || !strings.Contains(stdout, "AXIVOW_OPENCLAW_SUBAGENT_DONE") {
			t.Fatalf("OpenClaw 子代理回合未完成: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		records := waitForOpenClawEvents(t, run, "subagent_spawned", "subagent_ended")
		t.Logf("OpenClaw subagent native events: %v", eventNames(records))
		spawned := findEvent(t, records, "subagent_spawned", "")
		ended := findEvent(t, records, "subagent_ended", "")
		childKey, _ := spawned.Fields["child_session_key"].(string)
		if childKey == "" || childKey != ended.Fields["target_session_key"] {
			t.Fatalf("子代理事件缺少同一子会话关联: %+v, %+v", spawned.Fields, ended.Fields)
		}
	})
}

// sendOpenClawA2A 通过 A2A JSON-RPC 向本地 Gateway 发送一条入站消息并返回回复文本。
func sendOpenClawA2A(port int, token, text string) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "axivow-request-1", "method": "SendMessage",
		"params": map[string]any{"message": map[string]any{
			"messageId": "axivow-message-1", "role": "ROLE_USER",
			"parts": []any{map[string]any{"text": text}},
		}},
	})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/a2a/v1", port), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 120 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// startOpenClawA2APeer 启动最小 A2A 对端，接收 OpenClaw 出站消息并返回已完成任务。
func startOpenClawA2APeer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var envelope struct {
			ID json.RawMessage `json:"id"`
		}
		body, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(body, &envelope)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"jsonrpc":"2.0","id":` + string(envelope.ID) +
			`,"result":{"task":{"id":"peer-task-1","contextId":"peer-context-1",` +
			`"status":{"state":"TASK_STATE_COMPLETED"},` +
			`"artifacts":[{"artifactId":"peer-artifact-1","parts":[{"text":"peer ok"}]}]}}}`))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return "http://" + listener.Addr().String()
}

// waitForOpenClawA2A 等待 Gateway 的 A2A 路由挂载完成：TCP 端口先于插件就绪。
func waitForOpenClawA2A(t *testing.T, port int) {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/.well-known/agent-card.json", port)
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get(url)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("OpenClaw A2A Agent Card 未在超时内可用: %s", url)
}

// waitForOpenClawEvents 轮询 spool，等待子代理等异步收尾事件落盘。
func waitForOpenClawEvents(t *testing.T, run *clientRun, want ...string) []clientEvent {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(run.spool); err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("队列文件未出现: %v", err)
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}
		records := run.records(t)
		present := eventNames(records)
		seen := map[string]bool{}
		for _, name := range present {
			seen[name] = true
		}
		missing := ""
		for _, name := range want {
			if !seen[name] {
				missing = name
				break
			}
		}
		if missing == "" {
			return records
		}
		if time.Now().After(deadline) {
			t.Fatalf("队列缺少事件 %q，已有事件 %v", missing, present)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// openClawSessionKey 从 sessions list 输出中确认会话键存在。
func openClawSessionKey(t *testing.T, run *clientRun, expected string) string {
	t.Helper()
	stdout, stderr, err := run.cli(t, "sessions", "list", "--all-agents", "--json", "--limit", "all")
	t.Logf("OpenClaw sessions list (err=%v):\n%s\n%s", err, stdout, stderr)
	if strings.Contains(stdout, expected) {
		return expected
	}
	for _, line := range strings.Split(stdout, "\n") {
		if !strings.Contains(line, "axivow-gw") {
			continue
		}
		for _, field := range []string{"key", "sessionKey", "session_key"} {
			needle := `"` + field + `":"`
			at := strings.Index(line, needle)
			if at < 0 {
				continue
			}
			rest := line[at+len(needle):]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				return rest[:end]
			}
		}
	}
	return expected
}

func startOpenClawGateway(t *testing.T, run *clientRun, port int) {
	t.Helper()
	cmd := exec.Command(run.command, append(append([]string{}, run.prefix...),
		"gateway", "run", "--force", "--port", strconv.Itoa(port))...)
	cmd.Dir = run.home
	cmd.Env = run.env
	logPath := run.spool + ".gateway.log"
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
	})
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	data, _ := os.ReadFile(logPath)
	t.Fatalf("OpenClaw Gateway 未在超时内监听 %d:\n%s", port, data)
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}
