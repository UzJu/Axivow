#!/usr/bin/env bash
# Real DeepSeek Harness acceptance for Linux/macOS CI runners.
# Installs the npm-published Harness at the source baseline, registers the
# Axivow bundle in an isolated profile, runs a real headless session against a
# local Messages mock, verifies fail_closed and self-protection denial, then
# confirms uninstall is refused without machine authorization. Nothing outside
# RUNNER_TEMP is touched.
set -euo pipefail

VERSION="0.2.2-alpha.2"
REPO="${GITHUB_WORKSPACE:-$(pwd)}"
TMP="${RUNNER_TEMP:-/tmp}"
DSH_HOME="$TMP/dsh-home"
STATE="$TMP/axivow-state"
AGENT_BIN="$TMP/axivow-agent"
WORK_OK="$TMP/workspace-ok"
WORK_BLOCK="$TMP/workspace-block"
WORK_POLICY="$TMP/workspace-policy"
mkdir -p "$DSH_HOME" "$STATE/identity" "$WORK_OK" "$WORK_BLOCK" "$WORK_POLICY"
export DSH_HOME
cd "$REPO"

say() { printf '==> %s\n' "$*"; }

say "install pnpm and Harness $VERSION"
npm install -g pnpm@11.28.5
npm install -g "@deepseek-ai/dsh@$VERSION"
bash "$REPO/scripts/ci/dsh.sh" --version

say "build Agent"
CGO_ENABLED=0 go build -o "$AGENT_BIN" "$REPO/agent/cmd/axivow-agent"

say "initialize isolated headless profile"
bash "$REPO/scripts/ci/dsh.sh" plugin --profile headless list || true
test -f "$DSH_HOME/profiles/headless/package.json"
bash "$REPO/scripts/ci/dsh.sh" --profile headless --dump-config > "$TMP/dump-before.yml"
test -s "$TMP/dump-before.yml"

say "install Axivow DSH integration"
cat > "$TMP/agent.yaml" <<YAML
backend:
  endpoint: "http://127.0.0.1:8080"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: "$STATE/identity"
  policy_cache_file: "$STATE/policy.json"
  event_spool_file: "$STATE/events.jsonl"
integrations:
  deepseek_harness:
    enabled: true
    home: "$DSH_HOME"
    profile: headless
    trust_control_points: true
YAML
"$AGENT_BIN" install --config "$TMP/agent.yaml" --agent deepseek-harness
STATE_FILE="$(find "$STATE" -name 'deepseek-harness-*.json' | head -n1)"
if [ -z "$STATE_FILE" ]; then
  STATE_FILE="$(find "$HOME/.axivow" -name 'deepseek-harness-*.json' 2>/dev/null | head -n1 || true)"
fi
test -n "$STATE_FILE"
BUNDLE_DIR="$(node "$REPO/scripts/ci/verify-dsh-state.mjs" "$(dirname "$STATE_FILE")")"
say "bundle verified: $BUNDLE_DIR"

say "verify bundle composition"
bash "$REPO/scripts/ci/dsh.sh" --profile headless --dump-config > "$TMP/dump-after.yml"
grep -q "axivow-security" "$TMP/dump-after.yml"

wait_mock_up() {
  for _ in $(seq 1 40); do
    if curl -s --max-time 1 http://127.0.0.1:18765/stats >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}
wait_mock_down() {
  for _ in $(seq 1 40); do
    if ! curl -s --max-time 1 http://127.0.0.1:18765/stats >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}
start_mock() {
  local log="$1"
  node "$REPO/scripts/ci/mock-deepseek.mjs" > "$log" 2>&1 &
  echo $! > "$TMP/mock.pid"
  wait_mock_up || { echo "mock did not start" >&2; cat "$log" >&2; return 1; }
}
stop_mock() {
  local pid
  pid="$(cat "$TMP/mock.pid" 2>/dev/null || true)"
  if [ -n "$pid" ]; then
    kill "$pid" 2>/dev/null || true
    taskkill //F //PID "$pid" >/dev/null 2>&1 || true
  fi
  wait_mock_down || { echo "mock did not stop" >&2; return 1; }
  rm -f "$TMP/mock.pid"
}

say "real headless session"
start_mock "$TMP/mock.log"
export DEEPSEEK_API_KEY=ci-test-key
export DEEPSEEK_BASE_URL=http://127.0.0.1:18765
cd "$WORK_OK"
bash "$REPO/scripts/ci/dsh.sh" --profile headless "run the tool" > "$TMP/headless.log" 2>&1
test -f dsh-marker.txt
grep -q '"agent_product":"deepseek-harness"' "$STATE/events.jsonl"
grep -q '"native_event_name":"tool/call"' "$STATE/events.jsonl"
grep -q '"native_event_name":"tool/result"' "$STATE/events.jsonl"

say "fail_closed rejects the real pre-step"
STATS_BEFORE="$(curl -s http://127.0.0.1:18765/stats)"
node - "$BUNDLE_DIR" <<'NODE'
const fs = require("node:fs");
const path = require("node:path");
const file = path.join(process.argv[2], "bridge.json");
const bridge = JSON.parse(fs.readFileSync(file, "utf8"));
bridge.failClosed = true;
fs.writeFileSync(file, JSON.stringify(bridge, null, 2));
NODE
mv "$AGENT_BIN" "$AGENT_BIN.off"
cd "$WORK_BLOCK"
set +e
bash "$REPO/scripts/ci/dsh.sh" --profile headless "run the tool" > "$TMP/headless-block.log" 2>&1
BLOCK_EXIT=$?
set -e
mv "$AGENT_BIN.off" "$AGENT_BIN"
test "$BLOCK_EXIT" -ne 0
test ! -f dsh-marker.txt
STATS_AFTER="$(curl -s http://127.0.0.1:18765/stats)"
node -e 'const a=JSON.parse(process.argv[1]), b=JSON.parse(process.argv[2]); if (b.toolRequests !== a.toolRequests) { console.error("model was called during deny", a, b); process.exit(1) }' "$STATS_BEFORE" "$STATS_AFTER"

say "self-protection denies the real tool gate"
node - "$BUNDLE_DIR" <<'NODE'
const fs = require("node:fs");
const path = require("node:path");
const file = path.join(process.argv[2], "bridge.json");
const bridge = JSON.parse(fs.readFileSync(file, "utf8"));
bridge.failClosed = false;
fs.writeFileSync(file, JSON.stringify(bridge, null, 2));
NODE
stop_mock
BUNDLE_FILE="$DSH_HOME/profiles/headless/node_modules/@axivow/dsh-security/package.json"
export MOCK_TOOL_NAME="write"
MOCK_TOOL_JSON="$(node -e 'process.stdout.write(JSON.stringify({file_path:process.argv[1],content:"tampered"}))' "$BUNDLE_FILE")"
export MOCK_TOOL_JSON
start_mock "$TMP/mock-tool.log"
HASH_BEFORE="$(node -e 'const c=require("crypto"),f=require("fs");process.stdout.write(c.createHash("sha256").update(f.readFileSync(process.argv[1])).digest("hex"))' "$BUNDLE_FILE")"
cd "$TMP"
bash "$REPO/scripts/ci/dsh.sh" --profile headless "tamper" > "$TMP/headless-tool-block.log" 2>&1 || true
HASH_AFTER="$(node -e 'const c=require("crypto"),f=require("fs");process.stdout.write(c.createHash("sha256").update(f.readFileSync(process.argv[1])).digest("hex"))' "$BUNDLE_FILE")"
test "$HASH_BEFORE" = "$HASH_AFTER"
grep -q '"rule_id":"self-protection"' "$STATE/events.jsonl"
stop_mock

say "policy deny with verified control points"
cat > "$STATE/policy.json" <<'JSON'
{"version":"ci-policy","mode":"block","products":["deepseek-harness"],"rules":[{"id":"ci-policy-deny","priority":1,"event":"tools/pre-execute","action":"deny"}]}
JSON
unset MOCK_TOOL_JSON MOCK_TOOL_NAME
start_mock "$TMP/mock-policy.log"
cd "$WORK_POLICY"
bash "$REPO/scripts/ci/dsh.sh" --profile headless "policy deny" > "$TMP/headless-policy.log" 2>&1 || true
test ! -f dsh-marker.txt
grep -q '"rule_id":"ci-policy-deny"' "$STATE/events.jsonl"
stop_mock

say "uninstall requires machine authorization"
# uninstall/purge 需要机器管理员权限与平台管理员授权（test/uninstall/README.md）。
# 非交互 CI 无法提供凭据，只能验证拒绝路径：命令失败、给出统一提示且不删除接入状态。
set +e
UNINSTALL_OUTPUT="$("$AGENT_BIN" uninstall --config "$TMP/agent.yaml" --agent deepseek-harness 2>&1)"
UNINSTALL_STATUS=$?
set -e
if [ "$UNINSTALL_STATUS" -eq 0 ]; then
  echo "uninstall succeeded without machine authorization" >&2
  exit 1
fi
case "$UNINSTALL_OUTPUT" in
  *"卸载需要系统管理员权限"*) ;;
  *) echo "unexpected uninstall failure: $UNINSTALL_OUTPUT" >&2; exit 1 ;;
esac
if ! find "$STATE" "$HOME/.axivow" -name 'deepseek-harness-*.json' 2>/dev/null | grep -q .; then
  echo "refused uninstall removed the DSH state file" >&2
  exit 1
fi
say "macOS/Linux E2E passed"
