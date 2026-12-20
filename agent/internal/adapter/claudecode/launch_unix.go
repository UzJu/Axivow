//go:build linux || darwin

package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	"golang.org/x/sys/unix"
)

const launchImageLimit = 1 << 30

var releaseFilename = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

type liveProcess struct {
	parent  int
	started int64
}

type launchImageFile interface {
	io.Reader
	io.Closer
	Fd() uintptr
}

// launchPlatformOps isolates the OS-specific verification primitives so tests
// can model process ancestry, mappings and file reads without consulting the
// real host process table.
type launchPlatformOps struct {
	bootID    func() string
	process   func(pid int) (liveProcess, bool)
	path      func(pid int) string
	openImage func(pid int, canonical string) (launchImageFile, error)
	mapped    func(pid int, proc liveProcess, path string, image unix.Stat_t, deadline time.Time) bool
}

var launchOps = launchPlatformOps{
	bootID:  launchBootID,
	process: launchProcess,
	path:    launchPath,
	openImage: func(pid int, canonical string) (launchImageFile, error) {
		file, err := openLaunchImage(pid, canonical)
		if err != nil || file == nil {
			return nil, err
		}
		return file, nil
	},
	mapped: mappedLaunchImage,
}

// The native release layout or this event's independently bound version selects
// a manifest to check. Neither a name nor a directory proves product identity.
func launchRelease(path, version string) string {
	name := filepath.Base(path)
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "versions" && filepath.Base(filepath.Dir(dir)) == "claude" && releaseFilename.MatchString(name) {
		if version == "" || version == name {
			return name
		}
		return ""
	}
	if name == "claude" && releaseFilename.MatchString(version) {
		return version
	}
	return ""
}

func hookProcessIdentity() (int, int64) { return os.Getpid(), 0 }

func captureLaunchImage(version string) *runtime.LaunchImage {
	return captureLaunchImageForProcess(context.Background(), os.Getpid(), 0, version, nil)
}

func launchDeadline(ctx context.Context) time.Time {
	start := time.Now()
	deadline := start.Add(LaunchImageResolveTimeout)
	if ctx != nil {
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
	}
	return deadline
}

func launchExpired(ctx context.Context, deadline time.Time) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return !time.Now().Before(deadline)
}

func captureLaunchImageForProcess(ctx context.Context, hookPID int, _ int64, version string, cache *LaunchImageCache) *runtime.LaunchImage {
	if ctx == nil {
		ctx = context.Background()
	}
	if hookPID <= 1 || ctx.Err() != nil {
		return nil
	}
	boot := launchOps.bootID()
	if boot == "" || os.Getuid() != os.Geteuid() {
		return nil
	}
	// Classic observation hooks are synchronous on the CLI side. Bound the
	// added latency even when hashing a complete native binary is too slow.
	deadline := launchDeadline(ctx)
	pid, childStarted := hookPID, int64(0)
	var ancestry []liveProcess
	var ancestors []int
	for depth := 0; pid > 1 && depth < 12 && !launchExpired(ctx, deadline); depth++ {
		proc, ok := launchOps.process(pid)
		if !ok || (depth > 0 && proc.started > childStarted) {
			return nil
		}
		ancestry, ancestors = append(ancestry, proc), append(ancestors, pid)
		if depth > 0 {
			path := launchOps.path(pid)
			if path == "" {
				return nil
			}
			if filepath.Base(path) == "claude" || releaseFilename.MatchString(filepath.Base(path)) {
				release := launchRelease(path, version)
				if release == "" {
					return nil
				}
				return captureUnixImage(ctx, pid, proc, path, release, boot, deadline, ancestry, ancestors, cache)
			}
		}
		childStarted, pid = proc.started, proc.parent
	}
	return nil
}

func captureUnixImage(ctx context.Context, pid int, proc liveProcess, path, release, boot string, deadline time.Time, ancestry []liveProcess, ancestors []int, cache *LaunchImageCache) *runtime.LaunchImage {
	if launchExpired(ctx, deadline) {
		return nil
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path || !filepath.IsAbs(canonical) {
		return nil
	}
	image, err := launchOps.openImage(pid, canonical)
	if err != nil || image == nil {
		return nil
	}
	defer image.Close()
	var before unix.Stat_t
	if unix.Fstat(int(image.Fd()), &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Size <= 0 || before.Size > launchImageLimit {
		return nil
	}
	if !validateLaunchInstance(pid, proc, canonical, before, deadline) || !verifyLaunchAncestry(ancestry, ancestors) {
		return nil
	}
	key := newLaunchCacheKey(boot, os.Getuid(), pid, proc, release, canonical, before)
	build := func() *runtime.LaunchImage {
		return hashUnixLaunchImage(ctx, pid, proc, canonical, release, boot, deadline, ancestry, ancestors, image, before)
	}
	if cache == nil {
		result := build()
		if result == nil || !revalidateLaunchImage(pid, proc, canonical, image, before, ancestry, ancestors, deadline) {
			return nil
		}
		if launchExpired(ctx, deadline) {
			return nil
		}
		return result
	}
	result := cache.compute(ctx, key, deadline, build)
	if result == nil || launchExpired(ctx, deadline) {
		return nil
	}
	if !revalidateLaunchImage(pid, proc, canonical, image, before, ancestry, ancestors, deadline) {
		cache.invalidate(key)
		return nil
	}
	if launchExpired(ctx, deadline) {
		return nil
	}
	reused := *result
	reused.ObservedAt = time.Now().UTC()
	return &reused
}

func hashUnixLaunchImage(ctx context.Context, pid int, proc liveProcess, canonical, release, boot string, deadline time.Time, ancestry []liveProcess, ancestors []int, image launchImageFile, before unix.Stat_t) *runtime.LaunchImage {
	if launchExpired(ctx, deadline) {
		return nil
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(launchHashReader{Reader: image, ctx: ctx, deadline: deadline}, before.Size+1))
	if err != nil || size != before.Size || (ctx != nil && ctx.Err() != nil) || launchExpired(ctx, deadline) {
		return nil
	}
	var after unix.Stat_t
	if unix.Fstat(int(image.Fd()), &after) != nil || !sameLaunchFile(before, after) || !validateLaunchInstance(pid, proc, canonical, after, deadline) || !verifyLaunchAncestry(ancestry, ancestors) {
		return nil
	}
	sum := hash.Sum(nil)
	instance := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d/%d/%d/%d/%d/%x", boot, os.Getuid(), pid, proc.started, before.Dev, before.Ino, before.Size, sum)))
	return &runtime.LaunchImage{
		Path: canonical, InstanceID: fmt.Sprintf("claude-launch-%x", instance[:16]), Source: unixLaunchSource,
		ObservedAt: time.Now().UTC(), ReleaseHint: release, SHA256: hex.EncodeToString(sum), Size: size,
	}
}

// validateLaunchInstance re-checks the live process mapping, start time,
// canonical path and installed file metadata against the observed stat.
func validateLaunchInstance(pid int, proc liveProcess, canonical string, image unix.Stat_t, deadline time.Time) bool {
	if !launchOps.mapped(pid, proc, canonical, image, deadline) {
		return false
	}
	var installed unix.Stat_t
	if unix.Lstat(canonical, &installed) != nil || !sameLaunchFile(image, installed) {
		return false
	}
	if launchOps.path(pid) != canonical {
		return false
	}
	current, ok := launchOps.process(pid)
	return ok && current == proc
}

// revalidateLaunchImage re-runs every verification step without reading file
// contents, so cached digests are only reused for an unchanged instance.
func revalidateLaunchImage(pid int, proc liveProcess, canonical string, image launchImageFile, before unix.Stat_t, ancestry []liveProcess, ancestors []int, deadline time.Time) bool {
	var after unix.Stat_t
	if unix.Fstat(int(image.Fd()), &after) != nil || !sameLaunchFile(before, after) {
		return false
	}
	return validateLaunchInstance(pid, proc, canonical, after, deadline) && verifyLaunchAncestry(ancestry, ancestors)
}

func verifyLaunchAncestry(ancestry []liveProcess, ancestors []int) bool {
	for i, ancestor := range ancestors {
		if current, ok := launchOps.process(ancestor); !ok || current != ancestry[i] {
			return false
		}
	}
	return true
}

func newLaunchCacheKey(boot string, uid, pid int, proc liveProcess, release, path string, stat unix.Stat_t) launchCacheKey {
	return launchCacheKey{
		boot: boot, uid: uid, pid: pid, started: proc.started, release: release, path: path,
		dev: uint64(stat.Dev), ino: uint64(stat.Ino), size: int64(stat.Size),
		mtimeSec: int64(stat.Mtim.Sec), mtimeNsec: int64(stat.Mtim.Nsec),
		ctimeSec: int64(stat.Ctim.Sec), ctimeNsec: int64(stat.Ctim.Nsec),
		mode: uint32(stat.Mode),
	}
}

func sameLaunchFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim && a.Mode == b.Mode
}

type launchHashReader struct {
	io.Reader
	ctx      context.Context
	deadline time.Time
}

func (r launchHashReader) Read(buf []byte) (int, error) {
	if r.ctx != nil {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
	}
	if !time.Now().Before(r.deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	return r.Reader.Read(buf)
}
