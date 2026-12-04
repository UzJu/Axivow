package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// TestRemoteUninstallUsesUnifiedPurge 验证远程卸载不再自己删文件，而是延迟调用
// 统一 app.Purge；网络恢复因此发生在任何文件删除之前。
func TestRemoteUninstallUsesUnifiedPurge(t *testing.T) {
	oldDelay, oldPurge, oldRemove := remotePurgeDelay, remotePurge, remoteRemoveService
	remotePurgeDelay = time.Millisecond
	called := make(chan PurgeOptions, 1)
	remotePurge = func(_ context.Context, opts PurgeOptions) PurgeReport {
		called <- opts
		return PurgeReport{Steps: []PurgeStepResult{{Name: purgeVerificationStep, Status: PurgeOK}}}
	}
	remoteRemoveService = func() (bool, error) { return false, platform.ErrNotInstalled }
	defer func() {
		remotePurgeDelay, remotePurge, remoteRemoveService = oldDelay, oldPurge, oldRemove
	}()

	stopped := make(chan struct{})
	a := &App{
		logger:     slog.New(slog.DiscardHandler),
		endpointID: "ep-1",
		config: config.Config{State: config.StateConfig{
			IdentityDir:     t.TempDir() + "/identity",
			PolicyCacheFile: t.TempDir() + "/policy-cache.json",
			EventSpoolFile:  t.TempDir() + "/events.jsonl",
		}},
		stop: func() { close(stopped) },
	}
	var reported []*agentv1.ActionResult
	oldSend := sendUninstallResult
	sendUninstallResult = func(_ *App, result *agentv1.ActionResult) {
		reported = append(reported, result)
	}
	defer func() { sendUninstallResult = oldSend }()
	a.scheduleRemoteCleanup("cmd-9")

	select {
	case opts := <-called:
		if opts.UninstallAdapters == nil {
			t.Fatal("远程 purge 必须撤销产品集成")
		}
		if opts.IdentityDir == "" || opts.PolicyCache == "" || opts.EventSpool == "" {
			t.Fatalf("远程 purge 缺少路径: %+v", opts)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("远程卸载没有调用统一 Purge")
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("purge 完成后未停止 daemon")
	}
	if len(reported) != 1 || reported[0].CommandId != "cmd-9" || reported[0].Status != agentv1.ActionStatus_ACTION_STATUS_VERIFIED || !reported[0].GetEvidence().GetVerified() || reported[0].GetEvidence().GetSubjectId() != "ep-1" {
		t.Fatalf("expected one verified result, got %v", reported)
	}
}
