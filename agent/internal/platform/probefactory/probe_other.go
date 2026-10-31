//go:build !darwin && !linux && !windows

package probefactory

import "github.com/UzJu/Axivow/agent/internal/platform"

// New returns nil: this build target has no OS probe. Callers must check for
// nil and treat OS-level capabilities as unavailable.
func New() platform.Probe { return nil }
