package agentclients_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
)

func verifyAdditionalHooks(t *testing.T, run *clientRun, records []clientEvent, protected bool) {
	t.Helper()
	switch run.product {
	case "codex":
		if hasRelease(run.version, 0, 164, 0) {
			pre := findEvent(t, records, "PreModelRequest", "")
			post := findEvent(t, records, "PostModelRequest", "")
			if pre.SessionID == "" || post.SessionID != pre.SessionID || pre.Fields["turn_id"] == "" ||
				post.Fields["turn_id"] != pre.Fields["turn_id"] || post.Fields["status"] != "completed" {
				t.Fatalf("model request hooks are missing correlated evidence: pre=%+v post=%+v", pre, post)
			}
		}
	case "hermes":
		if hasRelease(run.version, 0, 22, 5) {
			findEvent(t, records, "pre_api_request", "")
			findEvent(t, records, "post_api_request", "")
			if !protected {
				findEvent(t, records, "transform_tool_result", "")
			}
		}
	case "openclaw":
		// 2026.12.5 的真实 CLI 回合已验证这些网关内生命周期 Hook；
		// 其他版本没有逐个场景证据，不做断言。
		if run.version == "2026.12.5" {
			lifecycle := []string{"before_agent_run", "before_prompt_build", "llm_input"}
			if !protected {
				lifecycle = append(lifecycle, "llm_output", "agent_end")
			}
			for _, event := range lifecycle {
				findEvent(t, records, event, "")
			}
			start := findEvent(t, records, "before_agent_run", "")
			if !protected {
				end := findEvent(t, records, "agent_end", "")
				if start.SessionID == "" || start.SessionID != end.SessionID {
					t.Fatalf("OpenClaw 生命周期缺少会话关联: %q, %q", start.SessionID, end.SessionID)
				}
			}
		}
	}
}

func hasRelease(version string, minimumMajor, minimumMinor, minimumPatch int) bool {
	var major, minor, patch int
	n, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	if n != 3 || err != nil {
		return false
	}
	if major != minimumMajor {
		return major > minimumMajor
	}
	if minor != minimumMinor {
		return minor > minimumMinor
	}
	return patch >= minimumPatch
}

// TestHermesShellRegistry sends synthetic events through the installed
// Hermes registry. This exercises native registration, subprocess framing,
// and Axivow ingestion for features that need a gateway or interactive session.
func TestHermesShellRegistry(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "hermes" || !hasRelease(os.Getenv("AXIVOW_TEST_CLIENT_VERSION"), 0, 22, 5) {
		t.Skip("requires Hermes 0.22.5 or newer")
	}
	run := startClientRun(t, false)
	run.configureHermes(t, "http://127.0.0.1:1")
	run.manage(t, "install")
	run.auditHooks(t)

	python := "python"
	if runtime.GOOS == "windows" {
		python += ".exe"
	}
	python = filepath.Join(filepath.Dir(run.command), python)
	const session = "axivow-hermes-registry-fixture"
	const driver = `
import sys
from agent.shell_hooks import register_from_config
from hermes_cli.config import load_config
from hermes_cli.plugins import SHELL_UNSUPPORTED_HOOKS, VALID_HOOKS, invoke_hook

config = load_config()
expected = set(VALID_HOOKS) - set(SHELL_UNSUPPORTED_HOOKS)
actual = set(config["hooks"])
if actual != expected:
    raise SystemExit(f"missing={sorted(expected - actual)}, unsupported={sorted(actual - expected)}")
registered = {spec.event for spec in register_from_config(config, accept_hooks=True)}
if expected != registered:
    raise SystemExit(f"Hermes did not accept {sorted(expected - registered)}")
for name in sorted(expected):
    invoke_hook(name, session_id=sys.argv[1], tool_name="fixture_tool", model="axivow-local-test")
    print(name)
`
	stdout, stderr, err := harness.RunCmd(t, run.home, run.env, "", python, "-c", driver, session)
	if err != nil {
		t.Fatalf("Hermes shell registry fixture: %v\n%s\n%s", err, stdout, stderr)
	}
	records := run.records(t)
	events := strings.Fields(stdout)
	if len(events) == 0 {
		t.Fatal("Hermes registry fixture emitted no native events")
	}
	for _, event := range events {
		if got := findEvent(t, records, event, ""); got.SessionID != session {
			t.Errorf("%s lost its native session ID: %q", event, got.SessionID)
		}
	}
	t.Logf("Hermes native registry emitted %d shell hook events", len(events))
}
