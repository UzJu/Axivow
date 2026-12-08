#!/usr/bin/env bash
# Sandbox 节点安全验收。必须在专用 Linux 节点、以 root 执行。
# 用法: acceptance.sh --runtime runc --image registry.example/eval@sha256:<64hex>
# 退出码非 0 表示存在未通过的检查。
set -euo pipefail

runtime="runc"
image=""
name="axivow-acceptance-$RANDOM"
failures=0
checks=()

usage() {
  sed -n '2,5p' "$0"
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --runtime) runtime="${2:-}"; shift 2 ;;
    --image) image="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "未知参数: $1" >&2; usage ;;
  esac
done

if [[ -z "$image" ]]; then
  echo "--image 必填" >&2
  exit 2
fi
if [[ "$runtime" != "runc" && "$runtime" != "kata" ]]; then
  echo "--runtime 必须是 runc 或 kata" >&2
  exit 2
fi
if [[ "$(id -u)" -ne 0 ]]; then
  echo "必须以 root 执行" >&2
  exit 2
fi

record() {
  local ok="$1" name="$2" detail="$3"
  checks+=("{\"check\":\"$name\",\"ok\":$ok,\"detail\":\"$detail\"}")
  if [[ "$ok" == "true" ]]; then
    echo "PASS $name — $detail"
  else
    echo "FAIL $name — $detail"
    failures=$((failures + 1))
  fi
}

cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT

if docker info >/dev/null 2>&1; then
  record true docker "Docker Engine 可用"
else
  record false docker "docker info 失败"
  exit 1
fi

if docker info --format '{{json .Runtimes}}' | grep -q "\"$runtime\""; then
  record true runtime-registered "$runtime 已注册"
else
  record false runtime-registered "$runtime 未注册"
  exit 1
fi

if [[ "$runtime" == "kata" && ! -r /dev/kvm ]]; then
  record false kvm "/dev/kvm 不可读"
  exit 1
fi

docker run -d --name "$name" --runtime="$runtime" --read-only --user=1000:1000 \
  --cap-drop=ALL --security-opt=no-new-privileges --network=none \
  --pids-limit=128 --memory=512m --cpus=1 \
  --tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777 \
  "$image" sleep 300 >/dev/null
record true create "容器已创建"

actual_runtime="$(docker inspect --format '{{.HostConfig.Runtime}}' "$name")"
[[ "$actual_runtime" == "$runtime" ]] \
  && record true runtime "$actual_runtime" \
  || record false runtime "请求 $runtime，实际 $actual_runtime"

readonly_flag="$(docker inspect --format '{{.HostConfig.ReadonlyRootfs}}' "$name")"
[[ "$readonly_flag" == "true" ]] \
  && record true read-only-rootfs "根文件系统只读" \
  || record false read-only-rootfs "$readonly_flag"

uid="$(docker exec "$name" id -u 2>/dev/null || echo unknown)"
[[ "$uid" == "1000" ]] \
  && record true non-root "uid=$uid" \
  || record false non-root "uid=$uid"

caps="$(docker inspect --format '{{json .HostConfig.CapDrop}}' "$name")"
[[ "$caps" == *"ALL"* ]] \
  && record true cap-drop "CapDrop=$caps" \
  || record false cap-drop "CapDrop=$caps"

if docker inspect --format '{{json .Mounts}}' "$name" | grep -q docker.sock; then
  record false no-docker-sock "容器挂载了 Docker Socket"
else
  record true no-docker-sock "未挂载 Docker Socket"
fi

if docker exec "$name" sh -c 'echo x > /etc/axivow-acceptance' >/dev/null 2>&1; then
  record false read-only-write "只读根文件系统可写"
else
  record true read-only-write "只读根文件系统拒绝写入"
fi

if docker exec "$name" sh -c 'command -v nft >/dev/null 2>&1'; then
  echo "INFO 镜像包含 nft；Worker 仍从宿主 netns 强制规则"
fi

cleanup
trap - EXIT

printf '{"runtime":"%s","image":"%s","failures":%d,"checks":[%s]}\n' \
  "$runtime" "$image" "$failures" "$(IFS=,; echo "${checks[*]}")"
exit "$failures"
