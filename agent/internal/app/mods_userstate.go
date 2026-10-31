package app

import (
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

// writeUserModBridgeStates copies the shared bridge state into each user's
// ~/.axivow directory (0600, owned by that user). The Mods plugin runs as the
// user and cannot read the root-owned shared state; wiring the plugin to its
// own copy avoids a world-readable capability file.
func (a *App) writeUserModBridgeStates(sharedPath string) {
	state, err := modsbridge.LoadState(sharedPath)
	if err != nil {
		a.logger.Warn("读取 Mods bridge 状态失败，用户插件可能无法连接", "error", err)
		return
	}
	for _, home := range a.discoveryHomes() {
		dir := filepath.Join(home, ".axivow")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			a.logger.Warn("创建用户 Mods 状态目录失败", "home", home, "error", err)
			continue
		}
		_ = platform.ChownToHomeOwner(dir, home)
		path := filepath.Join(dir, "mods-bridge.json")
		if err := modsbridge.SaveState(path, state); err != nil {
			a.logger.Warn("写入用户 Mods 状态失败", "home", home, "error", err)
			continue
		}
		if err := platform.ChownToHomeOwner(path, home); err != nil {
			a.logger.Warn("设置用户 Mods 状态属主失败", "home", home, "error", err)
		}
	}
}
