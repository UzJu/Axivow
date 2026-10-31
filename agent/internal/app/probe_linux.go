//go:build linux

package app

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/linux"
)

// newProbe returns the OS-specific probe for this build target.
func newProbe() platform.Probe { return linux.New() }
