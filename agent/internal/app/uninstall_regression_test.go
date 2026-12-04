package app

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestRemoteUninstallServiceFailureCannotReportSuccess(t *testing.T) {
	oldDelay, oldPurge, oldRemove, oldSend := remotePurgeDelay, remotePurge, remoteRemoveService, sendUninstallResult
	t.Cleanup(func() {
		remotePurgeDelay, remotePurge, remoteRemoveService, sendUninstallResult = oldDelay, oldPurge, oldRemove, oldSend
	})
	remotePurgeDelay = time.Millisecond
	remotePurge = func(context.Context, PurgeOptions) PurgeReport {
		return PurgeReport{Steps: []PurgeStepResult{{Name: "cleanup", Status: PurgeOK}}}
	}
	remoteRemoveService = func() (bool, error) { return false, errors.New("service manager operation failed") }
	results := make(chan agentv1.ActionStatus, 1)
	sendUninstallResult = func(_ *App, result *agentv1.ActionResult) { results <- result.Status }
	a := &App{logger: slog.New(slog.DiscardHandler)}
	a.scheduleRemoteCleanup("cmd-isolated-service-error", nil)
	select {
	case got := <-results:
		if got != agentv1.ActionStatus_ACTION_STATUS_FAILED {
			t.Fatalf("service removal failed, action result was %v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("uninstall did not report")
	}
}

func TestScheduledUninstallRemovalIsPartial(t *testing.T) {
	p := purger{opts: PurgeOptions{InstallPurge: func() ([]string, []string, map[string]error) {
		return nil, []string{"axivow-agent.exe"}, nil
	}}}
	report := PurgeReport{Steps: []PurgeStepResult{p.installStep(), {Name: purgeVerificationStep, Status: PurgeOK}}}
	status, reason := uninstallOutcome(report)
	if status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL || report.Deferred() != 1 {
		t.Fatalf("scheduled file deletion gave %v: %s", status, reason)
	}
}
