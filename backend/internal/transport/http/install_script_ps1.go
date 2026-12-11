package httptransport

const installScriptPS1 = `# Axivow Agent installer (Windows, Administrator PowerShell)
# Usage: irm %[1]s/api/v1/install/agent.ps1 | iex
# Save to a file and run: irm %[1]s/api/v1/install/agent.ps1?download=1 -OutFile axivow-agent-install.ps1
#                         powershell -ExecutionPolicy RemoteSigned -File .\axivow-agent-install.ps1
# This script is ASCII-only so Windows PowerShell 5.1 can parse it regardless of code page.
# Layout: a machine-level service holds the device token and shared policy cache, and
# aggregates per-user event spools; the invoking administrator also gets a per-user Hook.
# Credentials: the reusable install key or a one-time enrollment code is never passed via
# environment variables. The code is read from a restricted file, a redirected stdin, or a
# hidden Read-Host prompt, then piped to "enroll" on stdin. Reinstalls verify the existing
# token first and only re-enroll when the control plane rejects it; -ReEnroll forces
# re-enrollment so a new department-scoped credential takes effect.
param(
  [string]$InstallKey = '',
  [string]$EnrollmentCodeFile = '',
  [switch]$NonInteractive,
  [switch]$ReEnroll
)
$ErrorActionPreference = 'Stop'
# Interactive terminals use a hidden prompt. Automation should pass -InstallKey or
# -EnrollmentCodeFile (0400/0600). -NonInteractive fails instead of prompting.
function Read-EnrollmentCode {
  if ($EnrollmentCodeFile) {
    if (-not (Test-Path -LiteralPath $EnrollmentCodeFile -PathType Leaf)) {
      throw "Enrollment code file not found: $EnrollmentCodeFile"
    }
    $line = @(Get-Content -LiteralPath $EnrollmentCodeFile -TotalCount 1 -ErrorAction Stop)[0]
    $code = "$line".Trim()
    if (-not $code) { throw "Enrollment code file is empty: $EnrollmentCodeFile" }
    return $code
  }
  if ($InstallKey) { return $InstallKey }
  if ($NonInteractive) { throw 'Non-interactive install requires -InstallKey or -EnrollmentCodeFile' }
  if ([Console]::IsInputRedirected) {
    $line = [Console]::In.ReadLine()
    if ($line) { return $line }
    return ''
  }
  $secure = Read-Host 'Paste a one-time enrollment code (generated in the console)' -AsSecureString
  return [Runtime.InteropServices.Marshal]::PtrToStringAuto([Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))
}

# Only remove the code file after a successful enrollment; keep it for retry on failure.
function Remove-EnrollmentCodeFile {
  if ($EnrollmentCodeFile) {
    Remove-Item -LiteralPath $EnrollmentCodeFile -Force -ErrorAction SilentlyContinue
    Write-Host "  Removed enrollment code file $EnrollmentCodeFile"
  }
}
$Base = '%[1]s'
$AgentBase = '%[2]s'
$GrpcAddr = '%[3]s'
# The public key is injected as a single-line base64 value because PowerShell
# single-quoted strings cannot span lines.
$ReleasePublicKeyB64 = '%[4]s'
$ReleasePublicKey = ''
if ($ReleasePublicKeyB64) {
  $ReleasePublicKey = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($ReleasePublicKeyB64))
}
$GrpcTlsMode = '%[5]s'
$AllowPlaintext = ''
if ($AgentBase -like 'http://*' -and $AgentBase -notlike 'http://127.0.0.1*' -and $AgentBase -notlike 'http://localhost*') {
  $AllowPlaintext = '  allow_plaintext: true'
  Write-Host 'Note: the control plane uses plaintext HTTP; enrollment codes and device tokens are not transport-encrypted. Lab use only.'
}
# The gRPC mode is decided by the backend's actual grpc_tls setting:
#   loopback: omit grpc_tls; the Agent derives plaintext from the loopback address.
#   tls: the backend serves gRPC with server TLS.
#   insecure: plaintext gRPC or plaintext HTTP control plane; allow_insecure is explicit.
$GrpcTlsBlock = ''
if ($GrpcTlsMode -eq 'insecure') {
  $GrpcTlsBlock = @(
    '  grpc_tls:'
    '    enabled: false'
    '    allow_insecure: true'
  ) -join [Environment]::NewLine
  Write-Host 'Note: the gRPC control stream is not encrypted (allow_insecure: true); device tokens travel in plaintext. Lab use only.'
} elseif ($GrpcTlsMode -eq 'tls') {
  $GrpcTlsBlock = @(
    '  grpc_tls:'
    '    enabled: true'
    '    # ca_file: "C:\ProgramData\Axivow\grpc-ca.pem" # Set this for a private CA; otherwise system roots are used'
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
  throw 'Run PowerShell as Administrator'
}

Write-Host '==> Resolving the latest Axivow Agent release (windows/amd64)'
$index = Invoke-RestMethod -Uri "$Base/api/v1/agent-releases?os=windows&arch=amd64"
$release = $index.items | Select-Object -First 1
if (-not $release) { throw 'This deployment has no published windows/amd64 Agent artifact' }

$tmp = Join-Path $env:TEMP ("axivow-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
$zip = Join-Path $tmp 'agent.zip'
Write-Host "==> Latest release: $($release.version) (windows/amd64)"
Write-Host "==> Downloading $($release.artifact)"
Invoke-WebRequest -Uri "$Base/api/v1/agent-releases/$($release.version)/windows/amd64" -OutFile $zip
$hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
if ($hash -ne $release.file_sha256) { throw "SHA-256 verification failed: $hash" }
if ($ReleasePublicKey) {
  if (-not $release.file_signature) { throw 'The release index is missing file_signature; this deployment requires signature verification' }
  $pemPath = Join-Path $tmp 'release.pem'
  Set-Content -Path $pemPath -Value $ReleasePublicKey -Encoding ascii
  $sigPath = Join-Path $tmp 'artifact.sig'
  [IO.File]::WriteAllBytes($sigPath, [Convert]::FromBase64String($release.file_signature))
  if (Get-Command openssl -ErrorAction SilentlyContinue) {
    & openssl dgst -sha256 -verify $pemPath -signature $sigPath $zip | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Release artifact signature verification failed' }
    Write-Host '==> Release signature verified'
  } else {
    throw 'This deployment requires release signature verification but openssl was not found; refusing to install'
  }
} else {
  Write-Host 'Note: verifying SHA-256 only; production deployments should add release signature verification (agent_releases.public_key_file).'
}
Expand-Archive -Path $zip -DestinationPath $tmp -Force

New-Item -ItemType Directory -Force -Path $InstallDir, $StateDir, (Join-Path $StateDir 'identity') | Out-Null

# Windows cannot overwrite a running .exe. Stop the service and boot fallback before
# copying; otherwise Copy-Item fails on a locked file and aborts the installation.
$targetExe = Join-Path $InstallDir 'axivow-agent.exe'
# Record the pre-install state of the service, boot fallback and helper. All steps that
# stop or replace them run inside try; finally restores the previous running state so a
# failed enroll/sc.exe/copy never leaves an otherwise online endpoint in Stopped.
$existingService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
$serviceWasRunning = [bool]($existingService -and $existingService.Status -ne 'Stopped')
$bootTask = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
$bootTaskWasRunning = [bool]($bootTask -and $bootTask.State -eq 'Running')
# The helper uses the same EXE; stop it before copying and restore it in finally.
$helperTask = Get-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction SilentlyContinue
$helperWasRunning = [bool]($helperTask -and $helperTask.State -eq 'Running')
try {
if ($helperWasRunning) { Stop-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction Stop }
if ($serviceWasRunning) {
  Write-Host '==> Stopping the running AxivowAgent service to replace the binary'
  Stop-Service -Name 'AxivowAgent' -Force -ErrorAction Stop
  try { $existingService.WaitForStatus('Stopped', '00:00:30') } catch {}
}
if ($bootTaskWasRunning) { Stop-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction Stop }
$exe = Get-ChildItem $tmp -Filter 'axivow-agent*.exe' | Select-Object -First 1
if (-not $exe) { throw 'No axivow-agent*.exe found in the artifact archive' }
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
  throw "Failed to replace ${targetExe}: the file is still in use. Confirm the AxivowAgent service stopped and retry"
}

# An existing config is authoritative for the deployment; upgrades must not overwrite it.
# The control-plane address, however, follows the console the installer came from: when a
# reinstall is run from a different deployment, update endpoint/grpc_addr (with a backup)
# so enroll/verify and the service actually talk to the new control plane.
if (Test-Path -LiteralPath $ConfigPath) {
  $configText = Get-Content -LiteralPath $ConfigPath -Raw
  $updatedText = $configText -replace '(?m)^  endpoint:.*$', ('  endpoint: "' + $AgentBase + '"') -replace '(?m)^  grpc_addr:.*$', ('  grpc_addr: "' + $GrpcAddr + '"')
  if ($updatedText -ne $configText) {
    Copy-Item -LiteralPath $ConfigPath -Destination ($ConfigPath + '.bak.' + (Get-Date -Format 'yyyyMMddHHmmss')) -Force
    Set-Content -LiteralPath $ConfigPath -Value $updatedText -Encoding utf8
    Write-Host "==> Updated backend endpoint in existing config $ConfigPath"
  } else {
    Write-Host "==> Keeping the existing machine config $ConfigPath"
  }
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
# The installer applies integrations to every detected user profile; keep it on so the
# periodic repair pass reaches users who install Claude Code/Qoder later.
integrations:
  install_all_users: true
"@ | Set-Content -Path $ConfigPath -Encoding utf8
}
try {
  icacls $ConfigPath /inheritance:r /grant:r '*S-1-5-18:(R,W)' '*S-1-5-32-544:(R,W)' | Out-Null
} catch {
  Write-Warning "Could not tighten machine config ACL: $($_.Exception.Message)"
}

# Reinstalling a registered endpoint only upgrades it: verify the existing token first and
# re-enroll only when the control plane rejects it. -ReEnroll forces re-enrollment.
$tokenPath = Join-Path $StateDir 'identity\agent_token'
$installationPath = Join-Path $StateDir 'identity\installation.id'
$identityPath = Join-Path $StateDir 'identity'
$identityRegistered = (Test-Path -LiteralPath $tokenPath) -and (Test-Path -LiteralPath $installationPath)
if ($identityRegistered -and $ReEnroll) {
  Write-Host '==> Re-enrolling with the provided credential'
  $plain = Read-EnrollmentCode
  if (-not $plain) { throw 'No enrollment code provided; cannot re-enroll' }
  $plain | & $targetExe enroll --config $ConfigPath
  if ($LASTEXITCODE -ne 0) { throw 'Re-enrollment failed; the previous identity was kept' }
  Write-Host '  Re-enrolled; the new department scope is applied'
  Remove-EnrollmentCodeFile
} elseif ($identityRegistered) {
  Write-Host '==> Verifying the existing device identity token'
  & $targetExe verify --config $ConfigPath
  if ($LASTEXITCODE -eq 0) {
    Write-Host '==> Token is valid; skipping enrollment (upgrade only)'
  } else {
    Write-Warning 'The existing device identity token was rejected by the control plane (expired, revoked, or endpoint deleted).'
    $plain = Read-EnrollmentCode
    if (-not $plain) { throw 'No enrollment code provided; cannot re-enroll' }
    $backup = Join-Path $StateDir ('identity.bak.' + (Get-Date -Format 'yyyyMMddHHmmss'))
    Move-Item -LiteralPath $identityPath -Destination $backup -ErrorAction Stop
    New-Item -ItemType Directory -Force -Path $identityPath | Out-Null
    # Reinstalls reuse the original device identity so the console does not accumulate
    # duplicate endpoint records.
    $oldInstallation = Join-Path $backup 'installation.id'
    if (Test-Path -LiteralPath $oldInstallation -PathType Leaf) {
      Copy-Item -LiteralPath $oldInstallation -Destination (Join-Path $identityPath 'installation.id') -Force
    }
    Write-Host '==> Re-enrolling (the token stays on this endpoint only)'
    $plain | & $targetExe enroll --config $ConfigPath
    if ($LASTEXITCODE -ne 0) {
      Remove-Item -LiteralPath $identityPath -Recurse -Force -ErrorAction SilentlyContinue
      Move-Item -LiteralPath $backup -Destination $identityPath -ErrorAction SilentlyContinue
      throw 'Re-enrollment failed; the previous identity directory was restored'
    }
    Write-Host "  Previous identity backed up to $backup"
    Remove-EnrollmentCodeFile
  }
} else {
  Write-Host '==> Enrolling (the token stays on this endpoint only)'
  $plain = Read-EnrollmentCode
  if (-not $plain) { throw 'No enrollment code provided' }
  $plain | & $targetExe enroll --config $ConfigPath
  if ($LASTEXITCODE -ne 0) { throw 'Enrollment failed' }
  Write-Host 'Enrollment complete: the token is stored only on this endpoint (identity directory permissions tightened); the console never shows it.'
  Remove-EnrollmentCodeFile
}

Write-Host '==> Registering the system service'
$exePath = Join-Path $InstallDir 'axivow-agent.exe'
$binPath = '"' + $exePath + '" run --config "' + $ConfigPath + '"'
$service = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
if ($service) {
  Write-Host '  Service exists; updating the binary path and startup type'
  # sc.exe binPath contains spaces and inner quotes: wrap the value and escape inner
  # quotes with \". Start-Process passes the command line through unchanged so
  # PowerShell 5.1 does not re-quote and corrupt the arguments.
  $scArgs = 'config AxivowAgent binPath= "\"{0}\" run --config \"{1}\"" start= auto' -f $exePath, $ConfigPath
  $scProc = Start-Process -FilePath 'sc.exe' -ArgumentList $scArgs -Wait -PassThru -NoNewWindow
  if ($scProc.ExitCode -ne 0) { throw "Failed to update the AxivowAgent service configuration (sc.exe config exit code $($scProc.ExitCode))" }
} else {
  New-Service -Name 'AxivowAgent' -BinaryPathName $binPath -StartupType Automatic -DisplayName 'Axivow Endpoint Agent'
}
$serviceStarted = $false
try {
  Start-Service -Name 'AxivowAgent' -ErrorAction Stop
  $status = (Get-Service -Name 'AxivowAgent').Status
  if ($status -ne 'Running') { throw "Service status is $status" }
  $serviceStarted = $true
  Write-Host '  Service started (SCM mode)'
} catch {
  Write-Warning ("Service failed to start (the old binary may not support SCM service mode, or startup failed): {0}" -f $_.Exception.Message)
}
if ($serviceStarted) {
  # When the service works, remove the legacy boot fallback task. A missing task is fine.
  try {
    Unregister-ScheduledTask -TaskName 'AxivowAgentBoot' -Confirm:$false -ErrorAction Stop
    Write-Host '  Removed the legacy AxivowAgentBoot fallback task'
  } catch {}
} else {
  Write-Warning 'Registering the AxivowAgentBoot startup fallback task (runs agent run as SYSTEM); installation continues'
  try {
    $bootAction = New-ScheduledTaskAction -Execute $exePath -Argument ('run --config "{0}"' -f $ConfigPath)
    Register-ScheduledTask -TaskName 'AxivowAgentBoot' -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Action $bootAction -Description 'Axivow Agent startup fallback' -Force | Out-Null
    Write-Host '  Registered the AxivowAgentBoot startup fallback task; re-running the installer removes it once the service is healthy.'
  } catch {
    Write-Warning ("Startup fallback task registration failed: {0}; the Agent may not start automatically after boot" -f $_.Exception.Message)
  }
}

# Resolve the DeepSeek Harness profile: prefer desktop (the desktop app's actual profile),
# otherwise the first initialized profile. Empty means not installed or not initialized.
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

# Per-user config: Hooks read the shared policy cache and write events to this user's own
# spool. Existing config is never overwritten; optional products are only added when the
# user explicitly opts in.
function New-AxivowUserConfig([string]$UserHome) {
  $dir = Join-Path $UserHome '.axivow'
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  $path = Join-Path $dir 'agent.yaml'
  if (Test-Path -LiteralPath $path) {
    # Keep user integrations but follow the current control-plane address on reinstall.
    $userText = Get-Content -LiteralPath $path -Raw
    $userUpdated = $userText -replace '(?m)^  endpoint:.*$', ('  endpoint: "' + $AgentBase + '"') -replace '(?m)^  grpc_addr:.*$', ('  grpc_addr: "' + $GrpcAddr + '"')
    if ($userUpdated -ne $userText) {
      Copy-Item -LiteralPath $path -Destination ($path + '.bak.' + (Get-Date -Format 'yyyyMMddHHmmss')) -Force
      Set-Content -LiteralPath $path -Value $userUpdated -Encoding utf8
      Write-Host "  Updated backend endpoint in existing user config $path"
    } else {
      Write-Host "  Keeping the existing user config $path"
    }
    return $path
  }
  $dshProfile = Get-AxivowDshProfile $UserHome
  $enableDsh = $false
  if ($dshProfile -and $UserHome -eq $env:USERPROFILE -and [Environment]::UserInteractive -and -not [Console]::IsInputRedirected) {
    $answer = Read-Host ("Detected DeepSeek Harness profile '{0}'. Enable Axivow for this user (explicit opt-in, default no)? [y/N]" -f $dshProfile)
    if ($answer -match '^(y|yes)$') { $enableDsh = $true }
  }
  @"
backend:
  endpoint: "$AgentBase"
  grpc_addr: "$GrpcAddr" # Hooks do not open gRPC; they only read the shared policy cache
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
    Write-Host "  Wrote DeepSeek Harness integration (profile=$dshProfile)"
  } elseif ($dshProfile) {
    Write-Host "  Detected DeepSeek Harness profile '$dshProfile' but did not enable it (opt-in=false)"
  }
  return $path
}

Write-Host '==> Configuring AI Agent integrations for the current administrator'
$currentConfig = New-AxivowUserConfig $env:USERPROFILE
# The Mods plugin runs as the user and must read that user's own bridge state copy (0600).
# The machine-level shared state is written by the service with a tightened ACL.
$currentModsState = Join-Path $env:USERPROFILE '.axivow\mods-bridge.json'
& (Join-Path $InstallDir 'axivow-agent.exe') install --config $currentConfig --mods-state $currentModsState
if ($LASTEXITCODE -ne 0) {
  # A missing optional product makes install return non-zero; the CLI already printed
  # one authoritative status line per product.
  Write-Warning "One or more product integrations were skipped or failed (install exit code $LASTEXITCODE)"
}

Write-Host '==> Registering the per-user logon helper'
try {
  # A scheduled task that runs a console program shows a visible window. Use a wscript
  # launcher with window style 0 so the helper starts hidden; its stderr log is not shown.
  $helperLauncher = Join-Path $StateDir 'helper-hidden.vbs'
  $vbs = @'
' Axivow per-user helper launcher: start the helper without a console window.
Set sh = CreateObject("WScript.Shell")
If WScript.Arguments.Count < 2 Then WScript.Quit 2
q = Chr(34)
cmd = q & WScript.Arguments(0) & q & " helper --config " & q & WScript.Arguments(1) & q & " --ensure-integration"
sh.Run cmd, 0, False
'@
  Set-Content -LiteralPath $helperLauncher -Value $vbs -Encoding Ascii
  $helperAction = New-ScheduledTaskAction -Execute (Join-Path $env:SystemRoot 'System32\wscript.exe') -Argument ('//B //Nologo "{0}" "{1}" "{2}"' -f $helperLauncher, (Join-Path $InstallDir 'axivow-agent.exe'), $currentConfig)
  $helperTrigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
  Register-ScheduledTask -TaskName 'AxivowAgentHelper' -Action $helperAction -Trigger $helperTrigger -Description 'Axivow per-user agent helper' -Force | Out-Null
  Write-Host '  Registered the AxivowAgentHelper logon task (hidden window)'
} catch {
  Write-Warning ('Failed to register the logon helper: {0}; the user can run axivow-agent.exe helper --config "{1}" --ensure-integration manually' -f $_.Exception.Message, $currentConfig)
}

Write-Host '==> Installing integrations for other detected users'
& (Join-Path $InstallDir 'axivow-agent.exe') install --all-users --config $ConfigPath
if ($LASTEXITCODE -ne 0) { Write-Warning "All-users integration pass returned $LASTEXITCODE; the repair timer/task will retry" }

# If neither the service nor the boot fallback is available, fail instead of reporting
# "installation complete".
$installedService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
$bootFallback = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
if (-not ($installedService -and $installedService.Status -eq 'Running') -and -not $bootFallback) {
  throw 'Installation incomplete: the AxivowAgent service is not running and no boot fallback task is registered. Check the service config and re-run the installer.'
}
} finally {
  # Restore the pre-install running state: a failed path must not leave an otherwise online
  # endpoint in Stopped. On success the service and helper are already running, so these
  # restores are no-ops.
  if ($helperWasRunning) {
    try {
      $restoredHelper = Get-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction SilentlyContinue
      if ($restoredHelper -and $restoredHelper.State -ne 'Running') { Start-ScheduledTask -TaskName 'AxivowAgentHelper' -ErrorAction Stop }
    } catch { Write-Warning ("Failed to restore the helper: {0}" -f $_.Exception.Message) }
  }
  if ($serviceWasRunning) {
    try {
      $restoredService = Get-Service -Name 'AxivowAgent' -ErrorAction SilentlyContinue
      if ($restoredService -and $restoredService.Status -ne 'Running') { Start-Service -Name 'AxivowAgent' -ErrorAction Stop }
    } catch { Write-Warning ("Failed to restore the AxivowAgent service: {0}; run Start-Service AxivowAgent manually" -f $_.Exception.Message) }
  }
  if ($bootTaskWasRunning) {
    try {
      $restoredBoot = Get-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction SilentlyContinue
      if ($restoredBoot -and $restoredBoot.State -ne 'Running') { Start-ScheduledTask -TaskName 'AxivowAgentBoot' -ErrorAction Stop }
    } catch { Write-Warning ("Failed to restore the boot fallback task: {0}" -f $_.Exception.Message) }
  }
}

Write-Host ''
Write-Host ''
Write-Host "Axivow Agent $($release.version) installed successfully."
Write-Host "  Version    $($release.version) (windows/amd64)"
Write-Host "  Endpoint   $AgentBase (gRPC $GrpcAddr)"
Write-Host '  Service    Get-Service AxivowAgent'
Write-Host "  Config     $ConfigPath"
Write-Host '  Logs       Windows Event Viewer (Application log) and the AxivowAgentBoot task history'
Write-Host '  Spool      C:\Users\<user>\.axivow\events.jsonl per user; the service aggregates C:\Users\*\.axivow\events.jsonl'
Write-Host "  Cache      $PolicyCache (machine-wide, read-only for user Hooks)"
Write-Host ("  Uninstall  irm {0}/api/v1/install/uninstall-agent.ps1 | iex" -f $Base)
Write-Host '  Verify     docs/operations/agent-manual-test.md'
Write-Host ''
Write-Host 'The endpoint should appear in Console > Assets & Endpoints > Endpoints with status online.'
Write-Host 'Other users with detected Claude Code/Qoder were configured automatically; users without it are picked up by the periodic repair task.'
`
