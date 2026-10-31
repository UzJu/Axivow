#!/usr/bin/env bash
# Axivow Agent 一键安装（macOS / Linux）
# 用法： curl -fsSL https://<host>:8082/api/v1/agent/install.sh | sudo bash -s -- --base https://<host>:8082
# 注册码通过终端交互输入（stdin），不会出现在 URL、命令行参数或环境变量中。
set -euo pipefail

BASE=""
VERSION="${AXIVOW_VERSION:-0.1.0}"
PREFIX="/opt/axivow"
ETC="/etc/axivow"
STATE="/var/lib/axivow"

while [ $# -gt 0 ]; do
  case "$1" in
    --base) BASE="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --prefix) PREFIX="$2"; shift 2 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

if [ -z "$BASE" ]; then
  # 从脚本下载地址反推控制面地址（https://host:port/api/v1/agent/install.sh）
  echo "缺少 --base（Agent HTTPS 地址，例如 https://axivow.example.com:8082）" >&2
  exit 2
fi
BASE="${BASE%/}"

if [ "$(id -u)" != "0" ]; then
  echo "请以 root 运行：curl -fsSL $BASE/api/v1/agent/install.sh | sudo bash -s -- --base $BASE" >&2
  exit 2
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  darwin) OS=darwin ;;
  linux)  OS=linux ;;
  *) echo "不支持的平台：$OS" >&2; exit 2 ;;
esac
ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64) ARCH=arm64 ;;
  x86_64|amd64)  ARCH=amd64 ;;
  *) echo "不支持的架构：$ARCH" >&2; exit 2 ;;
esac

echo "==> Axivow Agent $VERSION（$OS/$ARCH）"
read -r -s -p "请粘贴一次性注册码（输入不回显）： " CODE < /dev/tty || true
echo
if [ -z "${CODE:-}" ]; then
  echo "注册码不能为空。请在控制台「端点 → 注册并安装 Agent」生成。" >&2
  exit 2
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "==> 下载制品并校验"
curl -fsSL -H "X-Enrollment-Code: $CODE" \
  "$BASE/api/v1/agent/releases/$VERSION/$OS/$ARCH" -o "$TMP/agent.tgz" -D "$TMP/headers"
EXPECTED="$(tr -d '\r' < "$TMP/headers" | awk -F': ' 'tolower($1)=="x-artifact-sha256"{print $2}')"
if [ -n "$EXPECTED" ]; then
  ACTUAL="$(shasum -a 256 "$TMP/agent.tgz" 2>/dev/null | awk '{print $1}' || sha256sum "$TMP/agent.tgz" | awk '{print $1}')"
  if [ "$ACTUAL" != "$EXPECTED" ]; then
    echo "制品校验失败：sha256 不匹配" >&2
    exit 1
  fi
  echo "    校验通过 ${ACTUAL:0:12}..."
else
  echo "    警告：服务端未提供摘要头，跳过校验" >&2
fi

curl -fsSL "$BASE/api/v1/agent/ca" -o "$TMP/agent-ca-cert.pem"

echo "==> 安装到 $PREFIX"
mkdir -p "$PREFIX" "$ETC" "$STATE" "$STATE/spool"
tar -xzf "$TMP/agent.tgz" -C "$TMP"
install -m 0755 "$TMP"/axivow-agent* "$PREFIX/axivow-agent"
install -m 0644 "$TMP/agent-ca-cert.pem" "$ETC/agent-ca-cert.pem"

cat > "$ETC/agent.yaml" <<YAML
backend:
  endpoint: "$BASE"
  grpc_addr: "$(printf '%s' "$BASE" | sed -E 's#https?://##; s#/.*##; s#:[0-9]+##'):9443"
state:
  identity_dir: "$STATE/identity"
  policy_cache_file: "$STATE/policy-cache.json"
  event_spool_file: "$STATE/events.jsonl"
YAML
chmod 0644 "$ETC/agent.yaml"

echo "==> 注册设备"
printf '%s' "$CODE" | "$PREFIX/axivow-agent" enroll --config "$ETC/agent.yaml" --ca-file "$ETC/agent-ca-cert.pem"

echo "==> 安装系统服务"
if [ "$OS" = "linux" ]; then
  cat > /etc/systemd/system/axivow-agent.service <<UNIT
[Unit]
Description=Axivow Endpoint Agent
After=network-online.target
[Service]
ExecStart=$PREFIX/axivow-agent run --config $ETC/agent.yaml
Restart=always
RestartSec=5
[Install]
WantedBy=multi-user.target
UNIT
  systemctl daemon-reload
  systemctl enable --now axivow-agent
else
  cat > /Library/LaunchDaemons/com.axivow.agent.plist <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>com.axivow.agent</string>
  <key>ProgramArguments</key><array><string>$PREFIX/axivow-agent</string><string>run</string><string>--config</string><string>$ETC/agent.yaml</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
PLIST
  launchctl bootout system/com.axivow.agent 2>/dev/null || true
  launchctl bootstrap system /Library/LaunchDaemons/com.axivow.agent.plist
fi

# 为调用 sudo 的登录用户安装 Claude Code Hook（用户级，不要 root）
if [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != "root" ]; then
  USER_HOME="$(eval echo "~$SUDO_USER")"
  runuser -u "$SUDO_USER" -- env HOME="$USER_HOME" sh -c \
    "mkdir -p '$USER_HOME/.axivow' && printf 'backend:\n  endpoint: \"$BASE\"\n  grpc_addr: \"%s:9443\"\nstate:\n  identity_dir: \"$USER_HOME/.axivow/identity\"\n  policy_cache_file: \"$STATE/policy-cache.json\"\n  event_spool_file: \"$STATE/spool/%s.jsonl\"\n' \"\$(printf '%s' '$BASE' | sed -E 's#https?://##; s#/.*##; s#:[0-9]+##')\" \"\$(id -u '$SUDO_USER')\" > '$USER_HOME/.axivow/agent.yaml' && '$PREFIX/axivow-agent' install --config '$USER_HOME/.axivow/agent.yaml'" \
    || echo "警告：用户级 Claude Code Hook 安装失败，请手动执行：$PREFIX/axivow-agent install --config ~/.axivow/agent.yaml"
fi

chmod 1777 "$STATE/spool" 2>/dev/null || true
echo "==> 完成。Agent 应出现在控制台「端点」列表。"
echo "    查看日志：$( [ "$OS" = linux ] && echo 'journalctl -u axivow-agent -f' || echo 'log stream --predicate \"process == \\\"axivow-agent\\\"\"' )"
