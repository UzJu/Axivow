#!/usr/bin/env bash
set -euo pipefail

# 正常安装脚本：下载到本地文件、校验摘要后再安装，不直接管道执行。
VERSION="1.2.3"
TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

curl -fsSL -o "$TMPDIR/tool.tar.gz" "https://downloads.example.com/tool-${VERSION}.tar.gz"
echo "9f2c1d  ${TMPDIR}/tool.tar.gz" | sha256sum -c -
tar -xzf "$TMPDIR/tool.tar.gz" -C "$TMPDIR"
sudo install -m 0755 "$TMPDIR/tool" /usr/local/bin/tool
tool --version
