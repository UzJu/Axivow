//go:build windows

package app

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

// newProbe returns the OS-specific probe for this build target.
func newProbe() platform.Probe { return windows.New() }
