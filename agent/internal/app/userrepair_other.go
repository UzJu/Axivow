//go:build !darwin && !windows

package app

import "context"

// runUserRepair is a no-op outside macOS/Windows. Linux runs the same command
// from axivow-agent-users.timer because the machine service is sandboxed with
// ProtectHome=read-only.
func (a *App) runUserRepair(context.Context) {}
