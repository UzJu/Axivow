package httptransport

import (
	"io"
	"net/http"
)

// handleUninstallScriptPS1 serves the Windows uninstall script:
//
//	irm https://<host>/api/v1/install/uninstall-agent.ps1 | iex
//
// All destructive operations run inside the password-gated CLI.
func (s *server) handleUninstallScriptPS1(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, uninstallScriptPS1)
}

const uninstallScriptPS1 = `# Axivow Agent 卸载（Windows，管理员 PowerShell）
$ErrorActionPreference = 'Stop'
$ExePath = 'C:\Program Files\Axivow\axivow-agent.exe'
$MachineConfig = 'C:\ProgramData\Axivow\agent.yaml'
if (-not (Test-Path -LiteralPath $ExePath -PathType Leaf)) {
  throw 'Axivow 安装程序缺失。请由系统管理员使用 Windows 管理工具检查服务和文件残留。'
}
& $ExePath purge --require-password --config $MachineConfig
if ($LASTEXITCODE -ne 0) { throw "axivow-agent purge 退出码 $LASTEXITCODE" }
`
