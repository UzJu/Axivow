#!/usr/bin/env bash
# 构建全平台 Agent 制品并打包为发布包（release-index.yaml + 归档），供
# `deploy-local.sh --agent-bundle` 导入、控制台上传或在发布流水线中分发。
#
# 用法: scripts/package-agent-bundle.sh [version] [out_dir]
# 默认输出到 configs/agent-releases/axivow-agent-releases-<version>.tar.gz。
# 设置 AXIVOW_RELEASE_SIGNING_KEY（PEM 私钥）时由 package-agent.sh 生成
# file_signature；对应公钥需配置为 agent_releases.public_key_file。
#
# 设置 AXIVOW_API_URL 与 AXIVOW_API_KEY（或 AXIVOW_API_KEY_FILE）时，打包完成后
# 自动上传到控制台（POST /api/v1/agent-releases）。密钥必须是带
# agent_releases:write scope 的 OpenAPI 密钥；未设置时只产出发布包。
set -euo pipefail

die() { printf '错误：%s\n' "$*" >&2; exit 1; }

# 打包依赖预检：缺失时给出安装/替代提示后直接退出，避免构建到一半才失败。
if ! command -v zip >/dev/null 2>&1; then
  echo "错误：缺少 zip，package-agent.sh 无法生成 Windows 制品。安装方式：macOS 通常自带；Debian/Ubuntu 执行 sudo apt-get install zip；RHEL 系执行 sudo dnf install zip。" >&2
  exit 1
fi
if command -v shasum >/dev/null 2>&1; then
  sha256_file() { shasum -a 256 -b "$1" | awk '{print $1}'; }
elif command -v sha256sum >/dev/null 2>&1; then
  sha256_file() { sha256sum "$1" | awk '{print $1}'; }
else
  echo "错误：缺少 shasum 或 sha256sum，无法计算发布包摘要。安装方式：macOS 通常自带 shasum（Perl）；Debian/Ubuntu 执行 sudo apt-get install coreutils；RHEL 系执行 sudo dnf install coreutils。" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "错误：缺少 python3，无法解析 release-index.yaml。安装方式：macOS 执行 brew install python 或从 python.org 安装；Debian/Ubuntu 执行 sudo apt-get install python3；RHEL 系执行 sudo dnf install python3。" >&2
  exit 1
fi
if ! python3 -c 'import yaml' >/dev/null 2>&1; then
  echo "错误：python3 缺少 PyYAML 模块，无法解析 release-index.yaml。安装方式：python3 -m pip install pyyaml，或使用发行版包（Debian/Ubuntu 执行 sudo apt-get install python3-yaml；RHEL 系执行 sudo dnf install python3-pyyaml）。" >&2
  exit 1
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${1:-$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo 0.1.0)}"
OUT_DIR="${2:-${AXIVOW_BUNDLE_DIR:-$ROOT/configs/agent-releases}}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# upload_bundle 把发布包 POST 到控制台。返回 0 表示已上传，1 表示未配置上传；
# 配置不完整或上传失败直接退出，避免“打包成功但没发出去”被静默忽略。
upload_bundle() {
  local bundle="$1" url="${AXIVOW_API_URL:-}" key="${AXIVOW_API_KEY:-}"
  if [ -n "${AXIVOW_API_KEY_FILE:-}" ]; then
    [ -r "$AXIVOW_API_KEY_FILE" ] || die "AXIVOW_API_KEY_FILE 不可读：$AXIVOW_API_KEY_FILE"
    key="$(tr -d '\r\n' <"$AXIVOW_API_KEY_FILE")"
  fi
  if [ -z "$url" ] && [ -z "$key" ]; then
    return 1
  fi
  [ -n "$url" ] || die "设置了 AXIVOW_API_KEY/AXIVOW_API_KEY_FILE，但缺少 AXIVOW_API_URL"
  [ -n "$key" ] || die "设置了 AXIVOW_API_URL，但缺少 AXIVOW_API_KEY 或 AXIVOW_API_KEY_FILE"
  case "$url" in
    http://*|https://*) ;;
    *) die "AXIVOW_API_URL 必须以 http:// 或 https:// 开头" ;;
  esac
  url="${url%/}"
  command -v curl >/dev/null 2>&1 || die "自动上传需要 curl"

  # 密钥写入 0700 临时目录内的 0600 头文件，避免出现在进程参数中。
  printf 'Authorization: Bearer %s\n' "$key" >"$tmp/auth-header"
  chmod 600 "$tmp/auth-header"

  local status
  status="$(curl -sS --max-time 300 -o "$tmp/upload-response.json" -w '%{http_code}' \
    -X POST "$url/api/v1/agent-releases" \
    -H "@$tmp/auth-header" \
    -F "bundle=@$bundle")" || die "上传请求失败（网络或 TLS 错误）"
  if [ "$status" -lt 200 ] || [ "$status" -ge 300 ]; then
    cat "$tmp/upload-response.json" 2>/dev/null || true
    printf '\n' >&2
    die "上传失败（HTTP $status）"
  fi
  cat "$tmp/upload-response.json"
  printf '\n'
  return 0
}

echo "==> 构建全平台 Agent 制品（版本 $VERSION）"
AXIVOW_RELEASE_DIR="$tmp" bash "$ROOT/scripts/package-agent.sh" "$VERSION"

artifacts=()
while IFS= read -r name; do
  [ -n "$name" ] && artifacts+=("$name")
done < <(python3 - "$tmp" <<'PY'
import os
import sys
import yaml

with open(os.path.join(sys.argv[1], "release-index.yaml"), encoding="utf-8") as f:
    data = yaml.safe_load(f) or {}
for release in data.get("releases", []):
    print(release["artifact"])
PY
)

if [ "${#artifacts[@]}" -eq 0 ]; then
  echo "错误：release-index.yaml 没有任何制品" >&2
  exit 1
fi

mkdir -p "$OUT_DIR"
bundle="$OUT_DIR/axivow-agent-releases-${VERSION}.tar.gz"
# macOS tar 默认写入 AppleDouble (._*) 扩展属性条目；发布包只允许扁平制品文件。
COPYFILE_DISABLE=1 tar -czf "$bundle" -C "$tmp" release-index.yaml "${artifacts[@]}"
sha256_file "$bundle" >"$bundle.sha256"

echo "==> 发布包：$bundle"
echo "==> 校验文件：$bundle.sha256"
if upload_bundle "$bundle"; then
  echo "==> 已上传：${AXIVOW_API_URL%/}/api/v1/agent-releases"
else
  echo "导入部署：bash scripts/deploy-local.sh --agent-bundle $bundle"
  echo "控制台上传：控制台「资产与端点 → 端点 → 注册并安装 Agent → 上传发布包」"
fi
