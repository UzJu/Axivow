package claudecode

import (
	"path/filepath"
	goruntime "runtime"
)

// DesktopMCPConfigPath 返回 Claude Desktop 的 MCP 配置路径。三个平台的路径
// 各自独立；home 为空时不猜测。文件不存在属于“没有 Desktop MCP 资产”，
// 不计为覆盖缺口。
func DesktopMCPConfigPath(home string) string {
	if home == "" {
		return ""
	}
	switch goruntime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		return filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	default:
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}
