package httptransport

import (
	"io"
	"net/http"
)

// handleUninstallScriptPS1 serves the Windows uninstall script:
//
//	irm https://<host>/api/v1/install/uninstall-agent.ps1 | iex
//
// The script is a static template: it needs no request-derived values, so it is
// written verbatim (no fmt formatting) and literal percent sequences such as
// %USERPROFILE% stay intact. It removes only Axivow-owned state, reports every
// failed step without aborting the rest, and never claims success for a step it
// could not verify.
func (s *server) handleUninstallScriptPS1(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, uninstallScriptPS1)
}

const uninstallScriptPS1 = `# Axivow Agent 卸载（Windows，管理员 PowerShell）
# 用法：irm <控制平面>/api/v1/install/uninstall-agent.ps1 | iex
# 逐项清理，单项失败不中断，最后汇总失败项。
$ErrorActionPreference = 'Stop'
$InstallDir = 'C:\Program Files\Axivow'
$StateDir = 'C:\ProgramData\Axivow'
$ExePath = Join-Path $InstallDir 'axivow-agent.exe'
$MachineConfig = Join-Path $StateDir 'agent.yaml'
$UserConfig = Join-Path $env:USERPROFILE '.axivow\agent.yaml'

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  throw '请以管理员身份运行 PowerShell'
}

$script:Failures = New-Object System.Collections.Generic.List[string]
function Add-AxivowFailure([string]$Name, [string]$Message) {
  $script:Failures.Add(("{0}：{1}" -f $Name, $Message))
  Write-Warning ("  {0} 失败：{1}" -f $Name, $Message)
}

Write-Host '==> 停止并删除系统服务 AxivowAgent'
try {
  $service = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
  if ($service) {
    Stop-Service -Name 'AxivowAgent' -Force -ErrorAction SilentlyContinue
    & sc.exe delete AxivowAgent | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "sc.exe delete AxivowAgent 退出码 $LASTEXITCODE（服务可能已被标记删除）" }
    Write-Host '  已删除服务 AxivowAgent'
  } else {
    Write-Host '  服务 AxivowAgent 不存在，跳过'
  }
} catch {
  Add-AxivowFailure '删除服务 AxivowAgent' $_.Exception.Message
}

foreach ($task in @('AxivowAgentHelper', 'AxivowAgentBoot')) {
  Write-Host "==> 删除计划任务 $task"
  try {
    $scheduled = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    if ($scheduled) {
      Unregister-ScheduledTask -TaskName $task -Confirm:$false
      Write-Host "  已删除计划任务 $task"
    } else {
      Write-Host "  计划任务 $task 不存在，跳过"
    }
  } catch {
    Add-AxivowFailure "删除计划任务 $task" $_.Exception.Message
  }
}

Write-Host '==> 移除当前用户的 Claude Code Hook/Mods 集成'
try {
  if ((Test-Path -LiteralPath $UserConfig) -and (Test-Path -LiteralPath $ExePath)) {
    & $ExePath uninstall --config $UserConfig
    if ($LASTEXITCODE -ne 0) { throw "axivow-agent uninstall 退出码 $LASTEXITCODE" }
    Write-Host '  已移除当前用户的 Hook/Mods 集成'
  } else {
    Write-Host '  当前用户未找到用户级配置或 Agent 二进制，跳过'
  }
} catch {
  Add-AxivowFailure '移除当前用户 Hook/Mods 集成' $_.Exception.Message
}

Write-Host '==> 执行 purge 清理身份、队列、缓存与服务'
try {
  if ((Test-Path -LiteralPath $MachineConfig) -and (Test-Path -LiteralPath $ExePath)) {
    & $ExePath purge --config $MachineConfig
    if ($LASTEXITCODE -ne 0) { throw "axivow-agent purge 退出码 $LASTEXITCODE（部分项失败，见上方输出）" }
    Write-Host '  purge 完成'
  } else {
    Write-Host '  机器级配置或 Agent 二进制不存在，跳过 purge'
  }
} catch {
  Add-AxivowFailure '执行 purge' $_.Exception.Message
}

foreach ($dir in @($InstallDir, $StateDir, (Join-Path $env:USERPROFILE '.axivow'))) {
  Write-Host "==> 删除目录 $dir"
  try {
    if (-not (Test-Path -LiteralPath $dir)) {
      Write-Host '  目录不存在，跳过'
      continue
    }
    Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction Stop
    Write-Host '  已删除'
  } catch {
    Add-AxivowFailure "删除目录 $dir" $_.Exception.Message
    Write-Warning '  运行中的 axivow-agent.exe 可能无法立即删除；若 purge 已登记 MOVEFILE_DELAY_UNTIL_REBOOT，重启后自动删除。'
  }
}

Write-Host ''
Write-Host '其他用户需各自在其会话中执行：'
Write-Host '  axivow-agent.exe uninstall --config "$env:USERPROFILE\.axivow\agent.yaml"'
Write-Host '  并删除 %USERPROFILE%\.axivow 目录。'
Write-Host ''
if ($script:Failures.Count -eq 0) {
  Write-Host '卸载完成：服务、计划任务、当前用户 Hook/Mods、身份与缓存已清理。'
} else {
  Write-Warning ("卸载完成，但有 {0} 项失败：" -f $script:Failures.Count)
  foreach ($failure in $script:Failures) { Write-Host "  - $failure" }
  Write-Host '请按上方提示手工处理；未确认成功前不要视为已清理。'
}
Write-Host ''
Write-Host '说明：'
Write-Host '  - 正在使用的 axivow-agent.exe 无法被运行中的进程删除；如 purge 已登记 MOVEFILE_DELAY_UNTIL_REBOOT，则重启后删除。'
Write-Host '  - 若上方提示目录删除失败，请重启后删除 C:\Program Files\Axivow 与 C:\ProgramData\Axivow。'
Write-Host '  - 控制台中的端点记录不会因本脚本自动删除；需要时在控制台撤销令牌或删除端点。'
`
