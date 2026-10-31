#!/usr/bin/env bash
# Axivow 本地 E2E 前置脚本：重置开发数据库并重启 Backend，使管理员回到
# admin/123456 首次登录状态。用于 Playwright 验收前的干净环境。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PG_CONTAINER="${AXIVOW_PG_CONTAINER:-axivow-postgres}"
BACKEND_PORT="${AXIVOW_BACKEND_PORT:-8080}"

echo "==> 重置开发数据库 ${PG_CONTAINER} ..."
docker exec "$PG_CONTAINER" psql -U axivow -d axivow \
  -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;" >/dev/null

echo "==> 停止 Backend ..."
pkill -f 'axivow-backend' 2>/dev/null || true
if lsof -ti ":$BACKEND_PORT" >/dev/null 2>&1; then
  lsof -ti ":$BACKEND_PORT" | xargs kill -9 2>/dev/null || true
fi
sleep 1

echo "==> 启动 Backend ..."
(cd "$ROOT" && go run ./backend/cmd/axivow-backend --config configs/backend.yaml \
  >/tmp/axivow-backend.log 2>&1 &)
sleep 5
curl -sf "http://127.0.0.1:${BACKEND_PORT}/api/v1/health" >/dev/null \
  && echo "==> Backend 就绪，管理员已重置为 admin/123456" \
  || { echo "Backend 启动失败，见 /tmp/axivow-backend.log"; exit 1; }
