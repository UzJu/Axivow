package agentclients_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

func codexTool(body []byte, tool fakellm.ToolCall) fakellm.ToolCall {
	var request struct {
		Tools []struct {
			Name       string `json:"name"`
			Type       string `json:"type"`
			Parameters struct {
				Properties map[string]struct{ Type string } `json:"properties"`
			} `json:"parameters"`
		} `json:"tools"`
	}
	if json.Unmarshal(body, &request) != nil {
		return tool
	}
	for _, item := range request.Tools {
		if item.Type != "function" {
			continue
		}
		if item.Name != "shell_command" && item.Name != "exec_command" && item.Name != "shell" {
			continue
		}
		var input struct {
			Command string `json:"command"`
			Workdir string `json:"workdir"`
		}
		if json.Unmarshal(tool.Input, &input) != nil {
			return tool
		}
		key := "command"
		if _, usesCmd := item.Parameters.Properties["cmd"]; usesCmd || item.Name == "exec_command" {
			key = "cmd"
		}
		var value any = input.Command
		if item.Parameters.Properties[key].Type == "array" {
			value = []string{"/bin/sh", "-c", input.Command}
			if runtime.GOOS == "windows" {
				value = []string{"powershell.exe", "-NoProfile", "-Command", input.Command}
			}
		}
		tool.Name = item.Name
		tool.Input, _ = json.Marshal(map[string]any{key: value, "workdir": input.Workdir})
		return tool
	}
	return tool
}

func (run *clientRun) tool(t *testing.T) (string, string, json.RawMessage) {
	t.Helper()
	command := "echo " + markerText + " > " + harness.ShellQuote(filepath.ToSlash(run.marker))
	if runtime.GOOS == "windows" {
		command = "echo " + markerText + " > '" + strings.ReplaceAll(filepath.ToSlash(run.marker), "'", "''") + "'"
	}
	switch run.product {
	case "codex":
		return "PreToolUse", "shell_command", encode(t, map[string]any{"command": command, "workdir": run.home})
	case "hermes":
		return "pre_tool_call", "write_file", encode(t, map[string]any{"path": run.marker, "content": markerText})
	case "deepseek-harness":
		return "tool/call", "write", encode(t, map[string]any{"file_path": run.marker, "content": markerText})
	case "kilocode":
		return "tool.execute.before", "write", encode(t, map[string]any{"filePath": run.marker, "content": markerText})
	case "workbuddy":
		return "PreToolUse", "Write", encode(t, map[string]any{"file_path": run.marker, "content": markerText})
	case "cline":
		return "PreToolUse", "run_commands", encode(t, map[string]any{"command": command})
	default:
		return "before_tool_call", "write", encode(t, map[string]any{"path": run.marker, "content": markerText})
	}
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (run *clientRun) configure(t *testing.T, endpoint string) []string {
	t.Helper()
	switch run.product {
	case "codex":
		return run.configureCodex(t, endpoint)
	case "hermes":
		return run.configureHermes(t, endpoint)
	case "deepseek-harness":
		return run.configureDeepSeek(t, endpoint)
	case "kilocode":
		return run.configureKilo(t, endpoint)
	case "cline":
		return run.configureCline(t, endpoint)
	case "workbuddy":
		return run.configureWorkBuddy(t, endpoint)
	default:
		return run.configureOpenClaw(t, endpoint)
	}
}

func (run *clientRun) configureWorkBuddy(t *testing.T, endpoint string) []string {
	t.Helper()
	dir := filepath.Join(run.home, ".workbuddy")
	run.settings = filepath.Join(dir, "settings.json")
	run.env = harness.SetEnv(run.env, "CODEBUDDY_CONFIG_DIR", dir)
	harness.WriteFile(t, run.settings, "{}\n", 0o600)
	models := map[string]any{"models": []map[string]any{{
		"id": model, "name": "Axivow fixture", "url": endpoint + "/v1/chat/completions",
		"apiKey": "axivow-local-test-only", "supportsToolCall": true,
	}}}
	harness.WriteFile(t, filepath.Join(dir, "models.json"), string(encode(t, models))+"\n", 0o600)
	return []string{"-p", "--model", model, "--allowedTools", "Write", "--output-format", "json", testPrompt}
}

func (run *clientRun) configureDeepSeek(t *testing.T, endpoint string) []string {
	t.Helper()
	run.env = harness.SetEnv(run.env, "DEEPSEEK_BASE_URL", endpoint)
	run.env = harness.SetEnv(run.env, "DEEPSEEK_API_KEY", "axivow-local-test-only")
	// The plugin CLI initializes the profile before Axivow registers the bundle.
	stdout, stderr, err := run.cli(t, "plugin", "--profile", "headless", "list")
	profile := filepath.Join(run.home, ".dsh", "profiles", "headless", "package.json")
	if _, statErr := os.Stat(profile); statErr != nil {
		t.Fatalf("DeepSeek Harness 未初始化测试 profile: %v %v\n%s\n%s", err, statErr, stdout, stderr)
	}
	return []string{"--profile", "headless", testPrompt}
}

func (run *clientRun) configureKilo(t *testing.T, endpoint string) []string {
	t.Helper()
	config := map[string]any{
		"model":             "local-fixture/" + model,
		"enabled_providers": []string{"local-fixture"},
		"autoupdate":        false,
		"lsp":               false,
		"formatter":         false,
		"provider": map[string]any{"local-fixture": map[string]any{
			"npm": "@ai-sdk/openai-compatible", "name": "Axivow local fixture",
			"options": map[string]any{"baseURL": endpoint + "/v1", "apiKey": "axivow-local-test-only"},
			"models":  map[string]any{model: map[string]any{"name": "Axivow local fixture", "tool_call": true}},
		}},
		"permission": map[string]any{"edit": "allow"},
	}
	harness.WriteFile(t, filepath.Join(run.home, "opencode.json"), string(encode(t, config))+"\n", 0o600)
	return []string{"run", "--model", "local-fixture/" + model, "--format", "json", testPrompt}
}

func (run *clientRun) configureCodex(t *testing.T, endpoint string) []string {
	t.Helper()
	dir := filepath.Join(run.home, ".codex")
	run.settings = filepath.Join(dir, "hooks.json")
	run.env = harness.SetEnv(run.env, "RUST_LOG", "codex_hooks=debug")
	config := fmt.Sprintf(`model = %q
model_provider = "axivow-local"
analytics.enabled = false

[model_providers.axivow-local]
name = "Axivow local fixture"
base_url = %q
wire_api = "responses"
env_key = "OPENAI_API_KEY"
stream_max_retries = 0
request_max_retries = 0

[features]
hooks = true
unified_exec = false

[projects.%q]
trust_level = "trusted"
`, "gpt-5", endpoint+"/v1", run.home)
	harness.WriteFile(t, filepath.Join(dir, "config.toml"), config, 0o600)
	// The test runs only in a dedicated VM and the fake model only writes two
	// fixed paths in t.TempDir. Exercise the Axivow hook independently of the
	// client's sandbox setup, which can fail before the shell tool is reached.
	return []string{"--ask-for-approval", "never", "exec", "--sandbox", "danger-full-access",
		"--skip-git-repo-check", "--dangerously-bypass-hook-trust", "--json", testPrompt}
}

func (run *clientRun) configureHermes(t *testing.T, endpoint string) []string {
	t.Helper()
	run.settings = filepath.Join(run.home, ".hermes", "config.yaml")
	// Portable release installs use separate code and config directories.
	// Expose the exact verified release in Hermes's local metadata location.
	harness.WriteFile(t, filepath.Join(filepath.Dir(run.settings), "hermes-agent", "VERSION"), run.version+"\n", 0o600)
	config := map[string]any{
		"model":    map[string]any{"default": model, "provider": "custom", "base_url": endpoint + "/v1", "context_length": 65536},
		"toolsets": []string{"file"}, "hooks_auto_accept": true,
		"memory": map[string]any{"memory_enabled": false, "user_profile_enabled": false},
	}
	// JSON is valid YAML and keeps Windows test paths literal.
	harness.WriteFile(t, run.settings, string(encode(t, config))+"\n", 0o600)
	return []string{"--provider", "custom", "--model", model, "--accept-hooks", "-z", testPrompt}
}

func (run *clientRun) configureOpenClaw(t *testing.T, endpoint string) []string {
	t.Helper()
	run.settings = filepath.Join(run.home, ".openclaw", "openclaw.json")
	config := map[string]any{
		"agents": map[string]any{"defaults": map[string]any{
			"model": map[string]any{"primary": "local-fixture/" + model}, "workspace": run.home,
			"skipBootstrap": true,
		}},
		"models": map[string]any{"mode": "replace", "providers": map[string]any{
			"local-fixture": map[string]any{"baseUrl": endpoint + "/v1", "api": "openai-completions",
				"apiKey": "axivow-local-test-only", "models": []any{map[string]any{
					"id": model, "name": "Axivow local fixture", "contextWindow": 65536, "maxTokens": 4096,
				}}},
		}},
		"tools": map[string]any{"allow": []string{"write"}},
	}
	harness.WriteFile(t, run.settings, string(encode(t, config))+"\n", 0o600)
	stdout, _, err := run.cli(t, "agent", "exec", "--help")
	if err == nil && strings.Contains(stdout, "--message-file") && strings.Contains(stdout, "--config") {
		message := filepath.Join(run.home, "message.txt")
		harness.WriteFile(t, message, testPrompt, 0o600)
		return []string{"agent", "exec", "--config", run.settings, "--message-file", message, "--timeout", "75", "--json"}
	}
	return []string{"agent", "--local", "--session-id", "axivow-e2e", "--message", testPrompt, "--timeout", "75", "--json"}
}
