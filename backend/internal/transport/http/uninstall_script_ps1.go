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
  # The local binary checks the effective OS token and spools the denial.
  if (Test-Path -LiteralPath $ExePath) { & $ExePath purge }
  throw '请通过 Windows 提权确认并在管理员 PowerShell 中重新运行'
}

$script:Failures = New-Object System.Collections.Generic.List[string]
function Add-AxivowFailure([string]$Name, [string]$Message) {
  $script:Failures.Add(("{0}：{1}" -f $Name, $Message))
  Write-Warning ("  {0} 失败：{1}" -f $Name, $Message)
}

# 与 Agent purge 的白名单一致：只删除 Axivow 自有文件，绝不递归删除整个
# .axivow 目录（其中可能有用户自建文件或其他组件的数据）。
function Remove-AxivowUserFiles([string]$Home) {
  if (-not $Home) { return }
  $base = Join-Path $Home '.axivow'
  if (-not (Test-Path -LiteralPath $base)) { return }
  $names = @('events.jsonl', 'sessions', 'identity', 'helper.json', 'mods-bridge.json', 'judge-bridge.json', 'judgment-risk.json', 'blocked-targets.json', 'quarantine', 'actions')
  foreach ($name in $names) {
    $path = Join-Path $base $name
    if (Test-Path -LiteralPath $path) {
      Remove-Item -LiteralPath $path -Recurse -Force -ErrorAction SilentlyContinue
    }
  }
  # agent.yaml 只有安装器写入时才有管理标记；标记存在才删配置与备份。
  $marker = Join-Path $base '.axivow-managed.json'
  if (Test-Path -LiteralPath $marker) {
    foreach ($name in @('agent.yaml')) {
      $path = Join-Path $base $name
      if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force -ErrorAction SilentlyContinue }
    }
    Get-ChildItem -LiteralPath $base -Filter 'agent.yaml.bak.*' -File -ErrorAction SilentlyContinue |
      Remove-Item -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $marker -Force -ErrorAction SilentlyContinue
  }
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

$ExeAvailable = Test-Path -LiteralPath $ExePath

Write-Host '==> 移除当前用户的 Claude Code Hook/Mods 集成'
try {
  if ((Test-Path -LiteralPath $UserConfig) -and $ExeAvailable) {
    & $ExePath uninstall --config $UserConfig
    if ($LASTEXITCODE -ne 0) { throw "axivow-agent uninstall 退出码 $LASTEXITCODE" }
    Write-Host '  已移除当前用户的 Hook/Mods 集成'
  } elseif (-not $ExeAvailable) {
    Write-Host '  Agent 二进制缺失，跳过 CLI 撤销；下面按白名单清理 Axivow 自有文件'
  } else {
    Write-Host '  当前用户未找到用户级配置，跳过'
  }
} catch {
  Add-AxivowFailure '移除当前用户 Hook/Mods 集成' $_.Exception.Message
}

Write-Host '==> 执行 purge 清理身份、队列、缓存并恢复防火墙/DNS/代理/hosts'
if ($ExeAvailable) {
  try {
    # 配置缺失或损坏时 purge 会按平台默认路径继续，因此不能因配置不存在
    # 跳过 purge 否则防火墙/DNS 不会被恢复。
    & $ExePath purge --config $MachineConfig
    if ($LASTEXITCODE -eq 3) { Write-Warning '  purge 已登记延迟删除，请查看下面的目录检查结果' }
    elseif ($LASTEXITCODE -ne 0) { throw "axivow-agent purge 退出码 $LASTEXITCODE（部分项失败，见上方输出）" }
    else { Write-Host '  purge 完成' }
  } catch {
    Add-AxivowFailure '执行 purge' $_.Exception.Message
  }
} else {
  Write-Host '  Agent 二进制缺失：按固定路径最小清理，并尝试恢复 Axivow 防火墙规则'
  try {
    $machinePaths = @(
      (Join-Path $StateDir 'identity'),
      (Join-Path $StateDir 'policy-cache.json'),
      (Join-Path $StateDir 'agent-events.jsonl'),
      (Join-Path $StateDir 'queue'),
      (Join-Path $StateDir 'mods-bridge.json'),
      (Join-Path $StateDir 'judge-bridge.json'),
      (Join-Path $StateDir 'helper.json')
    )
    foreach ($path in $machinePaths) {
      if (Test-Path -LiteralPath $path) {
        Remove-Item -LiteralPath $path -Recurse -Force -ErrorAction SilentlyContinue
      }
    }
    Write-Host '  已按白名单删除机器级 Axivow 自有文件'
  } catch {
    Add-AxivowFailure '最小清理机器级文件' $_.Exception.Message
  }
  try {
    Get-NetFirewallRule -Group 'Axivow Egress' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    Get-NetFirewallRule -ErrorAction SilentlyContinue |
      Where-Object { $_.DisplayName -like 'AxivowEgress-*' } |
      Remove-NetFirewallRule
    Write-Host '  已删除 Axivow 防火墙规则'
  } catch {
    Add-AxivowFailure '恢复防火墙规则' $_.Exception.Message
  }
  try { ipconfig /flushdns | Out-Null } catch { }
  Add-AxivowFailure '恢复主机 DNS/代理/hosts' 'Agent 二进制缺失，无法读取并回滚本地 DNS/代理/hosts 状态；请重新安装 Agent 后执行 purge，或按原配置手工恢复'
}

foreach ($dir in @($InstallDir, $StateDir)) {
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

Write-Host "==> 按白名单清理当前用户 Axivow 自有文件 $(Join-Path $env:USERPROFILE '.axivow')"
try {
  Remove-AxivowUserFiles $env:USERPROFILE
  Write-Host '  已清理（保留 .axivow 目录本身与未知/用户自建文件）'
} catch {
  Add-AxivowFailure '清理当前用户 Axivow 文件' $_.Exception.Message
}

Write-Host ''
Write-Host '其他用户需各自在其会话中执行：'
Write-Host '  axivow-agent.exe uninstall --config "$env:USERPROFILE\.axivow\agent.yaml"'
Write-Host '  并按 Axivow 自有文件白名单清理 %USERPROFILE%\.axivow（不要递归删除整个目录）。'
Write-Host ''
if ($script:Failures.Count -eq 0) {
  Write-Host '卸载完成：服务、计划任务、当前用户 Hook/Mods、身份与缓存已清理。'
} else {
  Write-Warning ("卸载未完成，有 {0} 项失败：" -f $script:Failures.Count)
  foreach ($failure in $script:Failures) { Write-Host "  - $failure" }
  Write-Host '请按上方提示手工处理；未确认成功前不要视为已清理。'
}
Write-Host ''
Write-Host '说明：'
Write-Host '  - 正在使用的 axivow-agent.exe 无法被运行中的进程删除；如 purge 已登记 MOVEFILE_DELAY_UNTIL_REBOOT，则重启后删除。'
Write-Host '  - 若上方提示目录删除失败，请重启后删除 C:\Program Files\Axivow 与 C:\ProgramData\Axivow。'
Write-Host '  - 控制台中的端点记录不会因本脚本自动删除；需要时在控制台撤销令牌或删除端点。'
`
