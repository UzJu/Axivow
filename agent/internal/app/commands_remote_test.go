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
		return PurgeReport{Steps: []PurgeStepResult{{Name: "删除二进制", Status: PurgeOK}}}
	}
	remoteRemoveService = func() error { return platform.ErrNotInstalled }
	defer func() {
		remotePurgeDelay, remotePurge, remoteRemoveService = oldDelay, oldPurge, oldRemove
	}()

	stopped := make(chan struct{})
	a := &App{
		logger: slog.New(slog.DiscardHandler),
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
	if len(reported) != 2 {
		t.Fatalf("清理完成后应先回报执行中再回报成功，得到 %#v", reported)
	}
	if reported[0].CommandId != "cmd-9" || reported[0].Status != agentv1.ActionStatus_ACTION_STATUS_EXECUTING {
		t.Fatalf("第一帧 = %+v", reported[0])
	}
	if reported[1].Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("第二帧 = %+v，清理成功后必须回报 succeeded", reported[1])
	}
}
