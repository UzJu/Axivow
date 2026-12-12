package claudecode_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// TestClaudeCodeManagedHooks runs the production settings installer. The
// focused round-trip tests keep their stdin and decision capture wrappers.
func TestClaudeCodeManagedHooks(t *testing.T) {
	if !harness.HookAuditEnabled() {
		t.Skip("set AXIVOW_TEST_HOOK_EVIDENCE=1 to test the installed Settings Hooks")
	}
	claude := harness.RequireClaude(t)
	agent := harness.BuildAgent(t)
	for _, scenario := range []string{"allow", "tool-failure", "deny"} {
		t.Run(scenario, func(t *testing.T) {
			env := newE2EEnv(t, agent)
			audit := harness.HookAudit{Product: "claude-code", Version: os.Getenv("AXIVOW_TEST_CLAUDE_VERSION"), Scenario: scenario}
			audit.LogOnCleanup(t, env.spoolPath, "")
			if scenario == "deny" {
				env.marker = filepath.Join(env.home, ".axivow", "agent.yaml")
				if err := os.MkdirAll(filepath.Dir(env.marker), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			env.installManagedHooks(t, claude)
			audit.CaptureSettings(t, env.settings)
			exerciseManagedHooks(t, env, claude, scenario)
		})
	}
}

func (env *e2eEnv) installManagedHooks(t *testing.T, claude harness.ClaudeCommand) {
	t.Helper()
	processEnv := harness.IsolatedEnv(t, env.home, env.claudeDir)
	// The installer must probe the same binary as the fixture. Native macOS
	// releases can be named by version, so publish a scoped launcher for them.
	if len(claude.Args) == 0 {
		bindir := filepath.Dir(claude.Path)
		if runtime.GOOS != "windows" && filepath.Base(claude.Path) != "claude" {
			bindir = filepath.Join(env.home, ".local", "bin")
			if err := os.MkdirAll(bindir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(claude.Path, filepath.Join(bindir, "claude")); err != nil {
				t.Fatal(err)
			}
		}
		processEnv = harness.SetEnv(processEnv, "PATH", bindir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if path := os.Getenv("AXIVOW_TEST_GIT_BASH"); path != "" {
		processEnv = harness.SetEnv(processEnv, "CLAUDE_CODE_GIT_BASH_PATH", path)
	}
	stdout, stderr, err := harness.RunCmd(t, env.workDir, processEnv, "", env.agentBin,
		"install", "--agent", "claude-code", "--settings", env.settings, "--config", env.configPath)
	if err != nil || strings.Contains(stderr, "cannot read config") {
		t.Fatalf("install Claude Code settings: %v\n%s\n%s", err, stdout, stderr)
	}
}

func TestClaudeCodeWorktreeCompatibility(t *testing.T) {
	if !harness.HookAuditEnabled() || runtime.GOOS == "windows" {
		t.Skip("requires opt-in worktree audit in a Unix VM with Git")
	}
	claude := harness.RequireClaude(t)
	agent := harness.BuildAgent(t)
	for _, scenario := range []string{"baseline", "managed"} {
		t.Run(scenario, func(t *testing.T) {
			env := newE2EEnv(t, agent)
			audit := harness.HookAudit{Product: "claude-code", Version: os.Getenv("AXIVOW_TEST_CLAUDE_VERSION"), Scenario: "worktree-" + scenario}
			audit.LogOnCleanup(t, env.spoolPath, "")
			processEnv := harness.IsolatedEnv(t, env.home, env.claudeDir)
			for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture"}} {
				if stdout, stderr, err := harness.RunCmd(t, env.workDir, processEnv, "", "git", args...); err != nil {
					t.Fatalf("prepare temporary Git repo: %v\n%s\n%s", err, stdout, stderr)
				}
			}
			if scenario == "managed" {
				env.installManagedHooks(t, claude)
				audit.CaptureSettings(t, env.settings)
			}
			server, err := fakellm.Start(fakellm.Script{Model: fakeModel, Turns: []fakellm.Turn{{Text: "DONE_IN_WORKTREE"}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(server.Close)
			stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Finish the worktree fixture.", "--worktree", "axivow-fixture")
			if err != nil || !strings.Contains(stdout, "DONE_IN_WORKTREE") {
				t.Fatalf("Claude --worktree did not complete: %v\n%s\n%s", err, stdout, stderr)
			}
		})
	}
}

func TestClaudeCodeSkillShellHook(t *testing.T) {
	if !harness.HookAuditEnabled() || os.Getenv("AXIVOW_TEST_CLAUDE_SKILL_AUDIT") != "1" || runtime.GOOS == "windows" {
		t.Skip("requires opt-in skill audit with Claude Code 2.1.332 or newer in a Unix VM")
	}
	claude := harness.RequireClaude(t)
	agent := harness.BuildAgent(t)
	for _, scenario := range []string{"allow", "deny"} {
		t.Run(scenario, func(t *testing.T) {
			env := newE2EEnv(t, agent)
			audit := harness.HookAudit{Product: "claude-code", Version: os.Getenv("AXIVOW_TEST_CLAUDE_VERSION"), Scenario: "skill-shell-" + scenario}
			audit.LogOnCleanup(t, env.spoolPath, "")
			env.installManagedHooks(t, claude)
			audit.CaptureSettings(t, env.settings)
			if scenario == "deny" {
				env.marker = filepath.Join(env.home, ".axivow", "agent.yaml")
				if err := os.MkdirAll(filepath.Dir(env.marker), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			const name = "axivow-hook-audit"
			const marker = "axivow-skill-shell-marker"
			skill := "---\nname: " + name + "\ndescription: Local hook audit fixture\nallowed-tools: Bash\n---\n" +
				"Return the fixture response.\n!`printf " + marker + " > " + harness.ShellQuote(env.marker) + "`\n"
			harness.WriteFile(t, filepath.Join(env.claudeDir, "skills", name, "SKILL.md"), skill, 0o600)
			server, err := fakellm.Start(fakellm.Script{Model: fakeModel, Turns: []fakellm.Turn{{Text: "DONE_AFTER_SKILL"}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(server.Close)
			stdout, stderr, runErr := env.claudeCommand(t, claude, server.URL(), "/"+name)
			records := env.spoolRecords(t)
			pre := findRecord(t, records, "claude-code", "PreSkillShellCommand")
			data, err := os.ReadFile(env.marker)
			if scenario == "allow" {
				if runErr != nil || !strings.Contains(stdout, "DONE_AFTER_SKILL") || err != nil || string(data) != marker {
					t.Fatalf("skill did not run: %v, marker=%v\n%s\n%s", runErr, err, stdout, stderr)
				}
				return
			}
			if !os.IsNotExist(err) {
				t.Fatalf("protected skill wrote marker or read failed: %v", err)
			}
			decision := findRecord(t, records, "claude-code", "AxivowPolicyDecision")
			if decision.Fields["action"] != "denied" || decision.Fields["target_event_id"] != pre.EventID {
				t.Fatalf("unexpected skill deny evidence: %+v", decision.Fields)
			}
		})
	}
}

func exerciseManagedHooks(t *testing.T, env *e2eEnv, claude harness.ClaudeCommand, scenario string) {
	t.Helper()
	script := env.script(t)
	if scenario == "tool-failure" {
		script.Turns[0].Tool.Input = json.RawMessage(`{"command":"printf 'axivow-expected-failure'; exit 7"}`)
	}
	server, err := fakellm.Start(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	if out := env.runClaude(t, claude, server.URL()); out.Result != "DONE_AFTER_TOOL" {
		t.Fatalf("Claude round trip did not complete: %q", out.Result)
	}

	records := env.spoolRecords(t)
	pre := findRecord(t, records, "claude-code", "PreToolUse")
	switch scenario {
	case "allow":
		data, err := os.ReadFile(env.marker)
		if err != nil || strings.TrimSpace(string(data)) != markerContent {
			t.Fatalf("allowed tool did not write marker: %v", err)
		}
		assertToolResult(t, server, "")
		findRecord(t, records, "claude-code", "PostToolUse")
	case "tool-failure":
		assertToolResult(t, server, "axivow-expected-failure")
		findRecord(t, records, "claude-code", "PostToolUseFailure")
	case "deny":
		if _, err := os.Stat(env.marker); !os.IsNotExist(err) {
			t.Fatalf("protected tool wrote marker or stat failed: %v", err)
		}
		assertToolResult(t, server, "Axivow Security")
		decision := findRecord(t, records, "claude-code", "AxivowPolicyDecision")
		if decision.Fields["action"] != "denied" || decision.Fields["target_event_id"] != pre.EventID {
			t.Fatalf("unexpected deny evidence: %+v", decision.Fields)
		}
	}
}
