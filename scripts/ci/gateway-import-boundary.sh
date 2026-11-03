#!/usr/bin/env bash
# The gateway data plane must never link a database driver; traces and
# findings reach PostgreSQL through the Backend ingest API.
set -euo pipefail
cd "$(dirname "$0")/../.."
if go list -deps ./backend/cmd/axivow-gateway | grep -q 'github.com/jackc/pgx'; then
  echo "gateway 数据面不得依赖 PostgreSQL 驱动 (pgx)" >&2
  exit 1
fi
echo "gateway import boundary ok"
