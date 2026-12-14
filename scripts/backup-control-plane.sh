#!/usr/bin/env bash
# Axivow Control Plane 备份：导出 PostgreSQL 自定义格式 dump。
# 只读取运行中的 postgres 容器，不停止服务；secret 目录、install_state 卷、
# models_config 卷与 release_uploads 卷（控制台上传的发布包）需另行备份。
set -euo pipefail
trap 'printf "备份失败：第 %s 行退出\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="$ROOT/deployments/docker/compose.yaml"
GATEWAY_FILE="$ROOT/deployments/docker/compose.gateway.yaml"

PROJECT="axivow"
OUT_DIR="$ROOT/out/backups"

usage() {
  cat <<'EOF'
用法: scripts/backup-control-plane.sh [选项]

  --project NAME   Compose 项目名（默认 axivow）
  --out DIR        备份输出目录（默认 out/backups，已被 .gitignore 忽略）
  -h, --help       显示帮助

产出: <project>-postgres-<时间戳>.dump 与 .sha256（0600）。
注意: secrets/、install_state 卷、models_config 卷与 release_uploads 卷不在 dump 内，
需单独备份。
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "需要 $1，请先安装"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --project) PROJECT="${2:?--project 缺少项目名}"; shift 2 ;;
    --out) OUT_DIR="${2:?--out 缺少目录}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) printf '未知参数：%s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || die "项目名只能包含小写字母、数字、- 和 _：$PROJECT"
need_cmd docker
docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"

compose() { docker compose -f "$COMPOSE_FILE" -f "$GATEWAY_FILE" -p "$PROJECT" "$@"; }

states="$(compose ps --format '{{.Service}}={{.State}}' 2>/dev/null || true)"
printf '%s\n' "$states" | grep -qx 'postgres=running' ||
  die "postgres 未在项目 $PROJECT 中运行；先执行 bash scripts/deploy-local.sh --project $PROJECT"

mkdir -p "$OUT_DIR"
chmod 700 "$OUT_DIR"
umask 077

stamp="$(date +%Y%m%d-%H%M%S)"
file="$OUT_DIR/${PROJECT}-postgres-${stamp}.dump"
say "导出 PostgreSQL：$file"
compose exec -T postgres pg_dump -U axivow -d axivow --format=custom >"$file"

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$OUT_DIR" && sha256sum "$(basename "$file")" >"$(basename "$file").sha256")
elif command -v shasum >/dev/null 2>&1; then
  (cd "$OUT_DIR" && shasum -a 256 "$(basename "$file")" >"$(basename "$file").sha256")
else
  die "缺少 sha256sum/shasum，无法生成校验文件"
fi

say "备份完成"
printf '  - 数据卷 dump: %s\n' "$file"
printf '  - 校验文件: %s.sha256\n' "$file"
printf '  - 恢复: bash scripts/restore-control-plane.sh --project %s --file %s --yes\n' "$PROJECT" "$file"
printf '注意: deployments/docker/secrets/、命名卷 %s_install_state、%s_models_config 与 %s_release_uploads 不在 dump 内，需单独备份。\n' "$PROJECT" "$PROJECT" "$PROJECT"
