package app

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/transport"
)

// hangingUploader 模拟 Backend 不可达/慢响应：第一次调用后一直阻塞到 ctx 取消，
// 之后每次调用立即返回，便于断言取消后不再上传后续 Skill。
type hangingUploader struct {
	calls   atomic.Int32
	started chan struct{}
	once    sync.Once
}

func (h *hangingUploader) Upload(ctx context.Context, _ inventory.SkillArchive) (bool, error) {
	h.calls.Add(1)
	h.once.Do(func() { close(h.started) })
	<-ctx.Done()
	return false, ctx.Err()
}

// cancelAwareAdapter 是可阻塞的发现 stub：block=true 时在 Discover 中等 ctx 取消。
type cancelAwareAdapter struct {
	id      string
	assets  []inventory.Asset
	block   bool
	entered chan struct{}
	once    sync.Once
}

func (s *cancelAwareAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: adapter.ProductID(s.id), DisplayName: s.id, Version: "test"}
}

func (s *cancelAwareAdapter) InstanceID(home string) string { return s.id + ":" + home }

func (s *cancelAwareAdapter) Capabilities(string) []adapter.Capability { return nil }

func (s *cancelAwareAdapter) Discover(ctx context.Context, _ string, _ []string) inventory.Snapshot {
	if s.entered != nil {
		s.once.Do(func() { close(s.entered) })
	}
	if s.block {
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
		if ctx.Err() != nil {
			return inventory.Snapshot{}
		}
	}
	return inventory.Snapshot{Complete: true, Assets: append([]inventory.Asset(nil), s.assets...)}
}

func (s *cancelAwareAdapter) Paths(string, string) integration.InstallPaths {
	return integration.InstallPaths{}
}

func (s *cancelAwareAdapter) Install(integration.InstallOptions) error     { return nil }
func (s *cancelAwareAdapter) Uninstall(integration.UninstallOptions) error { return nil }

func newDiscoveryShutdownApp(t *testing.T, adapterStub integration.Adapter) *App {
	t.Helper()
	registry := integration.NewRegistry()
	if err := registry.Register(adapterStub); err != nil {
		t.Fatal(err)
	}
	return &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{
			State:   config.StateConfig{PolicyCacheFile: filepath.Join(t.TempDir(), "policy.json")},
			Runtime: config.RuntimeConfig{DiscoveryIntervalSeconds: 60},
		},
		adapters: registry,
	}
}

func twoSkillAssets(t *testing.T) []inventory.Asset {
	t.Helper()
	root := t.TempDir()
	aMD := writeSkillFile(t, filepath.Join(root, "skills", "a"), "SKILL.md", []byte("---\nname: a\n---\n"))
	bMD := writeSkillFile(t, filepath.Join(root, "skills", "b"), "SKILL.md", []byte("---\nname: b\n---\n"))
	return []inventory.Asset{
		{AssetID: "skill-a", AssetType: inventory.AssetSkill, SourcePath: aMD},
		{AssetID: "skill-b", AssetType: inventory.AssetSkill, SourcePath: bMD},
	}
}

// TestRunDiscoveryReturnsPromptlyOnCancel 验证 Backend 挂起时取消 ctx，
// runDiscovery 在 2s 内返回，且后续 Skill 不再尝试上传。
func TestRunDiscoveryReturnsPromptlyOnCancel(t *testing.T) {
	up := &hangingUploader{started: make(chan struct{})}
	adapterStub := &cancelAwareAdapter{id: "test-product", assets: twoSkillAssets(t)}
	app := newDiscoveryShutdownApp(t, adapterStub)
	cache, err := loadSkillUploadCache(filepath.Join(t.TempDir(), "skill-upload-cache.json"), 64)
	if err != nil {
		t.Fatal(err)
	}
	client := transport.NewClient(slog.New(slog.DiscardHandler), nil, nil, "inst", "v", runtime.GOOS, runtime.GOARCH)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		app.runDiscovery(ctx, client, skillUploadOptions{uploader: up, cache: cache})
	}()

	select {
	case <-up.started:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("首次上传未开始")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后 runDiscovery 未在 2s 内返回")
	}
	if got := up.calls.Load(); got != 1 {
		t.Fatalf("取消后仍尝试上传，调用次数=%d（期望 1）", got)
	}
}

// TestDiscoveryLoopReturnsPromptlyOnCancel 验证阻塞中的发现扫描在取消后
// 让 discoveryLoop 在 2s 内退出（bg.Wait 不再被拖住）。
func TestDiscoveryLoopReturnsPromptlyOnCancel(t *testing.T) {
	adapterStub := &cancelAwareAdapter{id: "test-product", block: true, entered: make(chan struct{})}
	app := newDiscoveryShutdownApp(t, adapterStub)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		app.discoveryLoop(ctx, nil)
	}()

	select {
	case <-adapterStub.entered:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("发现扫描未开始")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后 discoveryLoop 未在 2s 内返回")
	}
}

// TestUploadSkillArchiveRetryStopsOnCancel 验证重试退避跟随 ctx：取消后不再
// 等待 2s/4s 退避，也不再发起下一次上传。
func TestUploadSkillArchiveRetryStopsOnCancel(t *testing.T) {
	attempts := atomic.Int32{}
	uploader := uploaderFunc(func(ctx context.Context, _ inventory.SkillArchive) (bool, error) {
		attempts.Add(1)
		return false, errors.New("backend unreachable")
	})
	app := newSkillTestApp()
	ctx, cancel := context.WithCancel(context.Background())
	archive := inventory.SkillArchive{SHA256: "sha"}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = app.uploadSkillArchiveWithRetry(ctx, uploader, archive)
	}()
	// 等待第一次失败进入退避。
	deadline := time.Now().Add(time.Second)
	for attempts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后退避未立即返回")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("取消后仍重试，尝试次数=%d（期望 1）", got)
	}
}

// uploaderFunc 让测试用函数实现 skillUploader。
type uploaderFunc func(context.Context, inventory.SkillArchive) (bool, error)

func (f uploaderFunc) Upload(ctx context.Context, archive inventory.SkillArchive) (bool, error) {
	return f(ctx, archive)
}
