#!/usr/bin/env bash
# Axivow Control Plane 升级：先备份数据库，再重建/拉取镜像并重启，最后检查
# 服务状态。数据库迁移由 API/Worker 启动时自动执行。
set -euo pipefail
trap 'printf "升级失败：第 %s 行退出；请检查服务与备份后重试\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="$ROOT/deployments/docker/compose.yaml"
GATEWAY_FILE="$ROOT/deployments/docker/compose.gateway.yaml"

PROJECT="axivow"
WEB_PORT=80
MODE="build"

usage() {
  cat <<'EOF'
用法: scripts/upgrade-control-plane.sh [选项]

  --project NAME   Compose 项目名（默认 axivow）
  --build          从当前源码重建镜像（默认）
  --pull           从镜像仓库拉取 compose 中声明的镜像后再重启
  -h, --help       显示帮助

升级前会调用 backup-control-plane.sh 生成数据库备份。
数据库迁移不可逆时不能只回退旧镜像；回滚需要恢复升级前备份。
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "需要 $1，请先安装"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project 缺少项目名}"; shift 2 ;;
    --build) MODE="build"; shift ;;
    --pull) MODE="pull"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || die "项目名只能包含小写字母、数字、- 和 _：$PROJECT"
need_cmd docker
need_cmd curl
docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"

compose() { docker compose -f "$COMPOSE_FILE" -f "$GATEWAY_FILE" -p "$PROJECT" "$@"; }

say "升级前备份数据库"
bash "$ROOT/scripts/backup-control-plane.sh" --project "$PROJECT"

if [ "$MODE" = "pull" ]; then
  say "拉取镜像"
  compose pull
  say "重启服务"
  compose up -d
else
  say "重建并重启服务"
  compose up -d --build
fi

for i in $(seq 1 60); do
  if curl -fsS -o /dev/null "http://localhost:${WEB_PORT}/api/v1/health" 2>/dev/null; then
    break
  fi
  sleep 2
done
curl -fsS -o /dev/null "http://localhost:${WEB_PORT}/api/v1/health" 2>/dev/null ||
  { compose ps; die "升级后 120 秒内未通过健康检查"; }

states="$(compose ps --format '{{.Service}}={{.State}}' 2>/dev/null || true)"
missing=""
for svc in api worker web postgres; do
  printf '%s\n' "$states" | grep -qx "$svc=running" || missing="$missing $svc"
done
if [ -n "$missing" ]; then
  compose ps
  die "升级后以下服务未保持运行：$missing"
fi

say "升级完成，服务状态正常"
printf '注意: 若需回滚，旧镜像必须仍可按 digest 获取；数据库迁移不可逆时只能恢复升级前备份。\n'
