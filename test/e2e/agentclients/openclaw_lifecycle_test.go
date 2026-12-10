package agentclients_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// TestOpenClawLifecycleHooks 覆盖 CLI 单回合之外的会话生命周期。
// legacy-cli 验证嵌入式 --local 路径；gateway-session 在 Unix 上通过本地
// Gateway 创建、压缩并删除会话，详见 openclaw_gateway_test.go。
func TestOpenClawLifecycleHooks(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "openclaw" {
		t.Skip("OpenClaw 生命周期用例只在 openclaw 版本矩阵中运行")
	}
	t.Run("legacy-cli", func(t *testing.T) {
		run := startClientRun(t, false)
		server := startOpenClawFixture(t, fakellm.Script{
			Model: model,
			Turns: []fakellm.Turn{{Text: "AXIVOW_OPENCLAW_LEGACY_DONE"}},
		})
		run.configure(t, server.URL())
		run.manage(t, "install")
		run.auditHooks(t)
		args := []string{"agent", "--local", "--session-id", "axivow-lifecycle",
			"--message", testPrompt, "--timeout", "75", "--json"}
		stdout, stderr, err := run.cli(t, args...)
		if err != nil || !strings.Contains(stdout, "AXIVOW_OPENCLAW_LEGACY_DONE") {
			t.Fatalf("OpenClaw 旧版会话回合未完成: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		records := run.records(t)
		t.Logf("OpenClaw legacy native events: %v", eventNames(records))
	})
}

func startOpenClawFixture(t *testing.T, script fakellm.Script) *fakellm.Server {
	t.Helper()
	server, err := fakellm.Start(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}

func openClawWriteInput(t *testing.T, run *clientRun) []byte {
	t.Helper()
	return encode(t, map[string]any{"path": run.marker, "content": markerText})
}

// updateOpenClawConfig 在测试用户配置上做增量修改，保留 Axivow 安装写入的条目。
func updateOpenClawConfig(t *testing.T, run *clientRun, mutate func(config map[string]any)) {
	t.Helper()
	path := run.settings
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	mutate(config)
	updated, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// setOpenClawGatewayPort 让 CLI 客户端通过配置发现测试 Gateway 的端口。
func setOpenClawGatewayPort(t *testing.T, run *clientRun, port int) {
	t.Helper()
	updateOpenClawConfig(t, run, func(config map[string]any) {
		gateway, _ := config["gateway"].(map[string]any)
		if gateway == nil {
			gateway = map[string]any{}
		}
		gateway["port"] = port
		gateway["mode"] = "local"
		config["gateway"] = gateway
	})
}
