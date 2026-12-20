//go:build linux || darwin

package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	"golang.org/x/sys/unix"
)

type fakeLaunchProc struct {
	proc      liveProcess
	path      string
	mappedDev uint64
	mappedIno uint64
}

type fakeLaunchPlatform struct {
	mu    sync.Mutex
	boot  string
	procs map[int]fakeLaunchProc
	reads atomic.Int64
	opens atomic.Int64

	gateOnce    sync.Once
	readStarted chan struct{}
	readRelease chan struct{}
}

func newFakeLaunchPlatform() *fakeLaunchPlatform {
	return &fakeLaunchPlatform{boot: "01234567-89ab-cdef-0123-456789abcdef", procs: map[int]fakeLaunchProc{}}
}

func (f *fakeLaunchPlatform) bootID() string { return f.boot }

func (f *fakeLaunchPlatform) process(pid int) (liveProcess, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.procs[pid]
	if !ok {
		return liveProcess{}, false
	}
	return p.proc, true
}

func (f *fakeLaunchPlatform) path(pid int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.procs[pid]
	if !ok {
		return ""
	}
	return p.path
}

func (f *fakeLaunchPlatform) openImage(_ int, canonical string) (launchImageFile, error) {
	file, err := os.Open(canonical)
	if err != nil {
		return nil, err
	}
	f.opens.Add(1)
	return &countingLaunchFile{File: file, platform: f}, nil
}

func (f *fakeLaunchPlatform) mapped(pid int, proc liveProcess, path string, stat unix.Stat_t, _ time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.procs[pid]
	if !ok {
		return false
	}
	return p.proc == proc && p.path == path && p.mappedDev == uint64(stat.Dev) && p.mappedIno == uint64(stat.Ino)
}

func (f *fakeLaunchPlatform) gate() {
	if f.readStarted == nil {
		return
	}
	f.gateOnce.Do(func() {
		close(f.readStarted)
		<-f.readRelease
	})
}

func (f *fakeLaunchPlatform) setProc(pid int, proc liveProcess, path ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry := f.procs[pid]
	entry.proc = proc
	if len(path) > 0 {
		entry.path = path[0]
	}
	f.procs[pid] = entry
}

func (f *fakeLaunchPlatform) bindMapped(pid int, path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		panic(err)
	}
	entry := f.procs[pid]
	entry.path = path
	entry.mappedDev = uint64(st.Dev)
	entry.mappedIno = uint64(st.Ino)
	f.procs[pid] = entry
}

func (f *fakeLaunchPlatform) setMapped(pid int, dev, ino uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry := f.procs[pid]
	entry.mappedDev, entry.mappedIno = dev, ino
	f.procs[pid] = entry
}

type countingLaunchFile struct {
	*os.File
	platform *fakeLaunchPlatform
}

func (f *countingLaunchFile) Read(p []byte) (int, error) {
	f.platform.gate()
	n, err := f.File.Read(p)
	if n > 0 {
		f.platform.reads.Add(1)
	}
	return n, err
}

func useFakeLaunchPlatform(t *testing.T, f *fakeLaunchPlatform) {
	t.Helper()
	old := launchOps
	launchOps = launchPlatformOps{
		bootID:    f.bootID,
		process:   f.process,
		path:      f.path,
		openImage: f.openImage,
		mapped:    f.mapped,
	}
	t.Cleanup(func() { launchOps = old })
}

const (
	fakeHookPID   = 100
	fakeClaudePID = 200
)

type launchFixture struct {
	platform *fakeLaunchPlatform
	path     string
	payload  []byte
	cache    *LaunchImageCache
}

func newLaunchFixture(t *testing.T, content []byte) *launchFixture {
	t.Helper()
	if os.Getuid() != os.Geteuid() {
		t.Skip("launch identity requires matching real/effective uid")
	}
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
	f.setProc(fakeHookPID, liveProcess{parent: fakeClaudePID, started: 2000})
	f.setProc(fakeClaudePID, liveProcess{parent: 1, started: 1000})
	f.bindMapped(fakeClaudePID, path)
	useFakeLaunchPlatform(t, f)
	payload, err := json.Marshal(HookEvent{HookEventName: "SessionStart", SessionID: "session-cache", Source: "startup"})
	if err != nil {
		t.Fatal(err)
	}
	return &launchFixture{platform: f, path: path, payload: payload, cache: NewLaunchImageCache()}
}

func digestHex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestLaunchImageCacheReusesSameProcessDigest(t *testing.T) {
	content := []byte("fixture-native-binary-bytes")
	fx := newLaunchFixture(t, content)
	var first *runtime.LaunchImage
	for i := 0; i < 10; i++ {
		hookPID := fakeHookPID + i
		fx.platform.setProc(hookPID, liveProcess{parent: fakeClaudePID, started: int64(2000 + i)})
		image := ObserveLaunchImageForProcess(fx.payload, hookPID, 0, fx.cache)
		if image == nil {
			t.Fatalf("call %d returned nil launch image", i)
		}
		if image.Path != fx.path || image.ReleaseHint != "2.1.329" || image.Source != unixLaunchSource {
			t.Fatalf("call %d unexpected image: %+v", i, image)
		}
		if image.SHA256 != digestHex(content) || image.Size != int64(len(content)) {
			t.Fatalf("call %d digest/size mismatch: %+v", i, image)
		}
		if image.ObservedAt.IsZero() || image.InstanceID == "" {
			t.Fatalf("call %d missing observed evidence: %+v", i, image)
		}
		if first == nil {
			first = image
			continue
		}
		if image.InstanceID != first.InstanceID || image.SHA256 != first.SHA256 {
			t.Fatalf("call %d identity changed: %+v vs %+v", i, image, first)
		}
	}
	if got := fx.platform.reads.Load(); got != 1 {
		t.Fatalf("file reads = %d, want 1", got)
	}
}

func TestLaunchImageCacheInvalidatesOnMetadataAndReplacement(t *testing.T) {
	content := []byte("initial-native-binary")
	fx := newLaunchFixture(t, content)
	base := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if base == nil || fx.platform.reads.Load() != 1 {
		t.Fatalf("baseline image=%+v reads=%d", base, fx.platform.reads.Load())
	}

	// In-place metadata/content change must miss the cache and recompute.
	updated := append(append([]byte{}, content...), []byte("-upgraded")...)
	if err := os.WriteFile(fx.path, updated, 0o700); err != nil {
		t.Fatal(err)
	}
	changed := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if changed == nil || changed.SHA256 != digestHex(updated) || changed.Size != int64(len(updated)) {
		t.Fatalf("metadata change not recomputed: %+v", changed)
	}
	if fx.platform.reads.Load() != 2 {
		t.Fatalf("reads after metadata change = %d, want 2", fx.platform.reads.Load())
	}
	if changed.InstanceID == base.InstanceID {
		t.Fatalf("instance ID did not change after content/size change: %s", changed.InstanceID)
	}

	// Mode-only change must also invalidate the cached verification.
	if err := os.Chmod(fx.path, 0o600); err != nil {
		t.Fatal(err)
	}
	chmodded := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if chmodded == nil || chmodded.SHA256 != digestHex(updated) {
		t.Fatalf("mode change not revalidated: %+v", chmodded)
	}
	if fx.platform.reads.Load() != 3 {
		t.Fatalf("reads after mode change = %d, want 3", fx.platform.reads.Load())
	}

	// Replacing the installed file under the running process must fail closed.
	replacement := []byte("replacement-native-binary-with-new-inode")
	tmp := fx.path + ".new"
	if err := os.WriteFile(tmp, replacement, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, fx.path); err != nil {
		t.Fatal(err)
	}
	if got := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache); got != nil {
		t.Fatalf("replaced executable reported evidence: %+v", got)
	}
	if fx.platform.reads.Load() != 3 {
		t.Fatalf("replaced executable was read: reads=%d", fx.platform.reads.Load())
	}

	// A new process launched after the upgrade has a verified mapping of the
	// new file and must compute a fresh digest instead of reusing the old one.
	fx.platform.setProc(fakeClaudePID, liveProcess{parent: 1, started: 4000})
	fx.platform.bindMapped(fakeClaudePID, fx.path)
	fx.platform.setProc(fakeHookPID, liveProcess{parent: fakeClaudePID, started: 5000})
	upgraded := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if upgraded == nil || upgraded.SHA256 != digestHex(replacement) || upgraded.Size != int64(len(replacement)) {
		t.Fatalf("upgraded executable not hashed: %+v", upgraded)
	}
	if fx.platform.reads.Load() != 4 {
		t.Fatalf("reads after upgrade = %d, want 4", fx.platform.reads.Load())
	}
	if upgraded.InstanceID == base.InstanceID || upgraded.InstanceID == changed.InstanceID {
		t.Fatalf("upgraded instance ID reused a previous identity")
	}
}

func TestLaunchImageCacheInvalidatesOnPIDReuseAndStartChange(t *testing.T) {
	content := []byte("stable-native-binary")
	fx := newLaunchFixture(t, content)
	first := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if first == nil || fx.platform.reads.Load() != 1 {
		t.Fatalf("baseline image=%+v reads=%d", first, fx.platform.reads.Load())
	}
	// Same PID/path/file, different start time: PID reuse or a new client
	// instance must not reuse the previous instance's digest entry.
	fx.platform.setProc(fakeClaudePID, liveProcess{parent: 1, started: 4500})
	fx.platform.setProc(fakeHookPID, liveProcess{parent: fakeClaudePID, started: 6000})
	reused := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if reused == nil || reused.SHA256 != digestHex(content) {
		t.Fatalf("reused PID not recomputed: %+v", reused)
	}
	if fx.platform.reads.Load() != 2 {
		t.Fatalf("reads after PID reuse/start change = %d, want 2", fx.platform.reads.Load())
	}
	if reused.InstanceID == first.InstanceID {
		t.Fatalf("start-time change kept instance ID %s", reused.InstanceID)
	}
	// Ancestry validation: a broken live ancestor chain returns nil rather than
	// reusing cached evidence.
	fx.platform.mu.Lock()
	delete(fx.platform.procs, fakeHookPID)
	fx.platform.mu.Unlock()
	if got := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache); got != nil {
		t.Fatalf("missing hook ancestor reused cache: %+v", got)
	}
}

func TestLaunchImageCacheRevalidatesMappingOnReuse(t *testing.T) {
	content := []byte("mapped-native-binary")
	fx := newLaunchFixture(t, content)
	first := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if first == nil || fx.platform.reads.Load() != 1 {
		t.Fatalf("baseline image=%+v reads=%d", first, fx.platform.reads.Load())
	}
	fx.platform.setMapped(fakeClaudePID, 0, 0)
	if got := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache); got != nil {
		t.Fatalf("broken mapping reused cached evidence: %+v", got)
	}
	fx.platform.bindMapped(fakeClaudePID, fx.path)
	recovered := ObserveLaunchImageForProcess(fx.payload, fakeHookPID, 0, fx.cache)
	if recovered == nil || recovered.SHA256 != digestHex(content) {
		t.Fatalf("mapping recovery failed: %+v", recovered)
	}
}

func TestLaunchImageCacheCoalescesConcurrentRequests(t *testing.T) {
	content := []byte("coalesced-native-binary")
	fx := newLaunchFixture(t, content)
	fx.platform.readStarted = make(chan struct{})
	fx.platform.readRelease = make(chan struct{})

	const callers = 8
	for i := 0; i < callers; i++ {
		fx.platform.setProc(fakeHookPID+i, liveProcess{parent: fakeClaudePID, started: int64(3000 + i)})
	}
	results := make(chan []string, callers)
	for i := 0; i < callers; i++ {
		hookPID := fakeHookPID + i
		go func() {
			image := ObserveLaunchImageForProcess(fx.payload, hookPID, 0, fx.cache)
			if image == nil {
				results <- nil
				return
			}
			results <- []string{image.InstanceID, image.SHA256}
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for fx.platform.opens.Load() < callers && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if fx.platform.opens.Load() < callers {
		close(fx.platform.readRelease)
		t.Fatalf("callers did not reach verification: opens=%d", fx.platform.opens.Load())
	}
	close(fx.platform.readRelease)

	var wantInstance string
	for i := 0; i < callers; i++ {
		result := <-results
		if result == nil {
			t.Fatalf("caller %d returned nil", i)
		}
		if result[1] != digestHex(content) {
			t.Fatalf("caller %d digest = %s", i, result[1])
		}
		if wantInstance == "" {
			wantInstance = result[0]
		} else if result[0] != wantInstance {
			t.Fatalf("caller %d instance = %s, want %s", i, result[0], wantInstance)
		}
	}
	if got := fx.platform.reads.Load(); got != 1 {
		t.Fatalf("concurrent file reads = %d, want 1", got)
	}
}
