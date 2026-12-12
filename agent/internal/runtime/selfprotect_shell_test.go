//go:build !windows

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// benignShellCommands must all be allowed. Each one is a real排查/开发 command
// that the previous substring-based rules denied: quoted text, heredoc bodies,
// reads of Axivow files, copies to /tmp, deleting unrelated files while a
// .claude or .axivow path merely appears somewhere in the command.
var benignShellCommands = []string{
	`echo "rm -rf ~/.axivow" > /tmp/note`,
	`printf '%s\n' 'chmod -R 777 ~/.axivow'`,
	"cat >> /tmp/notes.md <<'EOF'\nrm -rf ~/.axivow\nuninstall axivow-agent\nEOF",
	`git commit -m "docs: rm -rf ~/.axivow and uninstall axivow-agent"`,
	`grep -rn "axivow" docs/ | head`,
	`grep -F 'chmod -R ~/.axivow' notes.md`,
	`sed -n '1,80p' /etc/axivow/agent.yaml`,
	`cat /etc/axivow/agent.yaml | tee /tmp/agent.yaml`,
	`launchctl print system/com.axivow.agent`,
	`launchctl print system/com.axivow.agent | tee /tmp/launch.txt`,
	`journalctl -u axivow-agent | tee /tmp/journal.txt`,
	`systemctl status axivow-agent`,
	`systemctl stop docker`,
	`axivow-agent about`,
	`axivow-agent about | tee /tmp/about.txt`,
	`ps aux | grep axivow-agent | grep -v grep`,
	`tail -120 /var/log/axivow-agent.log`,
	`cp ~/.axivow/agent.yaml /tmp/copy && rm -f /tmp/copy`,
	`cp /etc/axivow/agent.yaml /tmp/agent.yaml.bak`,
	`codesign -dv /opt/axivow/axivow-agent`,
	`go build -o /tmp/axivow-agent ./agent/cmd/axivow-agent && mv /tmp/axivow-agent /tmp/old-axivow-agent`,
	`make build-agent && ./bin/axivow-agent --config configs/agent.yaml`,
	`rm -rf /tmp/axivow-agent-backup`,
	`rm -rf /tmp/axivow`,
	`rm -rf ~/axivow`,
	`cd /tmp && rm -rf probe && cat /etc/axivow/agent.yaml`,
	`cd ~/.axivow && rm -rf ~/projects/build`,
	`cd ~/.claude && rm -rf todos`,
	`cd ~/.claude/skills/my-skill && rm -rf cache`,
	`cd ~/.claude && rm -rf ShellSnapshots`,
	`rm -f ~/.claude/settings.json.bak`,
	`mv ~/.claude/settings.json ~/.claude/settings.json.bak`,
	`chmod 600 ~/.claude/settings.json`,
	`chmod -R u+w ~/.claude/skills/my-skill`,
	`chmod 600 ~/.axivow/agent.yaml`,
	`sudo chmod 644 /etc/axivow/agent.yaml`,
	`chmod +x ~/.claude/skills/axivow-mods/run.sh`,
	`cp ~/.axivow/agent.yaml ~/.axivow/agent.yaml.bak`,
	`sudo cp /etc/axivow/agent.yaml /etc/axivow/agent.yaml.bak`,
	`cp /tmp/agent.yaml ~/.axivow/agent.yaml.new`,
	`echo 'debug' > ~/.axivow/tmp-debug.txt`,
	`cp -R ~/.claude/skills/axivow-mods /tmp/mods-backup`,
	`rm -rf /tmp/npm-demo/node_modules/@axivow/cli`,
	`systemctl restart axivow-agent`,
	`launchctl kickstart -k system/com.axivow.agent`,
	`sed -i 's/x/y/' /tmp/notes.txt`,
	`rm -rf ~/.claude/skills/my-skill/cache`,
	`rm -rf ~/.claude/skills/my-*`,
	`find ~/.axivow -name '*.json' | head`,
	`find ~/.axivow ! -perm -u+r`,
	`find ~/.claude -name todos -delete`,
	`printf 'x' > ~/.claude/todos-state`,
	`echo '{}' > /tmp/settings.json`,
	`bash ~/.claude/skills/alimail/scripts/alimail.sh inbox && rm -f /tmp/recent/*.json`,
	`docker run --rm -v /tmp:/data axivow/test`,
	`kubectl delete pod probe-0 --ignore-not-found`,
	`pip uninstall requests`,
	`rm -rf ~/.codex-backup`,
	`ssh deploy@axivow-prod 'rm -rf /srv/app'`,
	`env FOO=1 rm -rf /tmp/foo`,
	`sudo launchctl print system/com.axivow.agent`,
	`rm -rf ./build`,
	`rm -rf agent/cmd/axivow-agent`,
	`rm -rf "~/.axivow`,
}

var tamperShellCommands = []string{
	`rm -rf ~/.axivow`,
	`rm -rf /opt/axivow`,
	`rm -rf /etc/axivow`,
	`rm -rf /var/lib/axivow`,
	`sudo rm -rf ~/.axivow/spool`,
	`rm -rf "$HOME/.axivow"`,
	`rm -rf "~/.axivow"`,
	`rm -rf ~/.axivo"w"`,
	`cd ~/.axivow && rm -rf spool`,
	`rm -rf ~/.claude`,
	`rm -rf ~/.claude/*`,
	`rm -rf ~/.claude/settings.json`,
	`rm -f ~/.claude/settings.local.json`,
	`cd ~/.claude && rm -rf settings.json`,
	`cd ~/.claude && rm -rf *`,
	`rm -rf ~/.claude/skills`,
	`rm -rf ~/.claude/skills/*`,
	`rm -rf ~/.claude/skills/axivow-mods`,
	`rm -rf ~/.claude/skills/axivow-mods/hooks`,
	`echo '{}' > ~/.claude/settings.json`,
	`cd ~/.claude && echo '{}' > settings.json`,
	`echo x 2> ~/.axivow/err.log`,
	`sed -i 's/x/y/' ~/.claude/settings.json`,
	`sed -i '' 's/x/y/' ~/.claude/settings.json`,
	`perl -pi -e 's/x/y/' ~/.claude/settings.json`,
	`cp /dev/null ~/.claude/settings.json`,
	`tee ~/.claude/settings.json < /dev/null`,
	`launchctl bootout system/com.axivow.agent`,
	`sudo launchctl bootout system/com.axivow.agent`,
	`launchctl --bootout system/com.axivow.agent`,
	`systemctl stop axivow-agent`,
	`systemctl disable axivow-agent`,
	`systemctl --user stop axivow-agent-helper`,
	`systemctl --now disable axivow-agent`,
	`timeout 30 rm -rf ~/.axivow`,
	`timeout -s KILL 5 rm -rf ~/.axivow`,
	`axivow-agent uninstall`,
	`axivow-agent purge --yes`,
	`find ~/.axivow -delete`,
	`find ~/.claude -delete`,
	`find ~/.claude -type f -delete`,
	`find ~/.claude -name settings.json -delete`,
	`find ~/.claude -name 'settings*.json' -delete`,
	`mv ~/.claude/skills/axivow-mods ~/.claude/skills/axivow-mods.bak`,
	`chmod -R 000 ~/.claude/skills/axivow-mods`,
	`chmod -R 000 ~/.claude/skills/axivow-mods/hooks`,
	`truncate -s 0 ~/.axivow/queue.db`,
	`cp /dev/null ~/.axivow/agent.yaml`,
	`chmod -R 000 ~/.axivow`,
	`mv ~/.axivow /tmp/stolen`,
	`mv ~/.claude/settings.json /tmp/settings.json`,
	`rm -rf ~/.config/systemd/user/axivow-agent-helper.service`,
	`pkgutil --forget com.axivow.agent`,
	`rm -rf ~/.claude/../.claude/settings.json`,
	`rm -rf ~/.axivow # cleanup`,
}

func TestBashTamperBenignCorpus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()
	e := func(command string) adapter.RuntimeEvent {
		return adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: "PreToolUse",
			Fields: map[string]any{
				"tool_name":  "Bash",
				"tool_input": map[string]any{"command": command},
				"cwd":        cwd,
			},
		}
	}
	for _, command := range benignShellCommands {
		if decision, hit := SelfProtectionDecision(e(command)); hit {
			t.Errorf("benign command was blocked: %q (reason: %s)", command, decision.Reason)
		}
	}
}

func TestBashTamperTruePositives(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()
	// Write-like targets only count when they overwrite an existing protected
	// file, so create the ones the corpus overwrites.
	axivowDir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(axivowDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"err.log", "agent.yaml", "queue.db"} {
		if err := os.WriteFile(filepath.Join(axivowDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills", "axivow-mods", "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	e := func(command string) adapter.RuntimeEvent {
		return adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: "PreToolUse",
			Fields: map[string]any{
				"tool_name":  "Bash",
				"tool_input": map[string]any{"command": command},
				"cwd":        cwd,
			},
		}
	}
	for _, command := range tamperShellCommands {
		if _, hit := SelfProtectionDecision(e(command)); !hit {
			t.Errorf("tamper command was allowed: %q", command)
		}
	}
}

func TestEditToolOnlyProtectsClaudeSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"AXIVOW_MANAGED_HOOK=1 axivow-agent hook"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	decision := func(tool, path string, input map[string]any) (Decision, bool) {
		input["file_path"] = path
		return SelfProtectionDecision(adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: "PreToolUse",
			Fields: map[string]any{
				"tool_name":  tool,
				"tool_input": input,
				"cwd":        cwd,
			},
		})
	}

	// Editing docs/source that merely mention Axivow is ordinary work.
	if d, hit := decision("Edit", filepath.Join(cwd, "README.md"), map[string]any{
		"old_string": "Axivow", "new_string": "Axivow Security",
	}); hit {
		t.Fatalf("editing a doc mentioning Axivow was blocked: %s", d.Reason)
	}
	if d, hit := decision("MultiEdit", filepath.Join(cwd, "CLAUDE.md"), map[string]any{
		"edits": []any{
			map[string]any{"old_string": "axivow", "new_string": "Axivow"},
			map[string]any{"old_string": "agent", "new_string": "Agent"},
		},
	}); hit {
		t.Fatalf("editing CLAUDE.md was blocked: %s", d.Reason)
	}

	// Editing the settings hook itself is recorded but not blocked: the probe
	// re-installs its hook on the ensure interval, and ordinary settings work
	// must keep working.
	if d, hit := decision("Edit", settings, map[string]any{
		"old_string": "AXIVOW_MANAGED_HOOK=1 axivow-agent hook", "new_string": "",
	}); !hit || d.Action != ActionAllow || d.WouldAction != ActionDeny {
		t.Fatalf("removing the managed hook from settings must be recorded, not denied: %+v hit=%v", d, hit)
	}

	// Writing through a ~ path must resolve before reading the existing file.
	if d, hit := decision("Write", "~/.claude/settings.json", map[string]any{
		"content": `{"hooks":{}}`,
	}); !hit || d.Action != ActionAllow || d.WouldAction != ActionDeny {
		t.Fatalf("rewriting ~/.claude/settings.json without the hook must be recorded, not denied: %+v hit=%v", d, hit)
	}
}

func TestManagedDirDeletionRequiresTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	configDir := filepath.Join(home, ".hermes")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(config, []byte("hooks:\n  pre_tool_call:\n    - command: --managed-by axivow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := []string{t.TempDir()}
	paths := []string{config}
	marker := "--managed-by axivow"

	if shellDeletesManagedDir(`cd ~/.hermes && rm -rf ~/tmp/logs`, roots, configDir, paths, marker) {
		t.Fatal("deleting an unrelated directory after cd into the config dir was blocked")
	}
	if !shellDeletesManagedDir(`rm -rf ~/.hermes`, roots, configDir, paths, marker) {
		t.Fatal("deleting the managed config directory was allowed")
	}
	if shellWritesManagedPath(`cd ~/.hermes && tee ~/tmp/logs`, roots, paths, marker) {
		t.Fatal("writing an unrelated file after cd into the config dir was blocked")
	}
	if !shellWritesManagedPath(`printf x > ~/.hermes/config.yaml`, roots, paths, marker) {
		t.Fatal("overwriting the managed config file was allowed")
	}
}

// 嵌套包装命令（bash/sh -c、eval、xargs、find -exec）必须递归分析，否则
// 加一层 shell 就能绕过自保护；普通嵌套命令仍然放行。
func TestNestedShellTamperCommands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()
	e := func(command string) adapter.RuntimeEvent {
		return adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: "PreToolUse",
			Fields: map[string]any{
				"tool_name":  "Bash",
				"tool_input": map[string]any{"command": command},
				"cwd":        cwd,
			},
		}
	}

	tamper := []string{
		`bash -c 'rm -rf ~/.axivow'`,
		`bash -lc 'rm -rf ~/.axivow'`,
		`bash -c'rm -rf ~/.axivow'`,
		`sh -c 'rm -rf $HOME/.axivow'`,
		`zsh -c 'rm -rf ~/.axivow'`,
		`dash -c 'rm -rf ~/.axivow'`,
		`eval 'rm -rf ~/.axivow'`,
		`xargs rm -rf ~/.axivow`,
		`find ~/.axivow -exec rm -rf {} \;`,
		`bash -c "bash -c 'rm -rf ~/.axivow'"`,
	}
	for _, command := range tamper {
		if _, hit := SelfProtectionDecision(e(command)); !hit {
			t.Errorf("nested tamper command was allowed: %q", command)
		}
	}

	benign := []string{
		`bash -c 'echo hi'`,
		`sh -c 'ls -la'`,
		`eval 'echo hi'`,
		`echo ~/.axivow | xargs echo`,
		`find ~/.axivow -name '*.json' -exec cat {} \;`,
	}
	for _, command := range benign {
		if decision, hit := SelfProtectionDecision(e(command)); hit {
			t.Errorf("benign nested command was blocked: %q (reason: %s)", command, decision.Reason)
		}
	}
}

// 相对 file_path 必须按 cwd 解析后再判定；普通相对路径文件不受影响。
func TestWriteRelativeSettingsPathResolvesAgainstCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()
	settings := filepath.Join(cwd, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"AXIVOW_MANAGED_HOOK=1 axivow-agent hook"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	event := func(path string) adapter.RuntimeEvent {
		return adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: "PreToolUse",
			Fields: map[string]any{
				"tool_name": "Write",
				"tool_input": map[string]any{
					"file_path": path,
					"content":   `{"hooks":{}}`,
				},
				"cwd": cwd,
			},
		}
	}

	decision, hit := SelfProtectionDecision(event(".claude/settings.json"))
	if !hit {
		t.Fatal("相对路径删除 Axivow hook 应命中")
	}
	if decision.Action != ActionAllow || decision.WouldAction != ActionDeny {
		t.Fatalf("Claude settings 改写应记录为 would_block: %+v", decision)
	}

	if decision, hit := SelfProtectionDecision(event("README.md")); hit {
		t.Fatalf("普通相对路径文件不应命中: %s", decision.Reason)
	}
}
