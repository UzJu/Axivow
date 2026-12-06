#!/usr/bin/env bash
# 在单台 Linux 节点安装 Kata Containers 静态发行版，并注册 Docker runtime "kata"。
# 只做节点准备，不启动 Axivow Worker。脚本未在真实节点验证，执行前先阅读 README。
set -euo pipefail

version=""
sha256=""
archive=""
skip_kvm=false
write_daemon=false
force=false

usage() {
  cat <<'EOF'
用法: install-kata.sh --version VERSION --sha256 SHA256 [选项]

必填（二选一）:
  --version VERSION    Kata 版本，例如 3.12.0；从 GitHub Releases 下载
  --archive FILE       已下载的 kata-static-<version>-<arch>.tar.xz

必填校验:
  --sha256 SHA256      安装包 SHA-256（64 位十六进制），必须提供

可选:
  --skip-kvm-check     没有 /dev/kvm 时仍继续（仅用于排查，不构成生产支持）
  --write-daemon-json  仅当 /etc/docker/daemon.json 不存在时写入 runtime 注册
  --force              覆盖已存在的 /opt/kata
  -h, --help           显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) version="${2:-}"; shift 2 ;;
    --archive) archive="${2:-}"; shift 2 ;;
    --sha256) sha256="${2:-}"; shift 2 ;;
    --skip-kvm-check) skip_kvm=true; shift ;;
    --write-daemon-json) write_daemon=true; shift ;;
    --force) force=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [[ $EUID -ne 0 ]]; then
  echo "必须以 root 运行" >&2
  exit 2
fi
if [[ -z "$sha256" || ! "$sha256" =~ ^[0-9a-fA-F]{64}$ ]]; then
  echo "--sha256 必须是 64 位十六进制" >&2
  exit 2
fi
if [[ -z "$archive" && -z "$version" ]]; then
  echo "--version 或 --archive 必须提供一个" >&2
  exit 2
fi
if [[ -n "$version" && ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "--version 格式应为 x.y.z" >&2
  exit 2
fi

arch=$(uname -m)
case "$arch" in
  x86_64|aarch64|ppc64le|s390x) ;;
  *) echo "不支持的架构: $arch" >&2; exit 2 ;;
esac

if [[ ! -e /dev/kvm && "$skip_kvm" != true ]]; then
  echo "缺少 /dev/kvm：Kata 需要 KVM 或裸金属/嵌套虚拟化。确认后可用 --skip-kvm-check 继续。" >&2
  exit 3
fi
if ! command -v tar >/dev/null 2>&1 || ! command -v sha256sum >/dev/null 2>&1; then
  echo "需要 tar 与 sha256sum" >&2
  exit 2
fi
if [[ -e /opt/kata && "$force" != true ]]; then
  echo "/opt/kata 已存在；确认覆盖时使用 --force" >&2
  exit 2
fi

workdir=$(mktemp -d)
trap 'rm -rf "$workdir"' EXIT

if [[ -z "$archive" ]]; then
  if ! command -v curl >/dev/null 2>&1; then
    echo "需要 curl 下载安装包，或使用 --archive 提供本地文件" >&2
    exit 2
  fi
  archive="$workdir/kata-static-${version}-${arch}.tar.xz"
  url="https://github.com/kata-containers/kata-containers/releases/download/${version}/kata-static-${version}-${arch}.tar.xz"
  echo "下载 $url"
  curl --fail --location --retry 3 --output "$archive" "$url"
fi

echo "$sha256  $archive" | sha256sum --check -
tar -xJf "$archive" -C /

if [[ ! -x /opt/kata/bin/kata-runtime ]]; then
  echo "安装后未找到 /opt/kata/bin/kata-runtime" >&2
  exit 4
fi
/opt/kata/bin/kata-runtime --version

snippet='{
  "runtimes": {
    "kata": {
      "path": "/opt/kata/bin/kata-runtime"
    }
  }
}'

if [[ -f /etc/docker/daemon.json ]]; then
  echo "/etc/docker/daemon.json 已存在，未自动修改。请手工合并以下 runtime 注册后重启 Docker："
  echo "$snippet"
elif [[ "$write_daemon" == true ]]; then
  mkdir -p /etc/docker
  printf '%s\n' "$snippet" > /etc/docker/daemon.json
  echo "已写入 /etc/docker/daemon.json；执行 systemctl restart docker 后生效。"
else
  echo "未写入 /etc/docker/daemon.json。可使用 --write-daemon-json，或手工写入："
  echo "$snippet"
fi

echo "下一步：systemctl restart docker；然后运行 deployments/sandbox-node/preflight.sh --profile all。"
