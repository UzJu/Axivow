//go:build !windows

package claudecode

import "github.com/UzJu/Axivow/agent/internal/runtime"

func captureLaunchImage() *runtime.LaunchImage { return nil }
