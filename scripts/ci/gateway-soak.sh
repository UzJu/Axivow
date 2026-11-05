#!/usr/bin/env bash
# Gateway soak: sustained target-rate load, sampling gateway RSS/fd.
# Usage: gateway-soak.sh <url> <api-key> [duration] [rate] [gateway-pid]
set -euo pipefail
URL="${1:?usage: gateway-soak.sh <url> <api-key> [duration] [rate] [gateway-pid]}"
KEY="${2:?api key required}"
DURATION="${3:-1h}"
RATE="${4:-600}"
PID="${5:-}"
OUT="${SOAK_OUT:-/tmp/gateway-soak}"
mkdir -p "$OUT"
WORKDIR="$(cd "$(dirname "$0")/../.." && pwd)"
go build -o "$OUT/loadgen" "$WORKDIR/test/load/gateway/loadgen"
BODY='{"model":"gpt","stream":true,"messages":[{"role":"user","content":"soak 13800138000"}]}'
"$OUT/loadgen" -url "$URL" -rate "$RATE" -duration "$DURATION" -concurrency 300 \
  -host gw.local -auth "Bearer $KEY" -body "$BODY" > "$OUT/result.json" 2>&1 &
LOAD_PID=$!
: > "$OUT/samples.csv"
echo "elapsed_s,rss_kb,fd" >> "$OUT/samples.csv"
start=$(date +%s)
while kill -0 "$LOAD_PID" 2>/dev/null; do
  if [[ -n "$PID" ]] && kill -0 "$PID" 2>/dev/null; then
    rss=$(ps -o rss= -p "$PID" | tr -d ' ')
    fd=$(lsof -p "$PID" 2>/dev/null | wc -l | tr -d ' ')
    echo "$(( $(date +%s) - start )),${rss:-0},${fd:-0}" >> "$OUT/samples.csv"
  fi
  sleep 30
done
wait "$LOAD_PID" || true
echo "--- loadgen result ---"; cat "$OUT/result.json"
if [[ -s "$OUT/samples.csv" ]]; then
  echo "--- rss samples (first/last) ---"; sed -n '1p;2p;$p' "$OUT/samples.csv"
fi
