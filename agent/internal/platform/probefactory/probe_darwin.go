//go:build darwin

package probefactory

import (
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// New returns the darwin OS probe.
func New() platform.Probe { return darwin.New() }
