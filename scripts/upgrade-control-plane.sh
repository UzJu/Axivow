#!/usr/bin/env bash
# Axivow Control Plane 升级：先备份数据库，再重建/拉取镜像并重启，最后检查
# 服务状态。数据库迁移由 API/Worker 启动时自动执行。
set -euo pipefail
trap 'printf "升级失败：第 %s 行退出；请检查服务与备份后重试\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="$ROOT/deployments/docker"
COMPOSE_FILE="$COMPOSE_DIR/compose.yaml"
GATEWAY_FILE="$COMPOSE_DIR/compose.gateway.yaml"
SKILL_SANDBOX_FILE="$COMPOSE_DIR/compose.skill-sandbox.yaml"
RUNTIME_OVERRIDE="$COMPOSE_DIR/compose.runtime.yaml"

PROJECT="axivow"
WEB_PORT=80
MODE="build"

usage() {
  cat <<'EOF'
用法: scripts/upgrade-control-plane.sh [选项]

  --project NAME   Compose 项目名（默认 axivow）
  --build          从当前源码重建镜像（默认）
  --pull           从镜像仓库拉取 compose 中声明 image 的服务，并重建仅本地构建的
                   web / Skill 沙箱 Runner 后再重启
  -h, --help       显示帮助

升级前会调用 backup-control-plane.sh 生成数据库备份。
会复用 deploy-local.sh 生成的 compose.runtime.yaml（保留 --secure-cookies/--grpc-tls
等运行时配置），并一并重启已启用的单机 Skill 沙箱 Runner 与 Gateway。
若 Skill 评估镜像 Dockerfile.eval 有变更，仍需用 deploy-local.sh --with-sandbox
重新部署以重建评估镜像并刷新 skill-sandbox.runtime.yaml。
手工叠加的 compose.production.yaml 不会被本脚本自动加载。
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

say "升级前备份数据库"
bash "$ROOT/scripts/backup-control-plane.sh" --project "$PROJECT"

if [ "$MODE" = "pull" ]; then
  say "拉取镜像"
  compose pull
  build_services=(web)
  if skill_sandbox_enabled; then
    build_services+=(skill-sandbox)
  fi
  say "重建仅本地构建的服务：${build_services[*]}"
  compose build "${build_services[@]}"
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

required_services=(api worker web postgres)
if gateway_enabled; then
  required_services+=(gateway)
fi

states="$(compose ps --format '{{.Service}}={{.State}}' 2>/dev/null || true)"
missing=""
for svc in "${required_services[@]}"; do
  printf '%s\n' "$states" | grep -qx "$svc=running" || missing="$missing $svc"
done
if [ -n "$missing" ]; then
  compose ps
  die "升级后以下服务未保持运行：$missing"
fi

if gateway_enabled; then
  gateway_ok=0
  for i in $(seq 1 60); do
    if curl -fsS -o /dev/null http://localhost:8443/livez 2>/dev/null; then
      gateway_ok=1
      break
    fi
    sleep 2
  done
  [ "$gateway_ok" = 1 ] || { compose ps; die "升级后 Gateway 120 秒内未通过 /livez"; }
fi

say "升级完成，服务状态正常"
printf '注意: 若需回滚，旧镜像必须仍可按 digest 获取；数据库迁移不可逆时只能恢复升级前备份。\n'
