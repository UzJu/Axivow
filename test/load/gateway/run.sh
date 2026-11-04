#!/usr/bin/env bash
# Axivow Gateway 基准回归入口。
#
# 用法:
#   test/load/gateway/run.sh [baseline.txt]
#
# 行为:
#   1. 运行 ./backend/internal/gateway/... 的全部 benchmark，结果写入 $OUT_DIR/current.txt；
#   2. baseline 不存在时把本次结果保存为基线并退出 0；
#   3. baseline 存在且系统安装了 benchstat 时输出基线/当前对比；未安装时打印安装提示。
#
# 环境变量:
#   OUT_DIR       结果目录（默认 test/load/gateway/out）
#   BENCH_COUNT   每个 benchmark 重复次数（默认 5）
#   BENCHTIME     单个 benchmark 时长（默认 Go 默认 1s；CI 可设 100ms 缩短）
#   PKG           测试包（默认 ./backend/internal/gateway/...，可空格分隔多个）
#
# 说明: 回归阈值取决于 M0b 实测基线与部署环境，脚本只提供可比较的数据；
# 未确认阈值前不在此伪造回归结论，是否劣化由人工对照 benchstat 输出判断。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)
OUT_DIR=${OUT_DIR:-"$ROOT/test/load/gateway/out"}
BENCH_COUNT=${BENCH_COUNT:-5}
PKG=${PKG:-./backend/internal/gateway/...}
BASELINE=${1:-"$OUT_DIR/baseline.txt"}
CURRENT="$OUT_DIR/current.txt"

mkdir -p "$OUT_DIR"
cd "$ROOT"

read -r -a pkgs <<< "$PKG"
bench_args=(-bench . -benchmem -count "$BENCH_COUNT" -run '^$')
if [[ -n "${BENCHTIME:-}" ]]; then
  bench_args+=(-benchtime "$BENCHTIME")
fi

echo "运行基准: go test ${pkgs[*]} ${bench_args[*]}" >&2
# pipefail 保证 go test 失败时脚本返回非零，不会因为 tee 成功而掩盖。
go test "${pkgs[@]}" "${bench_args[@]}" | tee "$CURRENT"

if [[ ! -s "$BASELINE" ]]; then
  cp "$CURRENT" "$BASELINE"
  echo "首次运行：已生成基线 $BASELINE" >&2
  echo "再次运行同一脚本即可与基线对比；基线需来自目标部署环境，并记录主机、CPU 与 Go 版本。" >&2
  exit 0
fi

if command -v benchstat >/dev/null 2>&1; then
  echo "===== benchstat: $(basename "$BASELINE") -> current =====" >&2
  benchstat "$BASELINE" "$CURRENT"
else
  echo "未安装 benchstat，跳过统计对比。" >&2
  echo "安装: go install golang.org/x/perf/cmd/benchstat@latest" >&2
  echo "基线: $BASELINE" >&2
  echo "当前: $CURRENT" >&2
fi
