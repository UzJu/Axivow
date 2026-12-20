//go:build linux || darwin

package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestLaunchImageContextCancellationFailsClosedAndRecovers(t *testing.T) {
	content := []byte("cancel-native-binary-bytes")
	fx := newLaunchFixture(t, content)
	fx.platform.readStarted = make(chan struct{})
	fx.platform.readRelease = make(chan struct{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *runtime.LaunchImage, 1)
	go func() {
		done <- ObserveLaunchImageForProcessContext(ctx, fx.payload, fakeHookPID, 0, fx.cache)
	}()
	select {
	case <-fx.platform.readStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("launch capture did not start reading")
	}
	cancel()
	close(fx.platform.readRelease)
	select {
	case image := <-done:
		if image != nil {
			t.Fatalf("canceled capture returned evidence: %+v", image)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled capture did not return promptly")
	}
	if got := fx.platform.reads.Load(); got > 1 {
		t.Fatalf("canceled capture kept reading: reads=%d", got)
	}

	// A canceled computation must not poison the cache: a later normal call
	// recomputes and verifies the image.
	recovered := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if recovered == nil || recovered.SHA256 != digestHex(content) {
		t.Fatalf("recovered image = %+v", recovered)
	}
}

func TestLaunchImageAlreadyCanceledContextReturnsNil(t *testing.T) {
	fx := newLaunchFixture(t, []byte("canceled-before-start"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ObserveLaunchImageForProcessContext(ctx, fx.payload, fakeHookPID, 0, fx.cache); got != nil {
		t.Fatalf("already canceled context returned evidence: %+v", got)
	}
	if fx.platform.reads.Load() != 0 {
		t.Fatalf("canceled context read file %d times", fx.platform.reads.Load())
	}
	if recovered := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache); recovered == nil {
		t.Fatal("cache poisoned after canceled context")
	}
}

func TestLaunchImageLocalFallbackVerifiesAndComputes(t *testing.T) {
	if os.Getuid() != os.Geteuid() {
		t.Skip("launch identity requires matching real/effective uid")
	}
	content := []byte("fallback-native-binary")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "claude", "versions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2.1.329")
	if err := os.WriteFile(path, content, 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFakeLaunchPlatform()
	hookPID := os.Getpid()
	f.setProc(hookPID, liveProcess{parent: fakeClaudePID, started: 3000})
	f.setProc(fakeClaudePID, liveProcess{parent: 1, started: 1000})
	f.bindMapped(fakeClaudePID, path)
	useFakeLaunchPlatform(t, f)

	first := captureLaunchImage("")
	if first == nil || first.SHA256 != digestHex(content) || first.Path != path {
		t.Fatalf("local fallback image = %+v", first)
	}
	if f.reads.Load() != 1 {
		t.Fatalf("local fallback reads = %d, want 1", f.reads.Load())
	}
	second := captureLaunchImage("")
	if second == nil || second.InstanceID != first.InstanceID || second.SHA256 != first.SHA256 {
		t.Fatalf("local fallback second call = %+v", second)
	}
	if f.reads.Load() != 2 {
		t.Fatalf("short-lived fallback reads = %d, want 2", f.reads.Load())
	}

	// A failed verification must never be cached and must return nil.
	cache := NewLaunchImageCache()
	f.setMapped(fakeClaudePID, 0, 0)
	if got := ObserveLaunchImageForProcess([]byte(`{"hook_event_name":"SessionStart","session_id":"s"}`), hookPID, 0, cache); got != nil {
		t.Fatalf("unverifiable mapping returned evidence: %+v", got)
	}
	f.bindMapped(fakeClaudePID, path)
	recovered := ObserveLaunchImageForProcess([]byte(`{"hook_event_name":"SessionStart","session_id":"s"}`), hookPID, 0, cache)
	if recovered == nil || recovered.SHA256 != digestHex(content) {
		t.Fatalf("recovered image = %+v", recovered)
	}
}
