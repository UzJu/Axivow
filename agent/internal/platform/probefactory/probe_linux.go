//go:build linux

package probefactory

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/linux"
)

// New returns the linux OS probe.
func New() platform.Probe { return linux.New() }
