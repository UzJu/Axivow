//go:build darwin

package app

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// newProbe returns the OS-specific probe for this build target.
func newProbe() platform.Probe { return darwin.New() }
