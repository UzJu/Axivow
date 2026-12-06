#!/usr/bin/env bash
# 构建 Agent 制品并写入 release-index.yaml，供控制台下载。
# 交叉编译只用于产出制品；三平台探针行为必须各自实机验证。
# darwin 制品在归档前用 AXIVOW_CODESIGN_IDENTITY 指定的稳定身份重签，
# 否则 macOS 完全磁盘访问权限会在每次升级后失效。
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
# macOS 制品的真实代码签名身份，例如 "Developer ID Application: Axivow (TEAMID)"
# 或自托管部署自有的稳定证书。它与只写进 release index 的 AXIVOW_SIGNING_IDENTITY
# 不同：不重签的 Go darwin 制品只有 linker ad-hoc 签名，指定要求是 cdhash，每次
# 构建都会变化；macOS TCC（完全磁盘访问）按指定要求记录授权，升级替换二进制后
# 就会失效，用户必须手动重新授权。用稳定身份重签后指定要求不再绑定二进制内容。
CODESIGN_IDENTITY="${AXIVOW_CODESIGN_IDENTITY:-}"
# 可选：签名身份所在的专用 keychain 及其密码文件（0600）。放在专用 keychain
# 里可避免 codesign 在构建时弹出 keychain 交互授权；密码文件只供构建机本地
# 解锁使用，禁止提交或写入仓库。
CODESIGN_KEYCHAIN="${AXIVOW_CODESIGN_KEYCHAIN:-}"
CODESIGN_KEYCHAIN_PASSWORD_FILE="${AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE:-}"
# 签名工具：auto（默认）、codesign（macOS 专用）、rcodesign（可在 Linux 构建机
# 上签名 Mach-O）。auto 在存在 codesign 时用 codesign，否则在配置了 P12 时用
# rcodesign。rcodesign 只接 p12 证书/私钥，不读取 keychain。
CODESIGN_TOOL="${AXIVOW_CODESIGN_TOOL:-auto}"
CODESIGN_P12_FILE="${AXIVOW_CODESIGN_P12_FILE:-}"
CODESIGN_P12_PASSWORD_FILE="${AXIVOW_CODESIGN_P12_PASSWORD_FILE:-}"
# 留空时按身份自动选择：Developer ID 使用 Apple 时间戳服务，自管证书禁用
# 时间戳（Apple TSP 只接受 Apple 签发的证书）。显式值透传给 rcodesign。
CODESIGN_TIMESTAMP_URL="${AXIVOW_CODESIGN_TIMESTAMP_URL:-}"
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

# darwin 制品必须用稳定身份重签，否则 macOS 完全磁盘访问权限（TCC）会在每次
# 升级后失效：Go 对 darwin/arm64 只做 linker ad-hoc 签名，其指定要求
# （designated requirement）是 cdhash，二进制一变化就不再匹配已授予的权限。
# 重签后指定要求绑定证书/团队与固定 identifier，与二进制内容无关。
codesign_darwin() {
  local bin="$1" tool
  if [ -z "$CODESIGN_IDENTITY" ]; then
    echo "    WARNING: darwin 制品未使用稳定代码签名身份（未设置 AXIVOW_CODESIGN_IDENTITY）。" >&2
    echo "             该二进制是 ad-hoc 签名，macOS 完全磁盘访问权限在每次升级/替换后都会失效，" >&2
    echo "             用户必须手动重新授权。发布制品前必须设置 AXIVOW_CODESIGN_IDENTITY。" >&2
    return 0
  fi
  tool="$CODESIGN_TOOL"
  case "$tool" in
    auto)
      if command -v codesign >/dev/null 2>&1; then
        tool=codesign
      elif [ -n "$CODESIGN_P12_FILE" ]; then
        tool=rcodesign
      else
        echo "错误：需要签名但当前构建机既没有 codesign，也没有配置 rcodesign（AXIVOW_CODESIGN_P12_FILE）。" >&2
        exit 1
      fi
      ;;
    codesign|rcodesign) ;;
    *)
      echo "错误：AXIVOW_CODESIGN_TOOL 只支持 auto、codesign、rcodesign。" >&2
      exit 1
      ;;
  esac
  if [ "$tool" = "rcodesign" ]; then
    sign_darwin_rcodesign "$bin"
  else
    sign_darwin_codesign "$bin"
  fi
}

# macOS 构建机路径：使用系统 codesign，并校验指定要求不是 cdhash。
sign_darwin_codesign() {
  local bin="$1" req
  if ! command -v codesign >/dev/null 2>&1; then
    echo "错误：AXIVOW_CODESIGN_TOOL=codesign 但当前构建机没有 codesign；该工具只在 macOS 上可用。" >&2
    exit 1
  fi
  if [ -n "$CODESIGN_KEYCHAIN" ]; then
    if [ ! -f "$CODESIGN_KEYCHAIN" ]; then
      echo "错误：AXIVOW_CODESIGN_KEYCHAIN 指向的 keychain 不存在：$CODESIGN_KEYCHAIN" >&2
      exit 1
    fi
    if [ -n "$CODESIGN_KEYCHAIN_PASSWORD_FILE" ]; then
      if [ ! -r "$CODESIGN_KEYCHAIN_PASSWORD_FILE" ]; then
        echo "错误：无法读取 AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE：$CODESIGN_KEYCHAIN_PASSWORD_FILE" >&2
        exit 1
      fi
      if ! security unlock-keychain -p "$(cat "$CODESIGN_KEYCHAIN_PASSWORD_FILE")" "$CODESIGN_KEYCHAIN"; then
        echo "错误：无法解锁签名 keychain；确认密码文件与 keychain 匹配。" >&2
        exit 1
      fi
    fi
  fi
  local args=(--force)
  # 时间戳与 hardened runtime 只对 Developer ID 有意义：公证需要两者；macOS 27
  # 上自签名证书 + hardened runtime 的二进制会被执行系统直接 SIGKILL（实测）。
  case "$CODESIGN_IDENTITY" in
    "Developer ID Application:"*)
      args+=(--timestamp --options runtime)
      ;;
  esac
  if [ -n "$CODESIGN_KEYCHAIN" ]; then args+=(--keychain "$CODESIGN_KEYCHAIN"); fi
  args+=(--identifier com.axivow.agent --sign "$CODESIGN_IDENTITY" "$bin")
  if ! codesign "${args[@]}"; then
    echo "错误：codesign 签名失败（身份：$CODESIGN_IDENTITY）。确认证书及私钥已安装到构建机 keychain。" >&2
    exit 1
  fi
  if ! codesign --verify --strict "$bin"; then
    echo "错误：签名校验失败：$bin" >&2
    exit 1
  fi
  req="$(codesign -d -r- "$bin" 2>&1 || true)"
  if ! printf '%s' "$req" | grep -q 'designated =>'; then
    echo "错误：无法读取签名指定要求：$bin（$req）" >&2
    exit 1
  fi
  if printf '%s' "$req" | grep -q 'cdhash H'; then
    echo "错误：重签后指定要求仍是 cdhash（$(printf '%s' "$req" | tr '\n' ' ')）；" >&2
    echo "        该签名无法让完全磁盘访问权限跨升级保留。" >&2
    exit 1
  fi
  echo "    Signed with ${CODESIGN_IDENTITY}"
  echo "    $(printf '%s' "$req" | grep 'designated =>')"
}

# Linux/非 macOS 构建机路径：用 rcodesign 对 Mach-O 签名。证书与私钥只从
# P12 读取；签名完成后用 Apple codesign 之外的独立实现做完整性自检。
sign_darwin_rcodesign() {
  local bin="$1" out="$1.rcodesign.tmp" ts_url
  if ! command -v rcodesign >/dev/null 2>&1; then
    echo "错误：AXIVOW_CODESIGN_TOOL=rcodesign 但找不到 rcodesign 命令。" >&2
    exit 1
  fi
  if [ -z "$CODESIGN_P12_FILE" ]; then
    echo "错误：rcodesign 签名需要 AXIVOW_CODESIGN_P12_FILE（含证书与私钥的 p12）。" >&2
    exit 1
  fi
  if [ ! -r "$CODESIGN_P12_FILE" ]; then
    echo "错误：无法读取 AXIVOW_CODESIGN_P12_FILE：$CODESIGN_P12_FILE" >&2
    exit 1
  fi
  if [ -n "$CODESIGN_P12_PASSWORD_FILE" ] && [ ! -r "$CODESIGN_P12_PASSWORD_FILE" ]; then
    echo "错误：无法读取 AXIVOW_CODESIGN_P12_PASSWORD_FILE：$CODESIGN_P12_PASSWORD_FILE" >&2
    exit 1
  fi
  ts_url="$CODESIGN_TIMESTAMP_URL"
  if [ -z "$ts_url" ]; then
    case "$CODESIGN_IDENTITY" in
      "Developer ID Application:"*) ts_url="http://timestamp.apple.com/ts01" ;;
      *) ts_url="none" ;;
    esac
  fi
  rm -f "$out"
  local args=(sign --p12-file "$CODESIGN_P12_FILE")
  if [ -n "$CODESIGN_P12_PASSWORD_FILE" ]; then
    args+=(--p12-password-file "$CODESIGN_P12_PASSWORD_FILE")
  fi
  # hardened runtime 只对 Developer ID 有意义；macOS 27 上自签名证书 + runtime
  # 的二进制会被执行系统直接 SIGKILL（实测）。
  case "$CODESIGN_IDENTITY" in
    "Developer ID Application:"*) args+=(--code-signature-flags runtime) ;;
  esac
  args+=(--binary-identifier com.axivow.agent --timestamp-url "$ts_url" "$bin" "$out")
  if ! rcodesign "${args[@]}"; then
    rm -f "$out"
    echo "错误：rcodesign 签名失败（身份：$CODESIGN_IDENTITY）。确认 p12 与密码文件匹配。" >&2
    echo "        若 p12 由 OpenSSL 3 默认参数导出（AES/PBES2），rcodesign 0.29.0 会误报密码错误；" >&2
    echo "        请用 'openssl pkcs12 -export -legacy ...' 重新导出。" >&2
    exit 1
  fi
  mv -f "$out" "$bin"
  if ! rcodesign verify "$bin" >/dev/null 2>&1; then
    echo "错误：rcodesign 签名校验失败：$bin" >&2
    echo "        自管证书请使用单证书（自签名）p12；含 CA 证书链的 p12 在 rcodesign 0.29.0 下会生成不可验证的 CMS 签名。" >&2
    exit 1
  fi
  echo "    Signed with rcodesign (${CODESIGN_IDENTITY}, timestamp=${ts_url})"
}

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

  # 必须在生成归档前签名，确保归档内就是已签名二进制。
  if [ "$os" = "darwin" ]; then
    codesign_darwin "$OUT_DIR/${name}${ext}"
  fi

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
  # 索引里的 signing_identity 优先记录真实代码签名身份（darwin），否则保持
  # 原有发布密钥标签，供控制台区分本地未签名构建。
  entry_identity="$SIGNING_IDENTITY"
  if [ "$os" = "darwin" ] && [ -n "$CODESIGN_IDENTITY" ]; then
    entry_identity="$CODESIGN_IDENTITY"
  fi
  sig=""
  if [ -n "${AXIVOW_RELEASE_SIGNING_KEY:-}" ]; then
    command -v openssl >/dev/null 2>&1 || { echo "openssl is required for release signing" >&2; exit 1; }
    openssl dgst -sha256 -sign "$AXIVOW_RELEASE_SIGNING_KEY" \
      -out "$OUT_DIR/${artifact}.sig" "$OUT_DIR/${artifact}"
    sig="$(base64 < "$OUT_DIR/${artifact}.sig" | tr -d '\n')"
    if [ -z "$CODESIGN_IDENTITY" ]; then
      [ -n "${AXIVOW_SIGNING_IDENTITY:-}" ] || entry_identity="release-key"
    fi
  fi
  # Mods 源码包的稳定摘要，用于发布索引追溯（实际插件由二进制内嵌生成）。
  # 固定目录顺序：claude-code 后 kilocode；每个目录内按路径排序后串接，
  # 再对整串取 SHA-256，复用同一个 mods_bundle_sha256 字段。
  mods_sha="$(cd "$ROOT" && for mods_dir in agent/mods/claude-code agent/mods/kilocode; do find "$mods_dir" -type f -print0 | sort -z | sha256_files_stream; done | sha256_stdin)"

  python3 - "$OUT_DIR" "$VERSION" "$os" "$arch" "$artifact" "$sum" "$entry_identity" "$mods_sha" "$sig" "$MIN_SOURCE_VERSION" <<'PY'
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
if [ -n "$CODESIGN_IDENTITY" ]; then
  echo "Note: darwin artifacts are signed with the stable identity: $CODESIGN_IDENTITY"
else
  echo "Note: darwin artifacts are ad-hoc signed; macOS Full Disk Access must be re-granted after every"
  echo "      upgrade. Set AXIVOW_CODESIGN_IDENTITY to a stable code-signing identity before distribution."
fi
