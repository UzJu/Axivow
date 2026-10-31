package app

import "github.com/UzJu/Axivow/agent/internal/platform"

// logFullDiskAccess probes each user home at startup. On macOS a launchd
// daemon without Full Disk Access cannot read Desktop/Documents/Downloads;
// the install script waits for these markers and tells the operator how to
// grant it instead of leaving unexplained coverage gaps later.
func (a *App) logFullDiskAccess() {
	state := platform.FullDiskAccessUnknown
	detail := ""
	for _, home := range a.discoveryHomes() {
		current, currentDetail := platform.FullDiskAccess(home)
		switch current {
		case platform.FullDiskAccessDenied:
			a.logger.Warn("full_disk_access_denied",
				"home", home,
				"detail", currentDetail,
				"hint", "系统设置 → 隐私与安全性 → 完全磁盘访问权限，为 Axivow Agent 授权后重启服务")
			return
		case platform.FullDiskAccessGranted:
			state, detail = current, currentDetail
		case platform.FullDiskAccessNotApplicable:
			return
		}
	}
	if state == platform.FullDiskAccessGranted {
		a.logger.Info("full_disk_access_granted", "detail", detail)
	}
}
