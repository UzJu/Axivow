#!/usr/bin/env bash
# Axivow 本地一键部署：准备 secrets → 构建并启动 Control Plane。
# 只生成 deployments/docker 下的 secret 文件；Axivow 运行时配置仍来自只读挂载的 YAML，
# 不读取、不写入任何环境变量配置。
set -euo pipefail
trap 'printf "部署失败：第 %s 行退出\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="$ROOT/deployments/docker"
COMPOSE_FILE="$COMPOSE_DIR/compose.yaml"
SECRETS_DIR="$COMPOSE_DIR/secrets"
RELEASES_DIR="$COMPOSE_DIR/agent-releases"

PROJECT="axivow"
WITH_AGENT=0
AGENT_VERSION="$(date +%Y.%m.%d)"
ACTION="up"

usage() {
  cat <<'EOF'
用法: scripts/deploy-local.sh [选项]

  --project NAME        Compose 项目名（默认 axivow）
  --with-agent          同时打包当前平台的 Agent 制品到 agent-releases/
  --agent-version VER   配合 --with-agent 指定制品版本（默认当天日期）
  --down                停止并移除本次部署的容器与网络（保留数据卷）
  -h, --help            显示帮助

首次运行会自动生成（已存在的文件不会覆盖）:
  deployments/docker/secrets/postgres-password       随机数据库密码
  deployments/docker/secrets/policy-signing-key.pem  ed25519 策略签名私钥

启动后控制台: http://localhost:8081（全新数据库首次登录 admin/123456 并强制改密）。
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "需要 $1，请先安装"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --project)
      PROJECT="${2:?--project 缺少项目名}"
      shift 2
      ;;
    --with-agent)
      WITH_AGENT=1
      shift
      ;;
    --agent-version)
      AGENT_VERSION="${2:?--agent-version 缺少版本号}"
      shift 2
      ;;
    --down)
      ACTION="down"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      printf '未知参数：%s\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || die "项目名只能包含小写字母、数字、- 和 _：$PROJECT"

need_cmd docker
need_cmd openssl
docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"
docker info >/dev/null 2>&1 || die "Docker 守护进程未运行，或当前用户无权访问"

compose() { docker compose -f "$COMPOSE_FILE" -p "$PROJECT" "$@"; }

prepare_password_secret() {
  local file="$SECRETS_DIR/postgres-password"
  if [ -s "$file" ]; then
    say "复用现有数据库密码文件：$file"
    return 0
  fi
  mkdir -p "$SECRETS_DIR"
  (umask 077 && openssl rand -base64 24 | tr -d '\n' >"$file")
  chmod 600 "$file"
  say "已生成数据库密码文件：$file"
}

prepare_signing_key() {
  local file="$SECRETS_DIR/policy-signing-key.pem"
  if [ -s "$file" ]; then
    openssl pkey -in "$file" -noout >/dev/null 2>&1 ||
      die "现有策略签名私钥无法被 openssl 解析：$file"
    say "复用现有策略签名私钥：$file"
    return 0
  fi
  mkdir -p "$SECRETS_DIR"
  if ! openssl genpkey -algorithm ed25519 -out "$file" 2>/dev/null; then
    if ! openssl genpkey -algorithm Ed25519 -out "$file" 2>/dev/null; then
      rm -f "$file"
      die "当前 openssl 无法生成 ed25519 私钥；请手动执行 openssl genpkey -algorithm ed25519 -out $file"
    fi
  fi
  chmod 600 "$file"
  openssl pkey -in "$file" -noout >/dev/null 2>&1 || {
    rm -f "$file"
    die "生成的私钥无法被 openssl 解析，已删除：$file"
  }
  say "已生成策略签名私钥：$file"
}

check_port() {
  local port="$1"
  local holder
  holder="$(docker ps --filter "publish=$port" --format '{{.Names}}' 2>/dev/null | head -n1 || true)"
  if [ -n "$holder" ]; then
    case "$holder" in
      "${PROJECT}"-*) return 0 ;;
      *) die "端口 $port 已被容器 $holder 占用；用 --project 指定其他项目或先停止该容器" ;;
    esac
  fi
  if command -v lsof >/dev/null 2>&1 && lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    die "端口 $port 已被本机进程占用，请先释放"
  fi
}

package_agent() {
  need_cmd go
  local os arch
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m)"
  case "$arch" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) die "未知架构：$arch" ;;
  esac
  case "$os" in
    darwin | linux) ;;
    *) die "Agent 制品打包请在 macOS 或 Linux 上运行" ;;
  esac
  say "打包 $os/$arch Agent 制品（版本 $AGENT_VERSION）"
  AXIVOW_RELEASE_DIR="$RELEASES_DIR" AXIVOW_TARGETS="$os/$arch" \
    bash "$ROOT/scripts/package-agent.sh" "$AGENT_VERSION"
}

wait_for_health() {
  need_cmd curl
  say "等待 API 就绪（最多 120 秒）"
  local i
  for i in $(seq 1 60); do
    if curl -fsS -o /dev/null "http://localhost:8081/healthz" 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  compose ps
  die "120 秒内未通过健康检查；查看日志：docker compose -f $COMPOSE_FILE -p $PROJECT logs api"
}

if [ "$ACTION" = "down" ]; then
  compose down
  say "已停止容器与网络；数据卷 ${PROJECT}_pgdata 保留"
  exit 0
fi

prepare_password_secret
prepare_signing_key
check_port 8081
check_port 9443

if [ "$WITH_AGENT" = 1 ]; then
  package_agent
elif [ ! -s "$RELEASES_DIR/release-index.yaml" ]; then
  say "提示：agent-releases 为空，控制台的 Agent 一键安装会提示“尚未发布制品”；可加 --with-agent 重新运行"
fi

say "构建并启动 Control Plane（首次构建需要数分钟）"
compose up -d --build
wait_for_health

say "部署完成"
printf '  - 控制台: http://localhost:8081\n'
printf '  - 首次登录（全新数据卷）: admin / 123456，会强制改密；已初始化的数据卷请用既有管理员账号\n'
printf '  - 日志: docker compose -f %s -p %s logs -f api\n' "$COMPOSE_FILE" "$PROJECT"
printf '  - 停止: bash %s/deploy-local.sh --project %s --down\n' "$ROOT/scripts" "$PROJECT"
if [ -s "$RELEASES_DIR/release-index.yaml" ]; then
  printf '  - Agent 安装: 控制台「资产与端点 → 端点 → 注册并安装 Agent」\n'
fi
printf '提示：默认 compose 为明文 HTTP/gRPC（仅适合本机或受控内网）；对外暴露前须启用 TLS。\n'
