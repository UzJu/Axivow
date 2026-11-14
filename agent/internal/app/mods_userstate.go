package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/bridgeipc"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

// writeUserModBridgeStates 把两个 loopback bridge 的状态写入机器级 handoff
// /run/axivow/<uid>.json（0600、属主为该用户）。daemon 不再写用户 home：
// ProtectHome=read-only 下无法写，且 capability 只应交给对应用户。
// helper 以用户身份读取 handoff 后写入自己的 ~/.axivow。
func (a *App) writeUserModBridgeStates(sharedPath string) {
	state, err := modsbridge.LoadState(sharedPath)
	if err != nil {
		a.logger.Warn("读取 Mods bridge 状态失败，用户插件可能无法连接", "error", err)
		return
	}
	handoff := bridgeipc.State{Version: 1, ModsBridge: &state}
	// Judge bridge 在本函数之前启动并写入同目录的共享状态；读取它以便一次
	// handoff 同时覆盖两个 bridge。缺失时只同步 Mods。
	judgePath := filepath.Join(filepath.Dir(sharedPath), "judge-bridge.json")
	if judgeState, err := judgebridge.LoadState(judgePath); err == nil {
		handoff.JudgeBridge = &judgeState
	} else if !errors.Is(err, os.ErrNotExist) {
		a.logger.Warn("读取 Judge bridge 共享状态失败，handoff 仅包含 Mods", "error", err)
	}
	for _, home := range a.discoveryHomes() {
		if err := bridgeipc.Write(bridgeipc.DefaultRoot(), home, handoff); err != nil {
			// 离线开发模式下进程以用户身份运行，/run 可能不可写；此时直接写
			// 自己的 home 不涉及跨用户写入，保持原有离线体验。
			if homeErr := bridgeipc.WriteHomeFiles(home, handoff); homeErr != nil {
				a.logger.Warn("写入用户 bridge handoff 失败", "home", home, "error", err, "home_error", homeErr)
			} else {
				// root 进程直接落盘时需要把文件交还该用户。
				for _, name := range []string{"mods-bridge.json", "judge-bridge.json"} {
					path := filepath.Join(home, ".axivow", name)
					if chownErr := platform.ChownToHomeOwner(path, home); chownErr != nil {
						a.logger.Warn("设置用户 bridge 状态属主失败", "path", path, "error", chownErr)
					}
				}
			}
		}
	}
}
