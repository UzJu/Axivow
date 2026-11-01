//go:build windows

package probefactory

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

// New returns the windows OS probe.
func New() platform.Probe { return windows.New() }
