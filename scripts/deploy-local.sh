#!/usr/bin/env bash
# Axivow 本地一键部署：准备 secrets → 构建并启动 Control Plane。
# 只生成 deployments/docker 下的 secret 文件；Axivow 运行时配置仍来自只读挂载的 YAML，
# 不读取、不写入任何环境变量配置。
set -euo pipefail
trap 'printf "部署失败：第 %s 行退出\n" "$LINENO" >&2' ERR

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="$ROOT/deployments/docker"
COMPOSE_FILE="$COMPOSE_DIR/compose.yaml"
GATEWAY_FILE="$COMPOSE_DIR/compose.gateway.yaml"
SECRETS_DIR="$COMPOSE_DIR/secrets"
RELEASES_DIR="$COMPOSE_DIR/agent-releases"

PROJECT="axivow"
WEB_PORT=80
WITH_AGENT=0
WITH_GATEWAY=0
AGENT_BUNDLE=""
AGENT_VERSION="$(date +%Y.%m.%d)"
GRPC_TLS=0
SECURE_COOKIES=0
RUNTIME_CONFIG="$COMPOSE_DIR/backend.runtime.yaml"
RUNTIME_OVERRIDE="$COMPOSE_DIR/compose.runtime.yaml"
ACTION="up"

usage() {
  cat <<'EOF'
用法: scripts/deploy-local.sh [选项]

  --project NAME        Compose 项目名（默认 axivow）
  --with-agent          从当前源码构建全平台 Agent 制品到 agent-releases/ 并同步
                        （默认会自动同步仓库根目录 agent-releases/ 的最新构建）
  --with-gateway        生成 Gateway secret 并启动可选 AI Security Gateway
  --agent-bundle PATH   导入已构建的发布包（tar.gz 或目录，含 release-index.yaml
                        与制品）；存在 PATH.sha256 时先校验发布包完整性
  --agent-version VER   配合 --with-agent 指定制品版本（默认当天日期）
  --grpc-tls            声明 Agent 经 CLB/前置代理以 TLS 访问 gRPC（证书在代理终止，
                        后端 gRPC 保持明文；安装脚本会为 Agent 生成 TLS 配置）
  --secure-cookies      设置 session.cookies_secure: true（仅当浏览器经 HTTPS 访问控制台）
  --down                停止并移除本次部署的容器与网络（保留数据卷）
  -h, --help            显示帮助

首次运行会自动生成（已存在的文件不会覆盖）:
  deployments/docker/secrets/postgres-password       随机数据库密码
  deployments/docker/secrets/policy-signing-key.pem  ed25519 策略签名私钥

启用 --grpc-tls/--secure-cookies 后会生成 deployments/docker/backend.runtime.yaml
与 compose.runtime.yaml（均不入库）；基础 backend.yaml 保持只读。证书由 CLB
或前置代理管理，Axivow 不保存 TLS 证书/私钥。

启动后控制台: http://localhost（80 端口；全新数据库首次登录 admin/123456 并强制改密）。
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
    --with-gateway)
      WITH_GATEWAY=1
      shift
      ;;
    --agent-bundle)
      AGENT_BUNDLE="${2:?--agent-bundle 缺少发布包路径}"
      shift 2
      ;;
    --agent-version)
      AGENT_VERSION="${2:?--agent-version 缺少版本号}"
      shift 2
      ;;
    --grpc-tls)
      GRPC_TLS=1
      shift
      ;;
    --secure-cookies)
      SECURE_COOKIES=1
      shift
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

compose() {
  local files=(-f "$COMPOSE_FILE" -f "$GATEWAY_FILE")
  if [ -f "$RUNTIME_OVERRIDE" ]; then
    files+=(-f "$RUNTIME_OVERRIDE")
  fi
  docker compose "${files[@]}" -p "$PROJECT" "$@"
}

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

# write_runtime_config 从只读的 backend.yaml 生成本次部署的运行时配置，并生成
# 一个只替换 api/worker 配置挂载源的 Compose 覆盖文件。没有 TLS/Cookie 参数时
# 删除旧生成物，避免上一次的 TLS 配置悄悄继续生效。
write_runtime_config() {
  rm -f "$RUNTIME_CONFIG" "$RUNTIME_OVERRIDE"
  if [ "$GRPC_TLS" = 0 ] && [ "$SECURE_COOKIES" = 0 ]; then
    return 0
  fi
  need_cmd python3
  python3 -c 'import yaml' >/dev/null 2>&1 ||
    die "启用 --grpc-tls/--secure-cookies 需要 python3 与 PyYAML（pip install pyyaml 或发行版包）"
  python3 - "$COMPOSE_DIR/backend.yaml" "$RUNTIME_CONFIG" "$GRPC_TLS" \
    "$SECURE_COOKIES" <<'PY'
import os, sys, yaml
src, dst, grpc, cookies = sys.argv[1:5]
with open(src, encoding="utf-8") as fh:
    cfg = yaml.safe_load(fh) or {}
if grpc == "1":
    # 证书在 CLB/前置代理终止；只告诉安装脚本 Agent 必须使用 TLS，
    # 后端 gRPC 监听保持明文。
    section = cfg.get("installer") or {}
    section["external_grpc_tls"] = True
    cfg["installer"] = section
if cookies == "1":
    section = cfg.get("session") or {}
    section["cookies_secure"] = True
    cfg["session"] = section
tmp = dst + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    yaml.safe_dump(cfg, fh, sort_keys=False, allow_unicode=True)
# 容器以 nonroot 读取；配置本身不含密钥，保持 0644。
os.chmod(tmp, 0o644)
os.replace(tmp, dst)
PY
  cat >"$RUNTIME_OVERRIDE" <<EOF
services:
  api:
    volumes:
      - $RUNTIME_CONFIG:/etc/axivow/backend.yaml:ro
  worker:
    volumes:
      - $RUNTIME_CONFIG:/etc/axivow/backend.yaml:ro
EOF
  say "已生成运行时配置：$RUNTIME_CONFIG"
  if [ "$SECURE_COOKIES" = 1 ]; then
    printf '提示：--secure-cookies 仅在浏览器经 HTTPS 访问控制台时启用；纯 HTTP 本地访问会无法保持登录。\n' >&2
  fi
}

# prepare_gateway_secrets 只在 --with-gateway 时调用：生成 Backend/Gateway 共用的
# 控制令牌，并从策略签名私钥导出 Bundle 校验公钥。已存在的文件不覆盖。
prepare_gateway_secrets() {
  local token="$SECRETS_DIR/gateway-control-token"
  local pub="$SECRETS_DIR/bundle.pub"
  if [ -s "$token" ]; then
    say "复用现有 Gateway 控制令牌：$token"
  else
    mkdir -p "$SECRETS_DIR"
    (umask 077 && openssl rand -hex 32 >"$token")
    chmod 600 "$token"
    say "已生成 Gateway 控制令牌：$token"
  fi
  if [ -s "$pub" ]; then
    say "复用现有 Gateway Bundle 公钥：$pub"
  else
    openssl pkey -in "$SECRETS_DIR/policy-signing-key.pem" -pubout -out "$pub" 2>/dev/null ||
      die "无法从策略签名私钥导出 Gateway Bundle 公钥：$SECRETS_DIR/policy-signing-key.pem"
    chmod 644 "$pub"
    say "已导出 Gateway Bundle 公钥：$pub"
  fi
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

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    die "缺少 sha256sum/shasum，无法校验发布包"
  fi
}

# validate_releases_dir 校验 release-index.yaml 引用的每个制品都存在且
# SHA-256 一致。索引同时兼容 package-agent.sh（pyyaml）与 Backend 上传后
# 重写的格式（序列缩进不同），因此只按键名解析。
validate_releases_dir() {
  local dir="$1"
  local entry
  [ -s "$dir/release-index.yaml" ] || die "发布目录缺少 release-index.yaml：$dir"
  local bad=0 artifact sha actual
  while IFS='|' read -r artifact sha; do
    [ -n "$artifact" ] || { printf '发布索引存在缺少 artifact 的条目\n' >&2; bad=1; continue; }
    [ -n "$sha" ] || { printf '发布索引条目缺少 file_sha256：%s\n' "$artifact" >&2; bad=1; continue; }
    if [ ! -f "$dir/$artifact" ]; then
      printf '缺少制品文件：%s\n' "$artifact" >&2
      bad=1
      continue
    fi
    actual="$(sha256_file "$dir/$artifact")"
    if [ "$actual" != "$sha" ]; then
      printf 'SHA-256 不匹配：%s\n' "$artifact" >&2
      bad=1
    fi
  done < <(awk '
    function trim(v) {
      gsub(/^[[:space:]]+/, "", v)
      gsub(/[[:space:]]+$/, "", v)
      gsub(/^["'"'"']|["'"'"']$/, "", v)
      return v
    }
    /^[[:space:]]*-[[:space:]]*version:/ {
      if (artifact != "") print artifact "|" sha
      artifact = ""; sha = ""
      next
    }
    $0 ~ /^[[:space:]]+artifact:/ {
      line = $0
      sub(/^[[:space:]]+artifact:[[:space:]]*/, "", line)
      artifact = trim(line)
      next
    }
    $0 ~ /^[[:space:]]+file_sha256:/ {
      line = $0
      sub(/^[[:space:]]+file_sha256:[[:space:]]*/, "", line)
      sha = trim(line)
      next
    }
    END { if (artifact != "") print artifact "|" sha }
  ' "$dir/release-index.yaml")
  [ "$bad" = 0 ] || die "发布目录校验失败：$dir"
  say "发布索引校验通过：$dir"
}

package_agent() {
  need_cmd go
  need_cmd python3
  say "构建全平台 Agent 制品（版本 $AGENT_VERSION）"
  AXIVOW_RELEASE_DIR="$RELEASES_DIR" \
    bash "$ROOT/scripts/package-agent.sh" "$AGENT_VERSION"
  validate_releases_dir "$RELEASES_DIR"
}

import_agent_bundle() {
  local src="$1"
  local dir="" tmp="" clean entry
  if [ -d "$src" ]; then
    dir="$src"
  elif [ -f "$src" ]; then
    if [ -s "$src.sha256" ]; then
      local expected actual
      expected="$(awk '{print $1}' "$src.sha256")"
      actual="$(sha256_file "$src")"
      [ "$expected" = "$actual" ] || die "发布包 SHA-256 校验失败：$src"
      say "发布包完整性校验通过"
    fi
    tmp="$(mktemp -d)"
    trap "rm -rf '$tmp'" EXIT
    while IFS= read -r entry; do
      clean="${entry#./}"
      # 跳过 macOS tar 的 AppleDouble 与 Finder 元数据条目。
      case "$clean" in
        ._* | .DS_Store) continue ;;
      esac
      case "$clean" in
        "" | */* | *..*)
          die "发布包包含非法路径：$entry（只允许扁平文件名）"
          ;;
      esac
    done < <(tar -tzf "$src")
    tar -xzf "$src" -C "$tmp" --exclude='._*' --exclude='.DS_Store'
    dir="$tmp"
  else
    die "发布包不存在：$src"
  fi
  validate_releases_dir "$dir"
  mkdir -p "$RELEASES_DIR"
  cp -f "$dir"/* "$RELEASES_DIR"/
  say "已导入 Agent 发布制品到 $RELEASES_DIR"
}

# auto_sync_local_releases 在未指定 --with-agent/--agent-bundle 时，自动把仓库
# 根目录 agent-releases/（package-agent.sh 的默认输出）同步到部署目录，并按
# version/os/arch 合并索引。这样首次部署无需手动导入即可安装最新 Agent；
# 索引中排除 -test 变体，避免测试构建被安装脚本当成最新版本。
auto_sync_local_releases() {
  local src="$ROOT/agent-releases"
  [ -s "$src/release-index.yaml" ] || return 0
  say "检测到本地 Agent 构建目录，自动同步最新制品：$src"
  validate_releases_dir "$src"
  mkdir -p "$RELEASES_DIR"
  cp -f "$src"/axivow-agent-* "$RELEASES_DIR"/ 2>/dev/null || true
  if command -v python3 >/dev/null 2>&1 && python3 -c 'import yaml' >/dev/null 2>&1; then
    python3 - "$RELEASES_DIR/release-index.yaml" "$src/release-index.yaml" <<'PY'
import sys
import yaml

dst_path, src_path = sys.argv[1], sys.argv[2]
try:
    with open(dst_path) as fh:
        base = yaml.safe_load(fh).get("releases") or []
except FileNotFoundError:
    base = []
with open(src_path) as fh:
    new = yaml.safe_load(fh).get("releases") or []

def key(e):
    return (str(e["version"]), str(e["os"]), str(e["arch"]))

merged = {key(e): e for e in new if "-test" not in str(e["version"])}
for e in base:
    merged.setdefault(key(e), e)

ordered, seen = [], set()
for e in base + new:
    k = key(e)
    if k in merged and k not in seen:
        ordered.append(merged[k])
        seen.add(k)
with open(dst_path, "w") as fh:
    yaml.safe_dump({"releases": ordered}, fh, sort_keys=False, allow_unicode=True)
PY
  else
    cp -f "$src/release-index.yaml" "$RELEASES_DIR/release-index.yaml"
    say "警告：缺少 python3/PyYAML，已直接覆盖发布索引（旧版本条目可能不再展示）"
  fi
  validate_releases_dir "$RELEASES_DIR"
  say "已同步最新 Agent 制品到 $RELEASES_DIR"
}

prepare_secret_ownership() {
  # API/Worker 以 distroless nonroot（uid 65532）运行。Linux 上 bind mount 保留
  # 宿主机属主：secret 为部署用户的 0600 时容器读不到并启动失败。macOS Docker
  # Desktop 的 bind mount 不保留该属主限制，不需要这一步。
  [ "$(uname -s)" = "Linux" ] || return 0
  if [ "$(stat -c '%u' "$SECRETS_DIR" 2>/dev/null || true)" = "65532" ]; then
    return 0
  fi
  if chown -R 65532:65532 "$SECRETS_DIR" 2>/dev/null; then
    say "已将 secret 属主调整为容器用户 65532:65532"
  else
    printf '警告：无法自动调整 %s 属主（需要 root），容器可能读不到 secret。\n' "$SECRETS_DIR" >&2
    printf '      请执行：sudo chown -R 65532:65532 %s\n' "$SECRETS_DIR" >&2
  fi
}

wait_for_health() {
  need_cmd curl
  say "等待 API 就绪（最多 120 秒）"
  local i
  for i in $(seq 1 60); do
    # NGINX 只反代 /api/；/healthz 会命中 SPA 回退并返回 200，不能作为探针。
    if curl -fsS -o /dev/null "http://localhost:${WEB_PORT}/api/v1/health" 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  compose ps
  die "120 秒内未通过健康检查；查看日志：docker compose -f $COMPOSE_FILE -f $GATEWAY_FILE -p $PROJECT logs api"
}

# check_services 在健康检查通过后确认四个常驻服务都在运行。Worker 没有 HTTP
# 健康端点，只能以容器状态判断；配置错误导致的 crash-loop 会在重试窗口后报错。
check_services() {
  local attempt states missing svc
  for attempt in $(seq 1 20); do
    states="$(compose ps --format '{{.Service}}={{.State}}' 2>/dev/null || true)"
    missing=""
    for svc in api worker web postgres; do
      printf '%s\n' "$states" | grep -qx "$svc=running" || missing="$missing $svc"
    done
    if [ -z "$missing" ]; then
      say "服务状态检查通过：api、worker、web、postgres 均在运行"
      return 0
    fi
    sleep 1
  done
  compose ps >&2 || true
  printf '以下服务未保持运行：%s\n' "$missing" >&2
  printf '查看日志：docker compose -f %s -f %s -p %s logs --tail 100 %s\n' \
    "$COMPOSE_FILE" "$GATEWAY_FILE" "$PROJECT" "${missing# }" >&2
  die "服务启动失败：$missing"
}

wait_for_gateway() {
  need_cmd curl
  say "等待 Gateway 就绪（最多 120 秒）"
  local i
  for i in $(seq 1 60); do
    if curl -fsS -o /dev/null "http://localhost:8443/livez" 2>/dev/null; then
      return 0
    fi
    sleep 2
  done
  compose ps
  die "Gateway 120 秒内未通过 /livez；查看日志：docker compose -f $COMPOSE_FILE -f $GATEWAY_FILE -p $PROJECT logs gateway"
}

if [ "$ACTION" = "down" ]; then
  compose down
  say "已停止容器与网络；数据卷 ${PROJECT}_pgdata 保留"
  exit 0
fi

prepare_password_secret
prepare_signing_key
if [ "$WITH_GATEWAY" = 1 ]; then
  prepare_gateway_secrets
fi
prepare_secret_ownership
write_runtime_config
check_port "$WEB_PORT"
check_port 9443
if [ "$WITH_GATEWAY" = 1 ]; then
  check_port 8443
fi

if [ "$WITH_AGENT" = 1 ] && [ -n "$AGENT_BUNDLE" ]; then
  die "--with-agent 与 --agent-bundle 只能选择一个"
fi
if [ "$WITH_AGENT" = 1 ]; then
  package_agent
elif [ -n "$AGENT_BUNDLE" ]; then
  import_agent_bundle "$AGENT_BUNDLE"
else
  # 默认自动保持最新：优先同步本机 agent-releases/ 的最新构建；完全没有制品
  # 且构建工具可用时，从当前源码自动构建，避免首次部署后还要手动导入。
  auto_sync_local_releases
  if [ ! -s "$RELEASES_DIR/release-index.yaml" ]; then
    if command -v go >/dev/null 2>&1 && command -v python3 >/dev/null 2>&1; then
      say "未发现本地 Agent 制品，自动从当前源码构建全平台发布"
      package_agent
    else
      say "提示：未发现 Agent 制品且缺少 go/python3，无法自动构建；控制台的 Agent 安装会提示“尚未发布制品”。"
      say "      可在构建机执行 make deploy-local-agent，或用 --agent-bundle 导入发布包（也可在控制台上传）"
    fi
  fi
fi

say "构建并启动 Control Plane（首次构建需要数分钟）"
compose up -d --build
wait_for_health
check_services

if [ "$WITH_GATEWAY" = 1 ]; then
  say "启动可选 AI Security Gateway"
  compose --profile gateway up -d --build gateway
  wait_for_gateway
fi

say "部署完成"
printf '  - 控制台: http://localhost:%s\n' "$WEB_PORT"
printf '  - 首次登录（全新数据卷）: admin / 123456，会强制改密；已初始化的数据卷请用既有管理员账号\n'
if [ "$WITH_GATEWAY" = 1 ]; then
  printf '  - AI Gateway: http://localhost:8443（/readyz 就绪需要 Backend 已发布策略 Bundle）\n'
fi
printf '  - 日志: docker compose -f %s -f %s -p %s logs -f api\n' "$COMPOSE_FILE" "$GATEWAY_FILE" "$PROJECT"
printf '  - 停止: bash %s/deploy-local.sh --project %s --down\n' "$ROOT/scripts" "$PROJECT"
if [ -s "$RELEASES_DIR/release-index.yaml" ]; then
  printf '  - Agent 安装: 控制台「资产与端点 → 端点 → 注册并安装 Agent」\n'
fi
printf '提示：默认 compose 为明文 HTTP/gRPC（仅适合本机或受控内网）；对外暴露前须启用 TLS。\n'
