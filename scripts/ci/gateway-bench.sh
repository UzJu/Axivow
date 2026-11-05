#!/usr/bin/env bash
# CI 入口：包装 test/load/gateway/run.sh。
# 环境变量与参数用法见 run.sh；CI 可设置 BENCHTIME=100ms 缩短单次运行，
# 并通过 OUT_DIR 把 baseline/current 输出到工作区制品目录。
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
exec bash "$ROOT/test/load/gateway/run.sh" "$@"
