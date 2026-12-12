package agentclients_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// TestKiloLifecycleHooks 通过 Kilo 原生 serve/attach 运行表面触发插件事件。
// kilo run 的单进程模式只经过工具流水线；session.*、permission.*、
// chat.message 与服务端总线事件需要 headless server。
func TestKiloLifecycleHooks(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "kilocode" {
		t.Skip("Kilo 生命周期用例只在 kilocode 版本矩阵中运行")
	}
	t.Run("serve-roundtrip", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startKiloFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{
				{Tool: &fakellm.ToolCall{ID: toolCallID, Name: "write", Input: kiloWriteInput(t, run)}},
				{Text: "AXIVOW_KILO_DONE"},
			},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		baseURL := startKiloServer(t, run)
		stdout, stderr, err := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", testPrompt)
		if err != nil || !bytes.Contains([]byte(stdout), []byte("AXIVOW_KILO_DONE")) {
			t.Fatalf("Kilo 服务端回合未完成: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		records := run.records(t)
		t.Logf("Kilo serve native events: %v", eventNames(records))
		for _, event := range []string{
			"event.session.created", "chat.message", "event.session.status",
			"event.file.edited", "event.file.watcher.updated",
			"tool.execute.before", "tool.execute.after",
		} {
			findEvent(t, records, event, "")
		}
	})

	t.Run("permission-ask", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startKiloFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{
				{Tool: &fakellm.ToolCall{ID: toolCallID, Name: "write", Input: kiloWriteInput(t, run)}},
				{Text: "AXIVOW_KILO_PERMISSION_DONE"},
			},
		})
		run.configure(t, server.URL())
		setKiloPermission(t, run, "ask")
		run.manage(t, "install")
		run.auditHooks(t)
		baseURL := startKiloServer(t, run)
		stdout, stderr, _ := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", testPrompt)
		t.Logf("Kilo permission stdout:\n%s\nstderr:\n%s", stdout, stderr)
		records := run.records(t)
		t.Logf("Kilo permission native events: %v", eventNames(records))
		for _, event := range []string{"event.permission.asked", "event.permission.replied"} {
			findEvent(t, records, event, "")
		}
	})

	t.Run("session-error", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startKiloFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{{StatusCode: 400, Text: "axivow fixture failure"}},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		baseURL := startKiloServer(t, run)
		stdout, stderr, _ := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", testPrompt)
		t.Logf("Kilo error stdout:\n%s\nstderr:\n%s", stdout, stderr)
		records := run.records(t)
		t.Logf("Kilo error native events: %v", eventNames(records))
		findEvent(t, records, "event.session.error", "")
	})

	t.Run("compact-command", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startKiloFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{
				{Text: "AXIVOW_KILO_TURN_ONE " + strings.Repeat("axivow compact fixture context ", 4000)},
				{Text: "AXIVOW_KILO_COMPACT_DONE"},
			},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		baseURL := startKiloServer(t, run)
		first, stderr, err := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", testPrompt)
		if err != nil {
			t.Fatalf("Kilo 首回合失败: %v\n%s\n%s", err, first, stderr)
		}
		match := kiloSessionPattern.FindStringSubmatch(first)
		if len(match) != 2 {
			t.Fatalf("Kilo 首回合没有返回会话 ID:\n%s\n%s", first, stderr)
		}
		stdout, stderr, err := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", "--session", match[1], "--command", "compact")
		t.Logf("Kilo compact (err=%v) stdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		records := run.records(t)
		t.Logf("Kilo compact native events: %v", eventNames(records))
		for _, event := range []string{"experimental.session.compacting", "event.session.compacted"} {
			findEvent(t, records, event, "")
		}
	})

	t.Run("command-custom", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startKiloFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{{Text: "AXIVOW_KILO_TURN_ONE"}, {Text: "AXIVOW_KILO_COMMAND_DONE"}},
		})
		run.configure(t, server.URL())
		harness.WriteFile(t, filepath.Join(run.home, ".config", "kilo", "command", "axivow.md"),
			"---\ndescription: Axivow fixture command\n---\nOutput AXIVOW_KILO_COMMAND_DONE.\n", 0o600)
		run.manage(t, "install")
		run.auditHooks(t)
		baseURL := startKiloServer(t, run)
		first, stderr, err := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", testPrompt)
		if err != nil {
			t.Fatalf("Kilo 首回合失败: %v\n%s\n%s", err, first, stderr)
		}
		match := kiloSessionPattern.FindStringSubmatch(first)
		if len(match) != 2 {
			t.Fatalf("Kilo 首回合没有返回会话 ID:\n%s\n%s", first, stderr)
		}
		stdout, stderr, err := run.cli(t, "run", "--attach", baseURL,
			"--model", "local-fixture/"+model, "--format", "json", "--session", match[1], "--command", "axivow")
		t.Logf("Kilo command (err=%v) stdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		records := run.records(t)
		t.Logf("Kilo command native events: %v", eventNames(records))
		for _, event := range []string{"command.execute.before", "event.command.executed"} {
			findEvent(t, records, event, "")
		}
	})
}

var kiloSessionPattern = regexp.MustCompile(`"sessionID":"(ses_[A-Za-z0-9]+)"`)

func setKiloPermission(t *testing.T, run *clientRun, value string) {
	t.Helper()
	path := filepath.Join(run.home, "opencode.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	permission, _ := config["permission"].(map[string]any)
	if permission == nil {
		permission = map[string]any{}
	}
	permission["edit"] = value
	config["permission"] = permission
	updated, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	harness.WriteFile(t, path, string(updated)+"\n", 0o600)
}

func startKiloFixture(t *testing.T, script fakellm.Script) *fakellm.Server {
	t.Helper()
	server, err := fakellm.Start(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}

func kiloWriteInput(t *testing.T, run *clientRun) []byte {
	t.Helper()
	return encode(t, map[string]any{"filePath": run.marker, "content": markerText})
}

func startKiloServer(t *testing.T, run *clientRun) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	cmd := exec.Command(run.command, append(append([]string{}, run.prefix...), "serve",
		"--port", strconv.Itoa(port), "--hostname", "127.0.0.1")...)
	cmd.Dir = run.home
	cmd.Env = run.env
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
		if err == nil {
			_ = conn.Close()
			time.Sleep(500 * time.Millisecond)
			return baseURL
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("Kilo serve 未在超时内监听:\n%s", logs.String())
	return ""
}
