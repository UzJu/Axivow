#!/usr/bin/env bash
# Axivow Control Plane 恢复：把 PostgreSQL dump 恢复到现有数据库。
# 会覆盖数据库对象，必须显式传 --yes；secret 与所有命名卷不在此脚本内。
set -euo pipefail
trap 'printf "恢复失败：第 %s 行退出；请检查数据库状态后重试\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="$ROOT/deployments/docker"
COMPOSE_FILE="$COMPOSE_DIR/compose.yaml"
GATEWAY_FILE="$COMPOSE_DIR/compose.gateway.yaml"
SKILL_SANDBOX_FILE="$COMPOSE_DIR/compose.skill-sandbox.yaml"
RUNTIME_OVERRIDE="$COMPOSE_DIR/compose.runtime.yaml"

PROJECT="axivow"
WEB_PORT=80
FILE=""
CONFIRM=0

usage() {
  cat <<'EOF'
用法: scripts/restore-control-plane.sh --file PATH [--project NAME] --yes

  --file PATH       backup-control-plane.sh 生成的 .dump 文件
  --project NAME    Compose 项目名（默认 axivow）
  --yes             确认覆盖数据库对象
  -h, --help        显示帮助

恢复流程: 停止 api/worker/web → pg_restore --clean → 重新启动 → 健康检查。
会复用现有 compose.runtime.yaml 与运行中的 Gateway / 单机 Skill 沙箱配置；
secret 目录与所有命名卷不会被恢复或修改。
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "需要 $1，请先安装"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project 缺少项目名}"; shift 2 ;;
    --file) FILE="${2:?--file 缺少备份文件}"; shift 2 ;;
    --yes) CONFIRM=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || die "项目名只能包含小写字母、数字、- 和 _：$PROJECT"
[ -n "$FILE" ] || die "缺少 --file"
[ -s "$FILE" ] || die "备份文件不存在或为空：$FILE"
[ "$CONFIRM" = 1 ] || die "恢复会覆盖现有数据库对象；确认后重新执行并加 --yes"

need_cmd docker
need_cmd curl
docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"

service_exists() {
  docker ps -a --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.service=$1" \
    --format '{{.Names}}' 2>/dev/null | grep -q .
}

gateway_enabled() {
  service_exists gateway
}

skill_sandbox_enabled() {
  if [ -f "$RUNTIME_OVERRIDE" ] && grep -q '^  skill-sandbox:' "$RUNTIME_OVERRIDE"; then
    return 0
  fi
  service_exists skill-sandbox
}

compose() {
  local files=(-f "$COMPOSE_FILE" -f "$GATEWAY_FILE")
  if skill_sandbox_enabled; then
    files+=(-f "$SKILL_SANDBOX_FILE")
  fi
  if [ -f "$RUNTIME_OVERRIDE" ]; then
    files+=(-f "$RUNTIME_OVERRIDE")
  fi
  if gateway_enabled; then
    docker compose "${files[@]}" --profile gateway -p "$PROJECT" "$@"
  else
    docker compose "${files[@]}" -p "$PROJECT" "$@"
  fi
}

states="$(compose ps --format '{{.Service}}={{.State}}' 2>/dev/null || true)"
printf '%s\n' "$states" | grep -qx 'postgres=running' ||
  die "postgres 未在项目 $PROJECT 中运行；先启动部署"

say "停止 api、worker、web（postgres 保持运行）"
compose stop api worker web

say "恢复数据库：$FILE"
compose exec -T postgres pg_restore \
  -U axivow -d axivow --clean --if-exists --no-owner --single-transaction <"$FILE"

say "重新启动服务"
compose up -d
for i in $(seq 1 60); do
  if curl -fsS -o /dev/null "http://localhost:${WEB_PORT}/api/v1/health" 2>/dev/null; then
    say "恢复完成，API 健康检查通过"
    exit 0
  fi
  sleep 2
done
compose ps
die "恢复后 120 秒内未通过健康检查；请查看 api/worker 日志排查"
