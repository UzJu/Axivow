#!/usr/bin/env bash
# Agent 竞态门禁。
#
# 用 -race 跑并发密集的 Agent 包，输出 JSON 到 out/agent-race/race.json。
# 出现 DATA RACE 或任何测试失败时退出非零，并列出失败用例，避免静默通过。
#
# 环境变量：
#   RACE_PKGS     空格分隔的包列表
#   RACE_TIMEOUT  go test -timeout（默认 20m）
#   OUT_DIR       输出目录（默认 out/agent-race）
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$ROOT"

OUT_DIR="${OUT_DIR:-$ROOT/out/agent-race}"
RACE_TIMEOUT="${RACE_TIMEOUT:-20m}"
RACE_PKGS="${RACE_PKGS:-./agent/internal/spool ./agent/internal/transport ./agent/internal/runtime ./agent/internal/app ./agent/internal/helper ./agent/internal/testkit/... ./agent/internal/runtime/observe/...}"

# race detector 需要 cgo；显式禁用时直接给出可诊断错误。
if [ "${CGO_ENABLED:-1}" = "0" ]; then
	echo "错误：-race 需要 cgo，CGO_ENABLED=0 无法运行竞态检测。" >&2
	exit 1
fi
export CGO_ENABLED=1

mkdir -p "$OUT_DIR"
echo "== agent race =="
echo "timeout=$RACE_TIMEOUT CGO_ENABLED=$CGO_ENABLED"
echo "packages: $RACE_PKGS"

set +e
go test -race -count=1 -timeout "$RACE_TIMEOUT" -json $RACE_PKGS 2>&1 | tee "$OUT_DIR/race.json"
status=${PIPESTATUS[0]}
set -e

if grep -q 'DATA RACE' "$OUT_DIR/race.json"; then
	echo "检测到 DATA RACE；完整报告见 $OUT_DIR/race.json" >&2
	status=1
fi

if [ "$status" -ne 0 ]; then
	echo "race 门禁失败（status=$status）。失败用例：" >&2
	# Test 字段只出现在失败事件或运行事件中；列出所有出现的测试名便于定位。
	grep -o '"Test":"[^"]*"' "$OUT_DIR/race.json" | sed 's/.*:"//; s/"$//' | sort -u | head -50 >&2 || true
	exit "$status"
fi

echo "race 门禁通过：$OUT_DIR/race.json"
