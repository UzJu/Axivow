package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

// TestRemoteUninstallUsesUnifiedPurge 验证远程卸载不再自己删文件，而是延迟调用
// 统一 app.Purge；网络恢复因此发生在任何文件删除之前。
func TestRemoteUninstallUsesUnifiedPurge(t *testing.T) {
	oldDelay, oldPurge, oldRemove := remotePurgeDelay, remotePurge, remoteRemoveService
	remotePurgeDelay = time.Millisecond
	called := make(chan PurgeOptions, 1)
	remotePurge = func(_ context.Context, opts PurgeOptions) PurgeReport {
		called <- opts
		return PurgeReport{}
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
	a.scheduleRemoteCleanup()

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
}
