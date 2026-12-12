package agentclients_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/e2e/harness"
)

func (run *clientRun) auditHooks(t *testing.T) {
	t.Helper()
	if !harness.HookAuditEnabled() {
		return
	}
	audit := harness.HookAudit{Product: run.product, Version: run.version, Scenario: t.Name()}
	switch t.Name() {
	case "TestClientIntegrationInstall":
		audit.Scope = "integration_install"
	case "TestHermesShellRegistry":
		audit.Scope = "native_dispatch"
	}
	switch run.product {
	case "codex", "hermes", "qoder", "qoder-cn", "workbuddy":
		audit.CaptureSettings(t, run.settings)
	}
	audit.LogOnCleanup(t, run.spool, "")
	if run.product == "kilocode" && os.Getenv("AXIVOW_TEST_KILO_HELPER") == "1" {
		run.startAuditHelper(t)
	}
}

func (run *clientRun) startAuditHelper(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, run.agent, "helper", "--config", run.config)
	cmd.Dir, cmd.Env = run.home, run.env
	log, err := os.Create(filepath.Join(filepath.Dir(run.spool), "helper.log"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	statePath := filepath.Join(filepath.Dir(run.spool), "helper.json")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(statePath); err == nil {
			var state struct{ URL string }
			if json.Unmarshal(data, &state) == nil && state.URL != "" {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	data, _ := os.ReadFile(log.Name())
	t.Fatalf("test helper did not start: %s", data)
}
