//go:build !windows && !linux && !darwin

package claudecode

import "github.com/UzJu/Axivow/agent/internal/runtime"

func captureLaunchImage(string) *runtime.LaunchImage { return nil }
