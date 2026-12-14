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
SKILL_SANDBOX_FILE="$COMPOSE_DIR/compose.skill-sandbox.yaml"
SKILL_RUNNER_CONFIG="$COMPOSE_DIR/skill-sandbox.runtime.yaml"
SECRETS_DIR="$COMPOSE_DIR/secrets"
RELEASES_DIR="$COMPOSE_DIR/agent-releases"

PROJECT="axivow"
WEB_PORT=80
WITH_AGENT=0
WITH_GATEWAY=0
WITH_SANDBOX=0
SKILL_MODELS_FILE=""
AGENT_BUNDLE=""
AGENT_VERSION="$(date +%Y.%m.%d)"
GRPC_TLS=0
SECURE_COOKIES=0
INSTALL_DEPS=1
CHECK_DEPS=0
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
  --with-sandbox        构建并部署单机 Skill 沙箱，使用控制台的默认 Anthropic 模型
  --sandbox-models-file PATH
                        为 Runner 指定模型配置，PATH 为 models_config 卷内的绝对路径
  --agent-bundle PATH   导入已构建的发布包（tar.gz 或目录，含 release-index.yaml
                        与制品）；存在 PATH.sha256 时先校验发布包完整性
  --agent-version VER   配合 --with-agent 指定制品版本（默认当天日期）
  --grpc-tls            声明 Agent 经 CLB/前置代理以 TLS 访问 gRPC（证书在代理终止，
                        后端 gRPC 保持明文；安装脚本会为 Agent 生成 TLS 配置）
  --secure-cookies      设置 session.cookies_secure: true（仅当浏览器经 HTTPS 访问控制台）
  --no-install-deps     只检查宿主机依赖，不尝试自动安装（Debian/Ubuntu 默认用 apt 安装
                        Docker、Compose v2、Go、zip、python3 等缺失项）
  --check-deps          检查依赖后立即退出，不执行部署
  --down                停止并移除本次部署的容器与网络（包含已启用的 Gateway/单机
                        Skill 沙箱，保留数据卷）
  -h, --help            显示帮助

首次运行会自动生成（已存在的文件不会覆盖）:
  deployments/docker/secrets/postgres-password       随机数据库密码
  deployments/docker/secrets/policy-signing-key.pem  ed25519 策略签名私钥

启用 --grpc-tls/--secure-cookies/--with-sandbox 后会生成 deployments/docker/backend.runtime.yaml
与 compose.runtime.yaml（均不入库；--with-sandbox 还会生成 skill-sandbox.runtime.yaml）；
基础 backend.yaml 保持只读。使用 --grpc-tls 时证书由 CLB 或前置代理管理，Axivow 不保存
TLS 证书/私钥。

启动后控制台: http://localhost（80 端口；全新数据库首次登录 admin/123456 并强制改密）。
EOF
}

die() { printf '错误：%s\n' "$*" >&2; exit 1; }
say() { printf '==> %s\n' "$*"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "需要 $1，请先安装"; }

# privileged 统一处理需要 root 的安装步骤：已是 root 直接执行，否则走 sudo。
privileged() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
    return
  fi
  command -v sudo >/dev/null 2>&1 \
    || die "安装依赖需要 root 权限：请用 root 运行，或先手动安装缺失依赖"
  sudo "$@"
}

# agent_build_needed 与主流程的自动打包条件保持一致：显式 --with-agent，或两个
# 制品目录都没有发布索引（会走“从当前源码自动构建”）。--agent-bundle 不需要 Go。
agent_build_needed() {
  [ "$ACTION" = "down" ] && return 1
  [ "$WITH_AGENT" = 1 ] && return 0
  [ -n "$AGENT_BUNDLE" ] && return 1
  [ -s "$ROOT/agent-releases/release-index.yaml" ] && return 1
  [ -s "$RELEASES_DIR/release-index.yaml" ] && return 1
  return 0
}

# agent_release_needed 判断本次部署是否会读取/校验 Agent 发布索引或发布包。
agent_release_needed() {
  [ "$ACTION" = "down" ] && return 1
  [ "$WITH_AGENT" = 1 ] && return 0
  [ -n "$AGENT_BUNDLE" ] && return 0
  [ -s "$ROOT/agent-releases/release-index.yaml" ] && return 0
  [ -s "$RELEASES_DIR/release-index.yaml" ] && return 0
  return 1
}

# go_version_ok 接受 >= 1.21 的 Go：package-agent.sh 通过 GOTOOLCHAIN 固定
# go1.26.11，1.21 起支持工具链自动切换；更旧的版本需要直接安装锁定版本。
go_version_ok() {
  command -v go >/dev/null 2>&1 || return 1
  local version major minor
  version="$(go version 2>/dev/null | awk '{print $3}' | sed 's/^go//')"
  major="${version%%.*}"
  minor="${version#*.}"
  minor="${minor%%.*}"
  [ "$major" -ge 1 ] 2>/dev/null || return 1
  [ "$major" -gt 1 ] || [ "$minor" -ge 21 ] 2>/dev/null || return 1
  return 0
}

# install_go_toolchain 安装与 go.mod 锁定的 Go 1.26.11 一致的官方工具链。
install_go_toolchain() {
  local arch tmp
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "不支持的架构 $(uname -m)，请手动安装 Go 1.26.11" ;;
  esac
  say "安装 Go 1.26.11（linux/$arch）"
  tmp="$(mktemp -d)"
  if ! curl -fsSL "https://go.dev/dl/go1.26.11.linux-${arch}.tar.gz" -o "$tmp/go.tgz"; then
    say "go.dev 下载失败，改用阿里云镜像"
    curl -fsSL "https://mirrors.aliyun.com/golang/go1.26.11.linux-${arch}.tar.gz" \
      -o "$tmp/go.tgz" \
      || die "Go 工具链下载失败，请手动安装 Go 1.26.11 后重试"
  fi
  privileged rm -rf /usr/local/go
  privileged tar -C /usr/local -xzf "$tmp/go.tgz"
  privileged ln -sf /usr/local/go/bin/go /usr/local/bin/go
  privileged ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
  export PATH="/usr/local/bin:$PATH"
  rm -rf "$tmp"
  command -v go >/dev/null 2>&1 || die "Go 已解压但 PATH 中不可用，请把 /usr/local/bin 加入 PATH"
  say "Go 已安装：$(go version)"
}

ensure_docker_running() {
  docker info >/dev/null 2>&1 && return 0
  say "Docker 守护进程未运行，尝试启动"
  if command -v systemctl >/dev/null 2>&1; then
    privileged systemctl enable --now docker >/dev/null 2>&1 || true
  fi
  docker info >/dev/null 2>&1 \
    || die "Docker 守护进程未运行，或当前用户无权访问（可执行 systemctl start docker）"
}

# ensure_dependencies 按本次部署实际需要的依赖逐项检查，Debian/Ubuntu 上缺失项
# 直接用 apt 安装；其他发行版只报缺失清单，不尝试修改系统。
ensure_dependencies() {
  local missing=() packages=()

  command -v docker >/dev/null 2>&1 || { missing+=(Docker); packages+=(docker.io); }
  command -v openssl >/dev/null 2>&1 || { missing+=(openssl); packages+=(openssl); }
  command -v curl >/dev/null 2>&1 || { missing+=(curl); packages+=(curl); }
  command -v awk >/dev/null 2>&1 || { missing+=(awk); packages+=(gawk); }
  command -v tar >/dev/null 2>&1 || { missing+=(tar); packages+=(tar); }
  if command -v docker >/dev/null 2>&1 && ! docker compose version >/dev/null 2>&1; then
    missing+=(Compose-v2)
    packages+=(docker-compose-v2)
  fi

  if agent_release_needed || agent_build_needed || [ "$WITH_SANDBOX" = 1 ] || [ "$GRPC_TLS" = 1 ] || [ "$SECURE_COOKIES" = 1 ]; then
    if command -v python3 >/dev/null 2>&1; then
      python3 -c 'import yaml' >/dev/null 2>&1 \
        || { missing+=(PyYAML); packages+=(python3-yaml); }
    else
      missing+=(python3)
      packages+=(python3 python3-yaml)
    fi
  fi
  if agent_release_needed || agent_build_needed || [ "$WITH_SANDBOX" = 1 ]; then
    command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 \
      || { missing+=(sha256sum); packages+=(coreutils); }
  fi
  if agent_build_needed; then
    command -v zip >/dev/null 2>&1 || { missing+=(zip); packages+=(zip); }
    go_version_ok || missing+=(Go)
  fi

  if [ "${#missing[@]}" -gt 0 ]; then
    if [ "$INSTALL_DEPS" = 0 ]; then
      die "缺少依赖：${missing[*]}；已指定 --no-install-deps，请手动安装后重试"
    fi
    command -v apt-get >/dev/null 2>&1 \
      || die "缺少依赖：${missing[*]}；当前系统没有 apt-get，请手动安装后重试"
    say "安装缺失依赖：${missing[*]}"
    privileged env DEBIAN_FRONTEND=noninteractive apt-get update \
      || die "apt-get update 失败，请检查软件源和网络"
    if [ "${#packages[@]}" -gt 0 ]; then
      privileged env DEBIAN_FRONTEND=noninteractive \
        apt-get install -y --no-install-recommends "${packages[@]}" \
        || die "依赖安装失败：${packages[*]}"
    fi
    case " ${missing[*]} " in
      *" Go "*) install_go_toolchain ;;
    esac
  fi

  if agent_release_needed; then
    command -v python3 >/dev/null 2>&1 || die "python3 安装后仍不可用"
    python3 -c 'import yaml' >/dev/null 2>&1 \
      || die "python3 无法导入 yaml；请安装 python3-yaml（或 PyYAML）后重试"
  fi

  command -v docker >/dev/null 2>&1 || die "Docker 安装后仍不可用"
  docker compose version >/dev/null 2>&1 \
    || die "需要 Docker Compose v2（docker compose）。Ubuntu 24.04 可执行：apt-get install -y docker-compose-v2"
  ensure_docker_running
}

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
    --with-sandbox)
      WITH_SANDBOX=1
      shift
      ;;
    --sandbox-models-file)
      SKILL_MODELS_FILE="${2:?--sandbox-models-file 缺少路径}"
      shift 2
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
    --no-install-deps)
      INSTALL_DEPS=0
      shift
      ;;
    --check-deps)
      CHECK_DEPS=1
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
if [ -n "$SKILL_MODELS_FILE" ]; then
  [ "$WITH_SANDBOX" = 1 ] || die "--sandbox-models-file 需配合 --with-sandbox"
  [[ "$SKILL_MODELS_FILE" =~ ^/var/lib/axivow/models/[A-Za-z0-9_.-]+\.yaml$ ]] \
    || die "模型配置须为 /var/lib/axivow/models/ 下的 YAML 文件"
fi

ensure_dependencies

if [ "$CHECK_DEPS" = 1 ]; then
  say "依赖检查通过（未执行部署）"
  exit 0
fi

compose() {
  local files=(-f "$COMPOSE_FILE" -f "$GATEWAY_FILE")
  if [ "$WITH_SANDBOX" = 1 ]; then
    files+=(-f "$SKILL_SANDBOX_FILE")
  fi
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
  if [ "$GRPC_TLS" = 0 ] && [ "$SECURE_COOKIES" = 0 ] && [ "$WITH_SANDBOX" = 0 ]; then
    return 0
  fi
  need_cmd python3
  python3 -c 'import yaml' >/dev/null 2>&1 ||
    die "生成部署配置需要 python3 与 PyYAML（pip install pyyaml 或发行版包）"
  python3 - "$COMPOSE_DIR/backend.yaml" "$RUNTIME_CONFIG" "$GRPC_TLS" \
    "$SECURE_COOKIES" "$WITH_SANDBOX" "$SKILL_RUNNER_CONFIG" "${SKILL_IMAGE_ID:-}" "$SKILL_MODELS_FILE" <<'PY'
import os, re, sys, yaml
src, dst, grpc, cookies, sandbox, runner_path, image, sandbox_models_file = sys.argv[1:]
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
if sandbox == "1":
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", image):
        sys.exit("Skill 评估镜像 ID 无效")
    socket = "/run/axivow-skill-sandbox/runner.sock"
    cfg.setdefault("sandbox", {})["skill_runner_socket"] = socket
    auto_sandbox = cfg.setdefault("assessment_auto", {}).setdefault("sandbox", {})
    concurrency = auto_sandbox.setdefault("concurrency", 1)
    runner = {
        "socket": socket,
        "image": image,
        "models_file": sandbox_models_file or cfg.get("models_file") or "/var/lib/axivow/models/models.yaml",
        "concurrency": concurrency,
    }
    runner_tmp = runner_path + ".tmp"
    with open(runner_tmp, "w", encoding="utf-8") as fh:
        yaml.safe_dump(runner, fh, sort_keys=False)
    os.chmod(runner_tmp, 0o644)
    os.replace(runner_tmp, runner_path)
tmp = dst + ".tmp"
with open(tmp, "w", encoding="utf-8") as fh:
    yaml.safe_dump(cfg, fh, sort_keys=False, allow_unicode=True)
# 容器以 nonroot 读取；配置本身不含密钥，保持 0644。
os.chmod(tmp, 0o644)
os.replace(tmp, dst)
PY
  local backend_digest
  backend_digest="$(openssl dgst -sha256 -r "$RUNTIME_CONFIG" | awk '{print $1}')"
  cat >"$RUNTIME_OVERRIDE" <<EOF
services:
  api:
    labels:
      com.axivow.backend-config: "$backend_digest"
    volumes:
      - $RUNTIME_CONFIG:/etc/axivow/backend.yaml:ro
  worker:
    labels:
      com.axivow.backend-config: "$backend_digest"
    volumes:
      - $RUNTIME_CONFIG:/etc/axivow/backend.yaml:ro
EOF
  if [ "$WITH_SANDBOX" = 1 ]; then
    local runner_digest
    runner_digest="$(openssl dgst -sha256 -r "$SKILL_RUNNER_CONFIG" | awk '{print $1}')"
    cat >>"$RUNTIME_OVERRIDE" <<EOF
  skill-sandbox:
    labels:
      com.axivow.skill-sandbox-config: "$runner_digest"
EOF
  fi
  say "已生成运行时配置：$RUNTIME_CONFIG"
  if [ "$SECURE_COOKIES" = 1 ]; then
    printf '提示：--secure-cookies 仅在浏览器经 HTTPS 访问控制台时启用；纯 HTTP 本地访问会无法保持登录。\n' >&2
  fi
}

prepare_skill_sandbox() {
  local tag="axivow/skill-eval:$PROJECT"
  say "构建 Skill 评估镜像"
  docker build -f "$ROOT/deployments/skill-sandbox/Dockerfile.eval" \
    -t "$tag" "$ROOT/deployments/skill-sandbox"
  SKILL_IMAGE_ID="$(docker image inspect --format '{{.Id}}' "$tag")"
}

stop_skill_sandbox() {
  [ -f "$SKILL_RUNNER_CONFIG" ] || return 0
  docker compose -f "$COMPOSE_FILE" -f "$SKILL_SANDBOX_FILE" -p "$PROJECT" stop skill-sandbox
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
  local holder holder_project
  holder="$(docker ps --filter "publish=$port" --format '{{.Names}}' 2>/dev/null | head -n1 || true)"
  if [ -n "$holder" ]; then
    holder_project="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$holder" 2>/dev/null || true)"
    [ "$holder_project" = "$PROJECT" ] && return 0
    die "端口 $port 已被容器 $holder 占用；同一宿主机只能运行一个 Axivow Compose 项目，请先停止该容器"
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
  [ -d "$SECRETS_DIR" ] || return 0
  local wrong_owner
  wrong_owner="$(find "$SECRETS_DIR" ! -uid 65532 -print -quit 2>/dev/null || echo unknown)"
  if [ -z "$wrong_owner" ]; then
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

gateway_container_exists() {
  docker ps -a --filter "label=com.docker.compose.project=$PROJECT" \
    --filter "label=com.docker.compose.service=gateway" \
    --format '{{.Names}}' 2>/dev/null | grep -q .
}

if [ "$ACTION" = "down" ]; then
  if [ -f "$SKILL_RUNNER_CONFIG" ]; then
    WITH_SANDBOX=1
  fi
  down_files=(-f "$COMPOSE_FILE" -f "$GATEWAY_FILE")
  if [ "$WITH_SANDBOX" = 1 ]; then
    down_files+=(-f "$SKILL_SANDBOX_FILE")
  fi
  if [ -f "$RUNTIME_OVERRIDE" ]; then
    down_files+=(-f "$RUNTIME_OVERRIDE")
  fi
  if gateway_container_exists; then
    docker compose "${down_files[@]}" --profile gateway -p "$PROJECT" down
  else
    compose down
  fi
  say "已停止容器与网络；数据卷 ${PROJECT}_pgdata 保留"
  exit 0
fi

prepare_password_secret
prepare_signing_key
if [ "$WITH_GATEWAY" = 1 ]; then
  prepare_gateway_secrets
fi
prepare_secret_ownership
if [ "$WITH_SANDBOX" = 1 ]; then
  prepare_skill_sandbox
else
  stop_skill_sandbox
fi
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
if [ "$WITH_SANDBOX" = 1 ]; then
  compose exec -T skill-sandbox curl -fsS --unix-socket /run/axivow-skill-sandbox/runner.sock http://localhost/healthz </dev/null
  say "Skill 沙箱 Runner 就绪"
fi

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
if [ "$WITH_SANDBOX" = 1 ]; then
  if [ -n "$SKILL_MODELS_FILE" ]; then
    printf '  - Skill 沙箱：使用独立模型配置 %s，可在 Skill 检测任务中启用沙箱。\n' "$SKILL_MODELS_FILE"
  else
    printf '  - Skill 沙箱：为控制台设置 Anthropic 协议默认模型，再在 Skill 检测任务中启用沙箱。\n'
  fi
fi
printf '  - 日志: docker compose -f %s -f %s -p %s logs -f api\n' "$COMPOSE_FILE" "$GATEWAY_FILE" "$PROJECT"
printf '  - 停止: bash %s/deploy-local.sh --project %s --down\n' "$ROOT/scripts" "$PROJECT"
if [ -s "$RELEASES_DIR/release-index.yaml" ]; then
  printf '  - Agent 安装: 控制台「AI BOM → 终端 → 注册并安装 Agent」\n'
fi
printf '提示：默认 compose 为明文 HTTP/gRPC（仅适合本机或受控内网）；对外暴露前须启用 TLS。\n'
