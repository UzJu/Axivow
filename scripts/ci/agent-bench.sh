#!/usr/bin/env bash
# Agent 基准门禁。
#
# 输出 benchstat 可解析的原始 go test 基准行到 out/agent-bench/current.txt。
# 在固定 runner（self-hosted, linux, x64, axivow-bench）上以 BENCH_COUNT=10、
# BENCHTIME=200ms 运行；无基线时 report-only，有基线时中位数回归 >15% 退出 1。
#
# 环境变量：
#   BENCH_COUNT           每个基准的采样轮数（默认 10）
#   BENCHTIME             单轮基准时长（默认 200ms）
#   BENCH_PKGS            空格分隔的包列表（默认覆盖 W1/W2/W3/W4/W6 基准）
#   OUT_DIR               输出目录（默认 out/agent-bench）
#   BASELINE_FILE         基线文件路径覆盖（默认按 goos-goarch-govern 推导）
#   BENCH_WRITE_BASELINE  为 1 时把当前结果写入基线文件
#   GOMAXPROCS            默认 4，与基线采集一致
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

BENCH_COUNT="${BENCH_COUNT:-10}"
BENCHTIME="${BENCHTIME:-200ms}"
OUT_DIR="${OUT_DIR:-$ROOT/out/agent-bench}"
GOOS_VAL=$(go env GOOS)
GOARCH_VAL=$(go env GOARCH)
GOVERSION_VAL=$(go env GOVERSION)
BASELINE_DIR="$ROOT/test/agent/bench/baseline"
BASELINE_FILE="${BASELINE_FILE:-$BASELINE_DIR/${GOOS_VAL}-${GOARCH_VAL}-${GOVERSION_VAL}.txt}"
BENCH_PKGS="${BENCH_PKGS:-./agent/internal/spool ./agent/internal/runtime ./agent/internal/transport ./agent/internal/helper ./agent/internal/app ./agent/internal/modsbridge ./agent/internal/discovery}"

export GOMAXPROCS="${GOMAXPROCS:-4}"
mkdir -p "$OUT_DIR"

echo "== agent bench =="
echo "go=$GOVERSION_VAL os=$GOOS_VAL arch=$GOARCH_VAL GOMAXPROCS=$GOMAXPROCS count=$BENCH_COUNT benchtime=$BENCHTIME"
echo "packages: $BENCH_PKGS"

# 1 轮 warmup，丢弃结果，避免冷缓存影响中位数。
if ! go test -run '^$' -bench . -benchmem -count 1 -benchtime 100ms $BENCH_PKGS \
	>"$OUT_DIR/warmup.txt" 2>&1; then
	echo "warmup 失败：" >&2
	cat "$OUT_DIR/warmup.txt" >&2
	exit 1
fi

if ! go test -run '^$' -bench . -benchmem -count "$BENCH_COUNT" -benchtime "$BENCHTIME" $BENCH_PKGS \
	>"$OUT_DIR/current.txt" 2>&1; then
	echo "基准运行失败：" >&2
	cat "$OUT_DIR/current.txt" >&2
	exit 1
fi
echo "已写出 $OUT_DIR/current.txt"

if [ "${BENCH_WRITE_BASELINE:-0}" = "1" ]; then
	mkdir -p "$BASELINE_DIR"
	cp "$OUT_DIR/current.txt" "$BASELINE_FILE"
	echo "基线已写入 $BASELINE_FILE"
	echo "人工确认绝对目标（见 docs/operations/agent-verification-runbook.md）后再提交。"
	exit 0
fi

if [ ! -f "$BASELINE_FILE" ]; then
	echo "警告：未找到基线 $BASELINE_FILE，本次为 report-only（不阻断）。" >&2
	echo "在固定 runner 运行 make bench-agent-baseline 生成基线。" >&2
	exit 0
fi

# median file bench unit：返回某个 benchmark 指定单位的采样中位数。
median() {
	local file="$1" bench="$2" unit="$3"
	awk -v b="$bench" -v u="$unit" '
		$1 == b {
			for (i = 2; i < NF; i++) {
				if ($(i + 1) == u) { print $i; break }
			}
		}' "$file" | sort -n | awk '
		{ a[NR] = $1 }
		END {
			if (NR == 0) exit 1
			if (NR % 2 == 1) printf "%.6f\n", a[(NR + 1) / 2]
			else printf "%.6f\n", (a[NR / 2] + a[NR / 2 + 1]) / 2
		}'
}

regressions=0
compared=0
while read -r name; do
	[ -z "$name" ] && continue
	for unit in ns/op B/op allocs/op; do
		base=$(median "$BASELINE_FILE" "$name" "$unit" || true)
		[ -z "$base" ] && continue
		cur=$(median "$OUT_DIR/current.txt" "$name" "$unit" || true)
		[ -z "$cur" ] && continue
		compared=$((compared + 1))
		if ! awk -v n="$name" -v u="$unit" -v b="$base" -v c="$cur" 'BEGIN {
			if (b + 0 == 0) exit 0
			limit = b * 1.15
			if (c > limit) {
				printf "REGRESSION %s %s: baseline=%.2f current=%.2f (+%.1f%%)\n", n, u, b, c, (c - b) / b * 100
				exit 1
			}
			exit 0
		}'; then
			regressions=$((regressions + 1))
		fi
	done
done < <(awk '/^Benchmark/ {print $1}' "$OUT_DIR/current.txt" | sort -u)

if command -v benchstat >/dev/null 2>&1; then
	benchstat "$BASELINE_FILE" "$OUT_DIR/current.txt" | tee "$OUT_DIR/benchstat.txt"
else
	echo "提示：未安装 benchstat；current.txt 已是 benchstat 可解析格式。" >&2
	echo "可运行 go install golang.org/x/perf/cmd/benchstat@latest（不写入 go.mod）。" >&2
fi

if [ "$compared" -eq 0 ]; then
	echo "警告：基线存在但没有可比对的 benchmark（名称或 GOMAXPROCS 不一致），本次 report-only。" >&2
	exit 0
fi

if [ "$regressions" -gt 0 ]; then
	echo "基准回归项：$regressions（阈值 +15%）" >&2
	exit 1
fi

echo "基准门禁通过：无 >15% 回归。"
