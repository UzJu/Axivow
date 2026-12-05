#!/usr/bin/env bash
# 构建全平台 Agent 制品并打包为发布包（release-index.yaml + 归档），供
# `deploy-local.sh --agent-bundle` 导入、控制台上传或在发布流水线中分发。
#
# 用法: scripts/package-agent-bundle.sh [version] [out_dir]
# 默认输出到 configs/agent-releases/axivow-agent-releases-<version>.tar.gz。
# 设置 AXIVOW_RELEASE_SIGNING_KEY（PEM 私钥）时由 package-agent.sh 生成
# file_signature；对应公钥需配置为 agent_releases.public_key_file。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${1:-$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo 0.1.0)}"
OUT_DIR="${2:-${AXIVOW_BUNDLE_DIR:-$ROOT/configs/agent-releases}}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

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
shasum -a 256 -b "$bundle" | awk '{print $1}' >"$bundle.sha256"

echo "==> 发布包：$bundle"
echo "==> 校验文件：$bundle.sha256"
echo "导入部署：bash scripts/deploy-local.sh --agent-bundle $bundle"
echo "控制台上传：控制台「资产与端点 → 端点 → 注册并安装 Agent → 上传发布包」"
