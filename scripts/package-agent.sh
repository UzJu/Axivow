#!/usr/bin/env bash
# 构建 Agent 制品并写入 release-index.yaml，供控制台下载。
# 交叉编译只用于产出制品；三平台探针行为必须各自实机验证。
set -euo pipefail

# 打包依赖预检：缺失时给出安装/替代提示后直接退出，避免构建到一半才失败。
if ! command -v zip >/dev/null 2>&1; then
  echo "错误：缺少 zip，无法生成 Windows 制品。安装方式：macOS 通常自带；Debian/Ubuntu 执行 sudo apt-get install zip；RHEL 系执行 sudo dnf install zip。" >&2
  exit 1
fi
if command -v shasum >/dev/null 2>&1; then
  sha256_file() { shasum -a 256 -b "$1" | awk '{print $1}'; }
  sha256_files_stream() { xargs -0 shasum -a 256; }
  sha256_stdin() { shasum -a 256 | awk '{print $1}'; }
elif command -v sha256sum >/dev/null 2>&1; then
  sha256_file() { sha256sum "$1" | awk '{print $1}'; }
  sha256_files_stream() { xargs -0 sha256sum; }
  sha256_stdin() { sha256sum | awk '{print $1}'; }
else
  echo "错误：缺少 shasum 或 sha256sum，无法计算制品摘要。安装方式：macOS 通常自带 shasum（Perl）；Debian/Ubuntu 执行 sudo apt-get install coreutils；RHEL 系执行 sudo dnf install coreutils。" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "错误：缺少 python3，无法生成 release-index.yaml。安装方式：macOS 执行 brew install python 或从 python.org 安装；Debian/Ubuntu 执行 sudo apt-get install python3；RHEL 系执行 sudo dnf install python3。" >&2
  exit 1
fi
if ! python3 -c 'import yaml' >/dev/null 2>&1; then
  echo "错误：python3 缺少 PyYAML 模块，无法生成 release-index.yaml。安装方式：python3 -m pip install pyyaml，或使用发行版包（Debian/Ubuntu 执行 sudo apt-get install python3-yaml；RHEL 系执行 sudo dnf install python3-pyyaml）。" >&2
  exit 1
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# 发布制品必须使用 go.mod 声明的工具链，避免本机更新的 Go 抬高 macOS 最低版本。
export GOTOOLCHAIN=go1.26.10
# 中国大陆网络通常无法直连 proxy.golang.org。仅在调用方没有显式设置（环境变量
# 与 go env 都是默认值）时切换到带 | 回退的代理链：任意错误都会尝试下一个源，
# 海外环境仍可回退到官方代理。
if [ -z "${GOPROXY:-}" ]; then
  case "$(go env GOPROXY 2>/dev/null || true)" in
    ""|"https://proxy.golang.org,direct"|"https://proxy.golang.org")
      export GOPROXY="https://goproxy.cn|https://mirrors.aliyun.com/goproxy/|https://proxy.golang.org|direct"
      ;;
  esac
fi
VERSION="${1:-$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo 0.1.0)}"
OUT_DIR="${AXIVOW_RELEASE_DIR:-$ROOT/agent-releases}"
SIGNING_IDENTITY="${AXIVOW_SIGNING_IDENTITY:-local-unsigned}"
# 目标版本允许从哪些旧版本直接升级；空表示无下限约束。服务端预检消费
# release-index 的同名字段，不读取环境变量。
MIN_SOURCE_VERSION="${AXIVOW_MIN_SOURCE_VERSION:-}"

mkdir -p "$OUT_DIR"
TARGETS="${AXIVOW_TARGETS:-darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64}"

# bsdtar (macOS) stores Apple xattrs (com.apple.provenance, AppleDouble) in the
# archive and GNU tar warns about them on Linux. Probe support instead of
# parsing --help, which does not list these options on older bsdtar.
TAR_OPTS=""
probe="$OUT_DIR/.axivow-tar-probe"
: > "$probe" 2>/dev/null || true
if tar --no-mac-metadata --no-xattrs -cf /dev/null "$probe" >/dev/null 2>&1; then
  TAR_OPTS="--no-mac-metadata --no-xattrs"
fi
rm -f "$probe"

for target in $TARGETS; do
  os="${target%%/*}"
  arch="${target##*/}"
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  name="axivow-agent-${VERSION}-${os}-${arch}"
  echo "==> Building ${os}/${arch}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o "$OUT_DIR/${name}${ext}" "$ROOT/agent/cmd/axivow-agent"

  if [ "$os" = "windows" ]; then
    artifact="${name}.zip"
    (cd "$OUT_DIR" && zip -q -X -j "$artifact" "${name}${ext}")
  else
    artifact="${name}.tar.gz"
    (cd "$OUT_DIR" && COPYFILE_DISABLE=1 tar $TAR_OPTS -czf "$artifact" "${name}${ext}")
  fi

  # manifest 必须绑定归档本身的摘要（下载端以 ETag=归档 SHA-256 校验）。
  sha256_file "$OUT_DIR/${artifact}" > "$OUT_DIR/${name}.sha256"
  sum="$(cat "$OUT_DIR/${name}.sha256")"
  # 可选：用部署固定的发布私钥做 detached 签名；安装脚本用内嵌公钥验证。
  sig=""
  if [ -n "${AXIVOW_RELEASE_SIGNING_KEY:-}" ]; then
    command -v openssl >/dev/null 2>&1 || { echo "openssl is required for release signing" >&2; exit 1; }
    openssl dgst -sha256 -sign "$AXIVOW_RELEASE_SIGNING_KEY" \
      -out "$OUT_DIR/${artifact}.sig" "$OUT_DIR/${artifact}"
    sig="$(base64 < "$OUT_DIR/${artifact}.sig" | tr -d '\n')"
    SIGNING_IDENTITY="${AXIVOW_SIGNING_IDENTITY:-release-key}"
  fi
  # Mods 源码包的稳定摘要，用于发布索引追溯（实际插件由二进制内嵌生成）。
  # 固定目录顺序：claude-code 后 kilocode；每个目录内按路径排序后串接，
  # 再对整串取 SHA-256，复用同一个 mods_bundle_sha256 字段。
  mods_sha="$(cd "$ROOT" && for mods_dir in agent/mods/claude-code agent/mods/kilocode; do find "$mods_dir" -type f -print0 | sort -z | sha256_files_stream; done | sha256_stdin)"

  python3 - "$OUT_DIR" "$VERSION" "$os" "$arch" "$artifact" "$sum" "$SIGNING_IDENTITY" "$mods_sha" "$sig" "$MIN_SOURCE_VERSION" <<'PY'
import sys, os, yaml
out_dir, version, os_name, arch, artifact, sha, identity, mods_sha, sig, min_source = sys.argv[1:11]
path = os.path.join(out_dir, 'release-index.yaml')
data = {'releases': []}
if os.path.exists(path):
    with open(path) as f:
        data = yaml.safe_load(f) or {'releases': []}
entries = [r for r in data.get('releases', []) if not (r.get('version') == version and r.get('os') == os_name and r.get('arch') == arch)]
entry = {
    'version': version,
    'os': os_name,
    'arch': arch,
    'artifact': artifact,
    'file_sha256': sha,
    'signing_identity': identity,
    'min_agent_version': version,
    'mods_bundle_sha256': mods_sha,
    'release_notes': 'local build; probe behavior requires per-OS manual verification',
}
if min_source:
    entry['min_source_version'] = min_source
if sig:
    entry['file_signature'] = sig
entries.append(entry)
data['releases'] = sorted(entries, key=lambda r: (r['version'], r['os'], r['arch']))
# 原子写：先写同目录临时文件再 rename，避免中断时留下半个索引或丢失已有发布。
tmp_path = path + '.tmp'
with open(tmp_path, 'w') as f:
    yaml.safe_dump(data, f, sort_keys=False, allow_unicode=True)
os.replace(tmp_path, path)
print(f"  indexed {artifact} ({sha[:12]})")
PY
done

echo "==> Done: $OUT_DIR/release-index.yaml"
echo "Note: $SIGNING_IDENTITY is not a production signing identity; sign releases before distribution."
