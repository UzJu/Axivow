package httptransport

const installScriptPS1 = `# Axivow Agent 一键安装（Windows，管理员 PowerShell）
# 用法：irm %[1]s/api/v1/install/agent.ps1 | iex
# 保存到本地后执行：irm %[1]s/api/v1/install/agent.ps1?download=1 -OutFile axivow-agent-install.ps1
#                     powershell -ExecutionPolicy RemoteSigned -File .\axivow-agent-install.ps1
# download=1 会为该文件前置 UTF-8 BOM，Windows PowerShell 5.1 才会按 UTF-8 解码中文。
# 采用“机器级 Service + 用户级集成”两层结构：机器级服务使用共享策略缓存，
# 并按 glob 汇总各用户事件 spool；当前管理员安装自己的用户级 Hook。
# 说明：一次性注册码不经环境变量或命令行参数传入；脚本在终端用 Read-Host 隐藏
#       回显读取。重装时先校验既有身份令牌，失效才提示重新输入注册码并备份旧身份
#       目录。部署配置了发布公钥时校验签名，否则仅做 SHA-256 校验并在输出中说明。
$ErrorActionPreference = 'Stop'
# 交互终端下隐藏回显读取；标准输入被重定向（自动化安装）时从 stdin 读取一行。
# 注册码始终只经 stdin 管道交给 enroll，不进入命令行参数或环境变量。
function Read-EnrollmentCode {
  if ([Console]::IsInputRedirected) {
    $line = [Console]::In.ReadLine()
    if ($line) { return $line }
    return ''
  }
  $secure = Read-Host '请粘贴一次性注册码（控制台生成）' -AsSecureString
  return [Runtime.InteropServices.Marshal]::PtrToStringAuto([Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))
}
$Base = '%[1]s'
$AgentBase = '%[2]s'
$GrpcAddr = '%[3]s'
# 公钥以 base64 单行注入：PowerShell 单引号字符串不能跨行，真实 PEM 无法直接内联。
$ReleasePublicKeyB64 = '%[4]s'
$ReleasePublicKey = ''
if ($ReleasePublicKeyB64) {
  $ReleasePublicKey = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($ReleasePublicKeyB64))
}
$GrpcTlsMode = '%[5]s'
$AllowPlaintext = ''
if ($AgentBase -like 'http://*' -and $AgentBase -notlike 'http://127.0.0.1*' -and $AgentBase -notlike 'http://localhost*') {
  $AllowPlaintext = '  allow_plaintext: true'
  Write-Warning '控制平面为明文 HTTP；Agent 配置将允许明文传输注册码与令牌，仅限实验环境。'
}
# gRPC 控制流模式由 Backend 按实际 backend.grpc_tls.enabled 决定：
#   loopback：回环地址，省略 grpc_tls，由 Agent 缺省推导为明文；
#   tls：后端 gRPC 已启用服务端 TLS；
#   insecure：后端仍是明文 gRPC 或控制平面为明文 HTTP，必须显式 allow_insecure。
$GrpcTlsBlock = ''
if ($GrpcTlsMode -eq 'insecure') {
  $GrpcTlsBlock = @(
    '  grpc_tls:'
    '    enabled: false'
    '    allow_insecure: true'
  ) -join [Environment]::NewLine
  Write-Host '错误：本次安装的 gRPC 控制流不加密（已写入 allow_insecure: true），设备令牌会明文传输。仅限实验环境。' -ForegroundColor Red
} elseif ($GrpcTlsMode -eq 'tls') {
  $GrpcTlsBlock = @(
    '  grpc_tls:'
    '    enabled: true'
    '    # ca_file: "C:\ProgramData\Axivow\grpc-ca.pem" # 如后端使用私有 CA；为空时使用系统根证书'
  ) -join [Environment]::NewLine
}
$InstallDir = 'C:\Program Files\Axivow'
$StateDir = 'C:\ProgramData\Axivow'
$ConfigPath = Join-Path $StateDir 'agent.yaml'
$PolicyCache = Join-Path $StateDir 'policy-cache.json'
$FallbackSpool = Join-Path $StateDir 'agent-events.jsonl'
$UserSpoolGlob = 'C:\Users\*\.axivow\events.jsonl'
$UserHomesGlob = 'C:\Users\*'

if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  throw '请以管理员身份运行 PowerShell'
}

Write-Host '==> 查询 Axivow Agent 最新发布（windows/amd64）'
$index = Invoke-RestMethod -Uri "$Base/api/v1/agent-releases?os=windows&arch=amd64"
$release = $index.items | Select-Object -First 1
if (-not $release) { throw '该部署尚未发布 windows/amd64 的 Agent 制品' }

$tmp = Join-Path $env:TEMP ("axivow-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
$zip = Join-Path $tmp 'agent.zip'
Write-Host "==> 下载 $($release.artifact)"
Invoke-WebRequest -Uri "$Base/api/v1/agent-releases/$($release.version)/windows/amd64" -OutFile $zip
$hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
if ($hash -ne $release.file_sha256) { throw "SHA-256 校验失败：$hash" }
if ($ReleasePublicKey) {
  if (-not $release.file_signature) { throw '发布索引缺少 file_signature；该部署要求签名校验，拒绝安装' }
  $pemPath = Join-Path $tmp 'release.pem'
  Set-Content -Path $pemPath -Value $ReleasePublicKey -Encoding ascii
  $sigPath = Join-Path $tmp 'artifact.sig'
  [IO.File]::WriteAllBytes($sigPath, [Convert]::FromBase64String($release.file_signature))
  if (Get-Command openssl -ErrorAction SilentlyContinue) {
    & openssl dgst -sha256 -verify $pemPath -signature $sigPath $zip | Out-Null
    if ($LASTEXITCODE -ne 0) { throw '发布制品签名校验失败' }
    Write-Host '==> 发布签名校验通过'
  } else {
    throw '该部署要求发布验签，但未找到 openssl；拒绝安装'
  }
} else {
  Write-Warning '部署未配置发布公钥，仅校验 SHA-256'
}
Expand-Archive -Path $zip -DestinationPath $tmp -Force

New-Item -ItemType Directory -Force -Path $InstallDir, $StateDir, (Join-Path $StateDir 'identity') | Out-Null

# Windows 不能覆盖正在运行的 .exe：重跑安装（升级）前先停掉服务和开机回退任务，
# 否则 Copy-Item 会因文件占用失败并中断整个安装。
$targetExe = Join-Path $InstallDir 'axivow-agent.exe'
# 记录安装前服务、开机回退任务与 Helper 的运行状态。停服务/停 Helper 以及后续所有
# 步骤都在 try 中，finally 恢复安装前的运行状态：任何一步失败（enroll、sc.exe
# config、二进制复制等）都不能把原本在线的端点留在 Stopped。
$existingService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
$serviceWasRunning = [bool]($existingService -and $existingService.Status -ne 'Stopped')
$bootTask = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
$bootTaskWasRunning = [bool]($bootTask -and $bootTask.State -eq 'Running')
# Helper 使用同一 EXE，必须在复制前停止，并在 finally 中恢复。
$helperTask = Get-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction SilentlyContinue
$helperWasRunning = [bool]($helperTask -and $helperTask.State -eq 'Running')
try {
if ($helperWasRunning) { Stop-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction Stop }
if ($serviceWasRunning) {
  Write-Host '==> 停止正在运行的 AxivowAgent 服务以替换二进制'
  Stop-Service -Name 'AxivowAgent' -Force -ErrorAction Stop
  try { $existingService.WaitForStatus('Stopped', '00:00:30') } catch {}
}
if ($bootTaskWasRunning) { Stop-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction Stop }
$exe = Get-ChildItem $tmp -Filter 'axivow-agent*.exe' | Select-Object -First 1
if (-not $exe) { throw '制品压缩包中未找到 axivow-agent*.exe' }
$copied = $false
for ($i = 0; $i -lt 20; $i++) {
  try {
    Copy-Item $exe.FullName $targetExe -Force -ErrorAction Stop
    $copied = $true
    break
  } catch {
    Start-Sleep -Milliseconds 500
  }
}
if (-not $copied) {
  throw "替换 $targetExe 失败：文件仍被占用，请确认 AxivowAgent 服务已停止后重试"
}

# 既有配置是部署权威来源；升级不得覆盖 CA、策略或采集配置。
if (Test-Path -LiteralPath $ConfigPath) {
  Write-Host "==> 保留既有机器配置 $ConfigPath"
} else {
@"
backend:
  endpoint: "$AgentBase"
  grpc_addr: "$GrpcAddr"
$AllowPlaintext
$GrpcTlsBlock
state:
  identity_dir: '$StateDir\identity'
  policy_cache_file: '$PolicyCache'
  event_spool_file: '$FallbackSpool'
  event_spool_glob: '$UserSpoolGlob'
discovery:
  user_homes_glob: '$UserHomesGlob'
"@ | Set-Content -Path $ConfigPath -Encoding utf8
}
try {
  icacls $ConfigPath /inheritance:r /grant:r '*S-1-5-18:(R,W)' '*S-1-5-32-544:(R,W)' | Out-Null
} catch {
  Write-Warning "无法收紧机器级配置 ACL：$($_.Exception.Message)"
}

# 已注册的端点重跑安装脚本只做升级：先校验既有令牌，失效才备份旧身份并重新注册。
$tokenPath = Join-Path $StateDir 'identity\agent_token'
$installationPath = Join-Path $StateDir 'identity\installation.id'
$identityPath = Join-Path $StateDir 'identity'
if ((Test-Path -LiteralPath $tokenPath) -and (Test-Path -LiteralPath $installationPath)) {
  Write-Host '==> 校验既有设备身份令牌'
  & $targetExe verify --config $ConfigPath
  if ($LASTEXITCODE -eq 0) {
    Write-Host '==> 令牌有效，跳过注册（仅升级）'
  } else {
    Write-Warning '既有设备身份令牌已被控制面拒绝（过期、撤销或端点已删除）。'
    $plain = Read-EnrollmentCode
    if (-not $plain) { throw '未提供注册码，无法重新注册' }
    $backup = Join-Path $StateDir ('identity.bak.' + (Get-Date -Format 'yyyyMMddHHmmss'))
    Move-Item -LiteralPath $identityPath -Destination $backup -ErrorAction Stop
    New-Item -ItemType Directory -Force -Path $identityPath | Out-Null
    Write-Host '==> 重新注册（令牌仅保存在端点本机）'
    $plain | & $targetExe enroll --config $ConfigPath
    if ($LASTEXITCODE -ne 0) {
      Remove-Item -LiteralPath $identityPath -Recurse -Force -ErrorAction SilentlyContinue
      Move-Item -LiteralPath $backup -Destination $identityPath -ErrorAction SilentlyContinue
      throw '重新注册失败，已恢复旧身份目录'
    }
    Write-Host "  旧身份已备份到 $backup"
  }
} else {
  Write-Host '==> 注册（令牌仅保存在端点本机）'
  $plain = Read-EnrollmentCode
  if (-not $plain) { throw '未提供注册码' }
  $plain | & $targetExe enroll --config $ConfigPath
  if ($LASTEXITCODE -ne 0) { throw '注册失败' }
  Write-Host '注册完成：令牌仅保存在端点本机（身份目录权限已收紧），控制台不回显。'
}

Write-Host '==> 注册系统服务'
$exePath = Join-Path $InstallDir 'axivow-agent.exe'
$binPath = '"' + $exePath + '" run --config "' + $ConfigPath + '"'
$service = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
if ($service) {
  Write-Host '  服务已存在，更新二进制路径与启动类型'
  # sc.exe 的 binPath 值含空格与内部引号：整体加引号，内部引号用 \" 转义；
  # 通过 Start-Process 原样传入命令行，避免 PowerShell 5.1 重新加引号破坏参数。
  $scArgs = 'config AxivowAgent binPath= "\"{0}\" run --config \"{1}\"" start= auto' -f $exePath, $ConfigPath
  $scProc = Start-Process -FilePath 'sc.exe' -ArgumentList $scArgs -Wait -PassThru -NoNewWindow
  if ($scProc.ExitCode -ne 0) { throw "更新 AxivowAgent 服务配置失败（sc.exe config 退出码 $($scProc.ExitCode)）" }
} else {
  New-Service -Name 'AxivowAgent' -BinaryPathName $binPath -StartupType Automatic -DisplayName 'Axivow Endpoint Agent'
}
$serviceStarted = $false
try {
  Start-Service -Name 'AxivowAgent' -ErrorAction Stop
  $status = (Get-Service -Name 'AxivowAgent').Status
  if ($status -ne 'Running') { throw "服务状态为 $status" }
  $serviceStarted = $true
  Write-Host '  服务已启动（SCM 服务模式）'
} catch {
  Write-Warning ("服务未能启动（旧版二进制不支持 SCM 服务模式或启动失败）：{0}" -f $_.Exception.Message)
}
if ($serviceStarted) {
  # 服务可用时清理旧版二进制遗留的开机启动回退任务；任务不存在属正常情况。
  try {
    Unregister-ScheduledTask -TaskName 'AxivowAgentBoot' -Confirm:$false -ErrorAction Stop
    Write-Host '  已删除旧的启动回退任务 AxivowAgentBoot'
  } catch {}
} else {
  Write-Warning '将注册开机启动回退任务 AxivowAgentBoot（以 SYSTEM 身份运行 agent run），安装继续'
  try {
    $bootAction = New-ScheduledTaskAction -Execute $exePath -Argument ('run --config "{0}"' -f $ConfigPath)
    Register-ScheduledTask -TaskName 'AxivowAgentBoot' -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Action $bootAction -Description 'Axivow Agent startup fallback' -Force | Out-Null
    Write-Host '  已注册开机启动回退任务 AxivowAgentBoot；服务恢复可用后重新运行安装脚本会自动删除该任务。'
  } catch {
    Write-Warning ("启动回退任务注册失败：{0}；Agent 可能无法在开机后自动运行" -f $_.Exception.Message)
  }
}

# 解析 DeepSeek Harness profile：优先 desktop（桌面版实际使用），否则第一个
# 已初始化的 profile。空值表示未安装或未初始化。
function Get-AxivowDshProfile([string]$UserHome) {
  $root = Join-Path $UserHome '.dsh\profiles'
  if (-not (Test-Path -LiteralPath $root)) { return '' }
  if (Test-Path -LiteralPath (Join-Path $root 'desktop\package.json')) { return 'desktop' }
  $candidates = Get-ChildItem -LiteralPath $root -Directory -ErrorAction SilentlyContinue |
    Where-Object { Test-Path -LiteralPath (Join-Path $_.FullName 'package.json') } |
    Sort-Object Name
  if ($candidates) { return $candidates[0].Name }
  return ''
}

# 用户级配置：Hook 只读共享策略缓存，事件写入该用户自己的 spool。既有配置
# 永不覆盖；可选产品只在用户显式选择时写入 integrations 段。
function New-AxivowUserConfig([string]$UserHome) {
  $dir = Join-Path $UserHome '.axivow'
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  $path = Join-Path $dir 'agent.yaml'
  if (Test-Path -LiteralPath $path) {
    Write-Host "  保留既有用户配置 $path"
    return $path
  }
  $dshProfile = Get-AxivowDshProfile $UserHome
  $enableDsh = $false
  if ($dshProfile -and $UserHome -eq $env:USERPROFILE -and [Environment]::UserInteractive -and -not [Console]::IsInputRedirected) {
    $answer = Read-Host ("检测到 DeepSeek Harness profile「{0}」。是否为本用户接入 Axivow（显式 opt-in，默认否）？[y/N]" -f $dshProfile)
    if ($answer -match '^(y|yes)$') { $enableDsh = $true }
  }
  @"
backend:
  endpoint: "$AgentBase"
  grpc_addr: "$GrpcAddr" # Hook 不建立 gRPC 连接，只读共享策略缓存
$AllowPlaintext
$GrpcTlsBlock
state:
  identity_dir: '$dir\identity'
  policy_cache_file: '$PolicyCache'
  event_spool_file: '$dir\events.jsonl'
"@ | Set-Content -Path $path -Encoding utf8
  if ($enableDsh) {
    @"
integrations:
  deepseek_harness:
    enabled: true
    profile: "$dshProfile"
"@ | Add-Content -Path $path -Encoding utf8
    Write-Host "  已写入 DeepSeek Harness 接入（profile=$dshProfile）"
  } elseif ($dshProfile) {
    Write-Host "  检测到 DeepSeek Harness profile「$dshProfile」，但未启用接入（默认 opt-in=false）"
  }
  return $path
}

# 逐产品核对安装结果；设备注册成功不依赖任何产品集成是否写入。
function Show-AxivowProductStatus([string]$UserHome) {
  $claude = '未安装或未写入'
  $settings = Join-Path $UserHome '.claude\settings.json'
  if ((Test-Path -LiteralPath $settings) -and (Select-String -LiteralPath $settings -Pattern 'AXIVOW_MANAGED_HOOK=1' -Quiet)) {
    $claude = '已写入 Hook'
  }
  $dsh = '未启用或未安装'
  $dshStates = Get-ChildItem -Path (Join-Path $UserHome '.axivow') -Filter 'deepseek-harness-*.json' -ErrorAction SilentlyContinue |
    Select-Object -First 1
  if ($dshStates) {
    if (Select-String -LiteralPath $dshStates.FullName -Pattern '"mode"\s*:\s*"bundle"' -Quiet) {
      $dsh = '已注册 bundle'
    } else {
      $dsh = '已写入但未完成注册'
    }
  }
  Write-Host "  - Claude Code：$claude"
  Write-Host "  - DeepSeek Harness：$dsh"
}

Write-Host '==> 为当前管理员安装用户级 AI Agent 集成（逐产品结果独立）'
$currentConfig = New-AxivowUserConfig $env:USERPROFILE
# Mods 插件以普通用户运行，必须读取该用户自己的 bridge 状态副本（0600）；
# 机器级共享状态由服务写入且 ACL 收紧，插件不能用它。
$currentModsState = Join-Path $env:USERPROFILE '.axivow\mods-bridge.json'
& (Join-Path $InstallDir 'axivow-agent.exe') install --config $currentConfig --mods-state $currentModsState
if ($LASTEXITCODE -ne 0) {
  # 可选产品未安装会让 install 返回非 0；这不是设备注册失败。
  Write-Warning "部分产品集成未安装（install 退出码 $LASTEXITCODE）；逐产品结果如下"
}
Show-AxivowProductStatus $env:USERPROFILE

Write-Host '==> 注册当前用户的登录 Helper'
try {
  $helperAction = New-ScheduledTaskAction -Execute (Join-Path $InstallDir 'axivow-agent.exe') -Argument ('helper --config "{0}" --ensure-integration' -f $currentConfig)
  $helperTrigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
  Register-ScheduledTask -TaskName 'AxivowAgentHelper' -Action $helperAction -Trigger $helperTrigger -Description 'Axivow per-user agent helper' -Force | Out-Null
  Write-Host '  已注册登录任务 AxivowAgentHelper'
} catch {
  Write-Warning ('登录 Helper 注册失败：{0}；该用户可手动运行 axivow-agent.exe helper --config "{1}" --ensure-integration' -f $_.Exception.Message, $currentConfig)
}

Write-Host '==> 为其他已存在的用户 Profile 写入用户级配置（不跨用户执行命令）'
try { $profiles = Get-ChildItem -Path 'C:\Users' -Directory -ErrorAction Stop } catch { $profiles = @() }
foreach ($prof in $profiles) {
  if ($prof.Name -in @('Public', 'Default', 'Default User', 'All Users')) { continue }
  if ($prof.FullName -eq $env:USERPROFILE) { continue }
  try {
    $owner = (Get-Acl -LiteralPath $prof.FullName).Owner
    if (-not $owner) { continue }
    $otherConfig = New-AxivowUserConfig $prof.FullName
    icacls (Split-Path $otherConfig) /grant:r "${owner}:(OI)(CI)(R,W)" | Out-Null
    icacls $otherConfig /grant:r "${owner}:(R,W)" | Out-Null
    Write-Host "  已写入 $otherConfig；该用户仍需在自己的会话中执行 install。"
  } catch {
    Write-Warning "跳过 $($prof.Name)：$($_.Exception.Message)"
  }
}

# 服务未注册/未 active 且没有可用的开机回退任务时，安装视为失败并以错误结束，
# 不再打印“安装完成”。
$installedService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
$bootFallback = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
if (-not ($installedService -and $installedService.Status -eq 'Running') -and -not $bootFallback) {
  throw '安装未完成：AxivowAgent 服务未运行且开机回退任务未注册，请检查服务配置后重新运行安装脚本'
}
} finally {
  # 恢复安装前的运行状态：失败路径不得把原本在线的端点留在 Stopped。成功路径上
  # 服务与 Helper 已由脚本启动，这些恢复动作是 no-op。
  if ($helperWasRunning) {
    try {
      $restoredHelper = Get-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction SilentlyContinue
      if ($restoredHelper -and $restoredHelper.State -ne 'Running') { Start-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction Stop }
    } catch { Write-Warning ("恢复 Helper 失败：{0}" -f $_.Exception.Message) }
  }
  if ($serviceWasRunning) {
    try {
      $restoredService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
      if ($restoredService -and $restoredService.Status -ne 'Running') { Start-Service -Name 'AxivowAgent' -ErrorAction Stop }
    } catch { Write-Warning ("恢复 AxivowAgent 服务失败：{0}；请手动执行 Start-Service AxivowAgent" -f $_.Exception.Message) }
  }
  if ($bootTaskWasRunning) {
    try {
      $restoredBoot = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
      if ($restoredBoot -and $restoredBoot.State -ne 'Running') { Start-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction Stop }
    } catch { Write-Warning ("恢复开机回退任务失败：{0}" -f $_.Exception.Message) }
  }
}

Write-Host ''
Write-Host '安装完成。'
Write-Host "  - 策略缓存由机器级服务写入：$PolicyCache；用户 Hook 只读取这份共享缓存。"
Write-Host '  - 事件由各用户 Hook 写入 C:\Users\<用户>\.axivow\events.jsonl（用户私有），服务按 C:\Users\*\.axivow\events.jsonl 汇总。'
Write-Host '  - 可选产品（Claude Code / DeepSeek Harness 等）由 integrations.<product>.enabled 显式开启；未开启时只做只读发现。'
Write-Host '  - DeepSeek Harness 需先由 dsh 初始化 profile，再设置 integrations.deepseek_harness.enabled=true 与 profile。'
Write-Host '  - 其他用户需各自执行: axivow-agent.exe install --config "$env:USERPROFILE\.axivow\agent.yaml"'
Write-Host ("  - 卸载: irm {0}/api/v1/install/uninstall-agent.ps1 | iex（会同时删除 AxivowAgentBoot 回退任务）" -f $Base)
Write-Host '  - 当前制品仅做 SHA-256 校验，生产环境需补充发布签名验证。'
Write-Host '  - 系统权限与 Hook 效果需人工验证。'
`
