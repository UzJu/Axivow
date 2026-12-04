//go:build linux || darwin

package claudecode

import (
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

func captureLaunchImage(version string) *runtime.LaunchImage {
	boot := launchBootID()
	if boot == "" || os.Getuid() != os.Geteuid() {
		return nil
	}
	// Classic observation hooks are synchronous on the CLI side. Bound the
	// added latency even when hashing a complete native binary is too slow.
	deadline := time.Now().Add(8 * time.Second)
	pid, childStarted := os.Getpid(), int64(0)
	var ancestry []liveProcess
	var ancestors []int
	for depth := 0; pid > 1 && depth < 12 && time.Now().Before(deadline); depth++ {
		proc, ok := launchProcess(pid)
		if !ok || (depth > 0 && proc.started > childStarted) {
			return nil
		}
		ancestry, ancestors = append(ancestry, proc), append(ancestors, pid)
		if depth > 0 {
			path := launchPath(pid)
			if path == "" {
				return nil
			}
			if filepath.Base(path) == "claude" || releaseFilename.MatchString(filepath.Base(path)) {
				release := launchRelease(path, version)
				if release == "" {
					return nil
				}
				image := captureUnixImage(pid, proc, path, release, boot, deadline)
				if image == nil {
					return nil
				}
				for i, ancestor := range ancestors {
					if current, ok := launchProcess(ancestor); !ok || current != ancestry[i] {
						return nil
					}
				}
				return image
			}
		}
		childStarted, pid = proc.started, proc.parent
	}
	return nil
}

func captureUnixImage(pid int, proc liveProcess, path, release, boot string, deadline time.Time) *runtime.LaunchImage {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path || !filepath.IsAbs(canonical) {
		return nil
	}
	image, err := openLaunchImage(pid, canonical)
	if err != nil {
		return nil
	}
	defer image.Close()
	var before unix.Stat_t
	if unix.Fstat(int(image.Fd()), &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Size <= 0 || before.Size > launchImageLimit || !mappedLaunchImage(pid, proc, canonical, before, deadline) {
		return nil
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(launchHashReader{image, deadline}, before.Size+1))
	if err != nil || size != before.Size || time.Now().After(deadline) {
		return nil
	}
	var after unix.Stat_t
	if unix.Fstat(int(image.Fd()), &after) != nil || !sameLaunchFile(before, after) || !mappedLaunchImage(pid, proc, canonical, after, deadline) {
		return nil
	}
	var installed unix.Stat_t
	if unix.Lstat(canonical, &installed) != nil || !sameLaunchFile(before, installed) || launchPath(pid) != canonical {
		return nil
	}
	if current, ok := launchProcess(pid); !ok || current != proc {
		return nil
	}
	instance := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d/%d/%d/%d/%d/%x", boot, os.Getuid(), pid, proc.started, before.Dev, before.Ino, before.Size, hash.Sum(nil))))
	return &runtime.LaunchImage{
		Path: canonical, InstanceID: fmt.Sprintf("claude-launch-%x", instance[:16]), Source: unixLaunchSource,
		ObservedAt: time.Now().UTC(), ReleaseHint: release, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size,
	}
}

func sameLaunchFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim && a.Mode == b.Mode
}

type launchHashReader struct {
	io.Reader
	deadline time.Time
}

func (r launchHashReader) Read(buf []byte) (int, error) {
	if time.Now().After(r.deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	return r.Reader.Read(buf)
}
