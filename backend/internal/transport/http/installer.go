package httptransport

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// installerVersion is used when no release is available to pin.
const installerVersionFallback = "latest"

// publicBase builds the externally reachable base URL from the request so the
// installer targets the same deployment the operator is using.
func publicBase(r *http.Request) string {
	scheme := "https"
	if r.TLS == nil {
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			scheme = proto
		} else {
			scheme = "http"
		}
	}
	return scheme + "://" + r.Host
}

// handleInstallScript serves a one-command installer for macOS/Linux:
//
//	curl -fsSL https://<host>/api/v1/install/agent.sh | sudo sh
//
// The script downloads the signed artifact, verifies its SHA-256, installs the
// binary and config, prompts once for the enrollment code on the terminal
// (never via URL/env), enrolls, installs the OS service, and installs the
// Claude Code hook for the invoking user. The per-Agent Bearer token issued
// during enrollment is stored by the Agent itself in its identity directory
// (0600) and never echoed back to the console or the script output.
func (s *server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	base, agentBase, grpcAddr := s.installerEndpoints(r)
	_, _ = fmt.Fprintf(w, installScript, base, s.latestReleaseVersion(r), agentBase, grpcAddr)
}

func (s *server) handleInstallScriptPS1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	base, agentBase, grpcAddr := s.installerEndpoints(r)
	_, _ = fmt.Fprintf(w, installScriptPS1, base, s.latestReleaseVersion(r), agentBase, grpcAddr)
}

// installerEndpoints derives the public base, the Agent HTTP base and the
// gRPC address from the request host and configured gRPC port. The Agent HTTP
// API is served same-origin with the management API, so the Agent base is the
// public base itself (Options.InstallerAgentPort is no longer needed).
func (s *server) installerEndpoints(r *http.Request) (base, agentBase, grpcAddr string) {
	base = publicBase(r)
	host := r.Host
	if i := strings.Index(host, ":"); i >= 0 {
		host = host[:i]
	}
	agentBase = base
	grpcAddr = fmt.Sprintf("%s:%d", host, s.installerGRPCPort)
	return base, agentBase, grpcAddr
}

// latestReleaseVersion returns the highest published version, or a fallback.
func (s *server) latestReleaseVersion(r *http.Request) string {
	releases, err := inventory.LoadReleaseIndex(s.agentReleasesDir)
	if err != nil || len(releases) == 0 {
		return installerVersionFallback
	}
	best := releases[0]
	for _, rel := range releases[1:] {
		if compareSemver(rel.Version, best.Version) > 0 {
			best = rel
		}
	}
	return best.Version
}

func compareSemver(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			fmt.Sscanf(as[i], "%d", &x)
		}
		if i < len(bs) {
			fmt.Sscanf(bs[i], "%d", &y)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

const installScript = `#!/bin/sh
# Axivow Agent 一键安装（macOS / Linux）
# 用法：curl -fsSL %[1]s/api/v1/install/agent.sh | sudo sh
# 说明：制品为公开只读资源；一次性注册码只从终端交互读取，
#       不进入 URL、环境变量或命令行参数。注册成功后平台为该 Agent 生成
#       独立令牌，由 Agent 自行保存到身份目录（0600），仅保存在端点本机。
set -eu

BASE_URL='%[1]s'
VERSION='%[2]s'
AGENT_BASE='%[3]s'
GRPC_ADDR='%[4]s'
INSTALL_DIR="${AXIVOW_INSTALL_DIR:-/opt/axivow}"

say() { printf '%%s\n' "$*"; }
die() { printf '错误：%%s\n' "$*" >&2; exit 1; }

need_root() {
  if [ "$(id -u)" -ne 0 ]; then
    die "请以 root 运行（curl -fsSL $BASE_URL/api/v1/install/agent.sh | sudo sh）"
  fi
}

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    die "需要 curl 或 wget"
  fi
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}';
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}';
  else die "缺少 sha256sum/shasum"; fi
}

need_root

os="$(uname -s | tr 'A-Z' 'a-z')"
case "$os" in
  darwin|linux) ;;
  *) die "暂不支持该操作系统：$os（Windows 请使用 install.ps1）" ;;
esac
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "暂不支持该架构：$arch" ;;
esac

say "==> 选择 Axivow Agent ${VERSION}（${os}/${arch}）"
meta="$(mktemp)"
download "$BASE_URL/api/v1/agent-releases?os=$os&arch=$arch" "$meta"
expected="$(sed -n 's/.*"file_sha256":"\([0-9a-f]*\)".*/\1/p' "$meta" | head -n1)"
artifact="$(sed -n 's/.*"artifact":"\([^"]*\)".*/\1/p' "$meta" | head -n1)"
version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' "$meta" | head -n1)"
[ -n "$expected" ] && [ -n "$artifact" ] || die "该部署尚未发布 ${os}/${arch} 的 Agent 制品，请先在控制台或发布流水线发布"
rm -f "$meta"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
say "==> 下载制品 $artifact"
download "$BASE_URL/api/v1/agent-releases/$version/$os/$arch" "$tmp/artifact"
actual="$(sha256_of "$tmp/artifact")"
[ "$actual" = "$expected" ] || die "SHA-256 校验失败：期望 $expected，实际 $actual"

say "==> 校验通过，安装到 $INSTALL_DIR"
mkdir -p "$INSTALL_DIR" /etc/axivow
case "$artifact" in
  *.tar.gz) tar -xzf "$tmp/artifact" -C "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch" ;;
  *.zip) unzip -q -o "$tmp/artifact" -d "$tmp"; bin="$tmp/axivow-agent-$version-$os-$arch.exe" ;;
  *) die "未知制品格式：$artifact" ;;
esac
[ -f "$bin" ] || die "制品中未找到二进制"
install -m 0755 "$bin" "$INSTALL_DIR/axivow-agent"

if [ "$os" = "darwin" ]; then
  identity="/Library/Application Support/Axivow/identity"
  spool="$identity/events.jsonl"; cache="$identity/policy-cache.json"
else
  identity="/var/lib/axivow/identity"
  spool="$identity/events.jsonl"; cache="$identity/policy-cache.json"
fi

say "==> 写入配置 /etc/axivow/agent.yaml"
cat > /etc/axivow/agent.yaml <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR"
state:
  identity_dir: "$identity"
  policy_cache_file: "$cache"
  event_spool_file: "$spool"
YAML
chmod 0600 /etc/axivow/agent.yaml

printf '\n请粘贴一次性注册码（控制台「端点 → 注册并安装 Agent」生成），输入不回显：\n'
if [ -r /dev/tty ]; then
  old=$(stty -g 2>/dev/null || true); stty -echo 2>/dev/null || true
  read -r CODE < /dev/tty
  [ -n "${old:-}" ] && stty "$old" 2>/dev/null || true
  printf '\n'
else
  read -r CODE
fi
[ -n "${CODE:-}" ] || die "未输入注册码"

say "==> 注册设备"
printf '%%s' "$CODE" | "$INSTALL_DIR/axivow-agent" enroll --config /etc/axivow/agent.yaml
say "令牌仅保存在端点本机（身份目录，权限 0600），控制台不回显。"

say "==> 安装系统服务"
if [ "$os" = "darwin" ]; then
  plist=/Library/LaunchDaemons/com.axivow.agent.plist
  cat > "$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.axivow.agent</string>
  <key>ProgramArguments</key><array>
    <string>$INSTALL_DIR/axivow-agent</string><string>run</string>
    <string>--config</string><string>/etc/axivow/agent.yaml</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/var/log/axivow-agent.log</string>
  <key>StandardErrorPath</key><string>/var/log/axivow-agent.log</string>
</dict></plist>
PLIST
  chown root:wheel "$plist"; chmod 0644 "$plist"
  launchctl bootout system/com.axivow.agent 2>/dev/null || true
  launchctl bootstrap system "$plist" || launchctl load -w "$plist"
else
  unit=/etc/systemd/system/axivow-agent.service
  cat > "$unit" <<UNIT
[Unit]
Description=Axivow Endpoint Agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=$INSTALL_DIR/axivow-agent run --config /etc/axivow/agent.yaml
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/var/lib/axivow

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0644 "$unit"
  systemctl daemon-reload
  systemctl enable --now axivow-agent.service
fi

say "==> 为当前登录用户安装 Claude Code Hook"
user_home="${HOME:-/root}"
if [ "$user_home" != "/root" ] && [ -d "$user_home" ]; then
  mkdir -p "$user_home/.axivow"
  cat > "$user_home/.axivow/agent.yaml" <<YAML
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR" # Hook 只读取策略缓存，不建立连接
state:
  identity_dir: "$user_home/.axivow/identity"
  policy_cache_file: "$user_home/.axivow/policy-cache.json"
  event_spool_file: "$user_home/.axivow/events.jsonl"
YAML
  chmod 0600 "$user_home/.axivow/agent.yaml"
  if command -v sudo >/dev/null 2>&1 && [ -n "${SUDO_USER:-}" ]; then
    sudo -u "$SUDO_USER" "$INSTALL_DIR/axivow-agent" install --config "$user_home/.axivow/agent.yaml" || true
  fi
fi

say ""
say "安装完成。"
say "  - 服务状态：$( [ "$os" = darwin ] && echo 'launchctl print system/com.axivow.agent' || echo 'systemctl status axivow-agent' )"
say "  - 设备信息：控制台「资产与端点 → 端点」应出现本机，状态为 online"
say "  - 卸载：sudo $INSTALL_DIR/axivow-agent purge --config /etc/axivow/agent.yaml（同时移除用户级 Hook）"
say "注意：系统权限、Hook 生效与阻断效果需按 docs/operations/agent-manual-test.md 人工验证。"
`

const installScriptPS1 = `# Axivow Agent 一键安装（Windows，管理员 PowerShell）
# 用法：irm %[1]s/api/v1/install/agent.ps1 | iex
$ErrorActionPreference = 'Stop'
$Base = '%[1]s'
$Version = '%[2]s'
$AgentBase = '%[3]s'
$GrpcAddr = '%[4]s'
$InstallDir = 'C:\Program Files\Axivow'
$ConfigPath = 'C:\ProgramData\Axivow\agent.yaml'

if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  throw '请以管理员身份运行 PowerShell'
}

Write-Host "==> 查询发布信息 ($Version, windows/amd64)"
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
Expand-Archive -Path $zip -DestinationPath $tmp -Force

New-Item -ItemType Directory -Force -Path $InstallDir, (Split-Path $ConfigPath) | Out-Null
$exe = Get-ChildItem $tmp -Filter 'axivow-agent*.exe' | Select-Object -First 1
Copy-Item $exe.FullName (Join-Path $InstallDir 'axivow-agent.exe') -Force

@"
backend:
  endpoint: "$AgentBase"
  grpc_addr: "$GrpcAddr"
state:
  identity_dir: "C:\ProgramData\Axivow\identity"
  policy_cache_file: "C:\ProgramData\Axivow\policy-cache.json"
  event_spool_file: "C:\ProgramData\Axivow\events.jsonl"
"@ | Set-Content -Path $ConfigPath -Encoding utf8

Write-Host '==> 注册（注册码只从终端读取，令牌仅保存在端点本机）'
$code = Read-Host '请粘贴一次性注册码（控制台生成）' -AsSecureString
$plain = [Runtime.InteropServices.Marshal]::PtrToStringAuto([Runtime.InteropServices.Marshal]::SecureStringToBSTR($code))
$plain | & (Join-Path $InstallDir 'axivow-agent.exe') enroll --config $ConfigPath
if ($LASTEXITCODE -ne 0) { throw '注册失败' }
Write-Host '注册完成：令牌仅保存在端点本机（身份目录，权限 0600），控制台不回显。'

Write-Host '==> 注册系统服务'
$binPath = '"' + (Join-Path $InstallDir 'axivow-agent.exe') + '" run --config "' + $ConfigPath + '"'
New-Service -Name 'AxivowAgent' -BinaryPathName $binPath -StartupType Automatic -DisplayName 'Axivow Endpoint Agent'
Start-Service -Name 'AxivowAgent'

& (Join-Path $InstallDir 'axivow-agent.exe') install --config $ConfigPath

Write-Host ''
Write-Host '安装完成。控制台「端点」应出现本机；系统权限与 Hook 效果需人工验证。'
`
