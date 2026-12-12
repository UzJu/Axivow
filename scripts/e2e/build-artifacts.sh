#!/usr/bin/env bash
# Builds console assets, the source archive and the cross-platform E2E
# binaries used by the three-VM deployment.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$ROOT/.e2e/artifacts"
mkdir -p "$OUT"
(cd "$ROOT/frontend" && npm ci && npm run build)
tar -C "$ROOT/frontend/dist" -czf "$OUT/console.tar.gz" .
tar --exclude=.git --exclude=frontend/node_modules --exclude=frontend/dist \
    --exclude=frontend/.turbopack --exclude=frontend/src/.umi \
    --exclude=.e2e --exclude=agent-releases --exclude=configs/agent-releases \
    --exclude='._*' --exclude='.DS_Store' --exclude='*.log' \
    -C "$ROOT" -czf "$OUT/axivow-src.tgz" .
for target in linux/arm64 windows/arm64 darwin/arm64; do
  os="${target%/*}"; arch="${target#*/}"; ext=""
  [ "$os" = "windows" ] && ext=".exe"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -o "$OUT/axivow-console-edge-$os-$arch$ext" "$ROOT/test/e2e/console-server"
done
# The seed binary imports the Backend storage layer (tree-sitter/CGO), so it is
# built on the Linux target with CGO_ENABLED=1 instead of cross-compiled here.
ls -1 "$OUT"
