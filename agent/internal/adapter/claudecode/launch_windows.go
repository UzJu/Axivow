//go:build windows

package claudecode

import (
	"os"
	"time"

	win "github.com/UzJu/Axivow/agent/internal/platform/windows"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func captureLaunchImage(string) *runtime.LaunchImage {
	path, id := win.ClaudeLaunchImage(uint32(os.Getpid()), win.HookCreationTime())
	if path == "" || id == "" {
		return nil
	}
	return &runtime.LaunchImage{Path: path, InstanceID: id, Source: "claude-windows-mapped-image", ObservedAt: time.Now().UTC()}
}
