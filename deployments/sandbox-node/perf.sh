#!/usr/bin/env bash
# Sandbox 节点性能基线：串行测量创建、执行、销毁耗时，输出 count/min/p50/p95/max（毫秒）。
# 用法: perf.sh --runtime runc --image registry.example/eval@sha256:<64hex> --iterations 20
set -euo pipefail

runtime="runc"
image=""
iterations=20
prefix="axivow-perf-$RANDOM"

usage() {
  sed -n '2,4p' "$0"
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --runtime) runtime="${2:-}"; shift 2 ;;
    --image) image="${2:-}"; shift 2 ;;
    --iterations) iterations="${2:-}"; shift 2 ;;
    -h|--help) usage ;;
    *) echo "未知参数: $1" >&2; usage ;;
  esac
done

[[ -n "$image" && "$iterations" -ge 1 ]] || usage
command -v docker >/dev/null || { echo "缺少 docker" >&2; exit 2; }

now_ms() { echo $(( $(date +%s%N) / 1000000 )); }
times=()

for i in $(seq 1 "$iterations"); do
  name="$prefix-$i"
  start="$(now_ms)"
  docker run -d --name "$name" --runtime="$runtime" --read-only --user=1000:1000 \
    --cap-drop=ALL --security-opt=no-new-privileges --network=none \
    --pids-limit=128 --memory=512m --cpus=1 \
    --tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777 \
    "$image" sleep 300 >/dev/null
  created="$(now_ms)"
  docker exec "$name" sh -c 'echo ok >/workspace/probe' >/dev/null
  executed="$(now_ms)"
  docker rm -f "$name" >/dev/null
  destroyed="$(now_ms)"
  times+=("$((created - start))" "$((executed - created))" "$((destroyed - executed))")
  echo "iteration=$i create_ms=$((created - start)) exec_ms=$((executed - created)) destroy_ms=$((destroyed - executed))"
done

printf '%s\n' "${times[@]}" | sort -n | awk '
  { v[NR]=$1; sum+=$1 }
  END {
    if (NR==0) exit 1
    p50=v[int((NR+1)*0.5)]; p95=v[int((NR+1)*0.95)]; if (p95=="") p95=v[NR]
    printf "count=%d min=%d p50=%d p95=%d max=%d\n", NR, v[1], p50, p95, v[NR]
  }'

echo "runtime=$runtime image=$image iterations=$iterations"
