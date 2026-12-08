//go:build !linux && !darwin

package claudecode

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func discoverNativeClaude(context.Context, string, string) ([]inventory.Asset, bool) {
	return nil, true
}
