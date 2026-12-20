//go:build windows

package claudecode

import (
	"context"
	"os"
	"time"

	win "github.com/UzJu/Axivow/agent/internal/platform/windows"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func hookProcessIdentity() (int, int64) {
	return os.Getpid(), win.HookCreationTime()
}

func captureLaunchImage(version string) *runtime.LaunchImage {
	pid, started := hookProcessIdentity()
	return captureLaunchImageForProcess(context.Background(), pid, started, version, nil)
}

func captureLaunchImageForProcess(ctx context.Context, hookPID int, hookStartedNS int64, _ string, _ *LaunchImageCache) *runtime.LaunchImage {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil
	}
	path, id := win.ClaudeLaunchImage(uint32(hookPID), hookStartedNS)
	if ctx.Err() != nil || path == "" || id == "" {
		return nil
	}
	return &runtime.LaunchImage{Path: path, InstanceID: id, Source: "claude-windows-mapped-image", ObservedAt: time.Now().UTC()}
}
