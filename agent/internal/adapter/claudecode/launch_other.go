//go:build !windows && !linux && !darwin

package claudecode

import (
	"context"
	"os"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func hookProcessIdentity() (int, int64) { return os.Getpid(), 0 }

func captureLaunchImage(string) *runtime.LaunchImage { return nil }

func captureLaunchImageForProcess(context.Context, int, int64, string, *LaunchImageCache) *runtime.LaunchImage {
	return nil
}
