package app

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/sharedworkspace"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// sharedWorkspaceSnapshot reports workspace .agents/.agent/_agents/_agent
// assets without an agent product. They are a cross-agent convention and must
// not be attributed to a single product or dropped from inventory.
func sharedWorkspaceSnapshot(ctx context.Context, workspaces []string, now time.Time) inventory.Snapshot {
	return sharedworkspace.Discover(ctx, workspaces, now)
}
