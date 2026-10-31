#!/usr/bin/env bash
# Axivow 首阶段 E2E：使用独立数据库启动 Backend，再跑 Playwright。
# 不重置共享开发库；只清空 axivow_e2e。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PG_CONTAINER="${AXIVOW_PG_CONTAINER:-axivow-postgres}"
E2E_DB="${AXIVOW_E2E_DB:-axivow_e2e}"
E2E_DIR="${AXIVOW_E2E_DIR:-/tmp/axivow-e2e}"

echo "==> 准备隔离数据库 ${E2E_DB}"
docker exec "$PG_CONTAINER" psql -U axivow -d postgres -tAc \
  "SELECT 1 FROM pg_database WHERE datname='${E2E_DB}'" | grep -q 1 \
  || docker exec "$PG_CONTAINER" psql -U axivow -d postgres -c "CREATE DATABASE ${E2E_DB}" >/dev/null
docker exec "$PG_CONTAINER" psql -U axivow -d "${E2E_DB}" \
  -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;" >/dev/null

echo "==> 生成 E2E 配置（${E2E_DIR}）"
mkdir -p "$E2E_DIR/secrets"
cp "$ROOT/configs/secrets/postgres-password" "$E2E_DIR/secrets/postgres-password"
cat > "$E2E_DIR/backend.yaml" <<YAML
http_addr: "127.0.0.1:8080"
grpc_addr: "127.0.0.1:9443"
tls:
  enabled: false
database:
  host: "127.0.0.1"
  port: 5432
  name: "${E2E_DB}"
  user: "axivow"
  password_file: "secrets/postgres-password"
  ssl_mode: "disable"
session:
  idle_timeout: "30m"
  absolute_timeout: "12h"
  cookies_secure: false
auth:
  login_max_failures: 5
  login_failure_window: "10m"
  login_lock_duration: "15m"
enrollment:
  token_ttl: "15m"
assets:
  skill_upload_max_bytes: 52428800
policy_signing:
  key_file: "secrets/policy-signing-key.pem"
agent_releases:
  dir: "${ROOT}/configs/agent-releases"
YAML

echo "==> 启动 E2E Backend（占用 8080/9443）"
pkill -f 'axivow-backend' 2>/dev/null || true
for port in 8080 9443; do
  lsof -ti ":${port}" 2>/dev/null | xargs kill -9 2>/dev/null || true
done
sleep 1
(cd "$ROOT" && go run ./backend/cmd/axivow-backend --config "$E2E_DIR/backend.yaml" \
  >"$E2E_DIR/backend.log" 2>&1 &)
for _ in $(seq 1 30); do
  if curl -sf http://127.0.0.1:8080/api/v1/health >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -sf http://127.0.0.1:8080/api/v1/health >/dev/null || { echo "Backend 启动失败，见 $E2E_DIR/backend.log"; exit 1; }

cleanup() {
  echo "==> 停止 E2E Backend 并恢复开发 Backend（configs/backend.yaml，开发库不被修改）"
  pkill -f 'axivow-backend' 2>/dev/null || true
  for port in 8080 9443; do
    lsof -ti ":${port}" 2>/dev/null | xargs kill -9 2>/dev/null || true
  done
  sleep 1
  (cd "$ROOT" && go run ./backend/cmd/axivow-backend --config configs/backend.yaml \
    >/tmp/axivow-dev-backend.log 2>&1 &)
}
trap cleanup EXIT

echo "==> 运行 Playwright"
cd "$ROOT/frontend"
npx playwright test "$@"
