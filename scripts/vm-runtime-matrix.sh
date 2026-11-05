#!/usr/bin/env bash
# P5 VM 全产品 adapter 边界矩阵。
#
# 在专用 macOS VM 上构建并运行真实 axivow-agent，用各 adapter / plugin 契约中的
# 真实信封调用 `axivow-agent hook`，检查退出码、stdout 和本地事件 spool。
#
# 安全边界：
#   - 只使用 /tmp/axivow-vm-matrix-* 临时目录；
#   - 不安装 LaunchDaemon，不运行 install/uninstall，不修改真实用户配置；
#   - Hook 进程使用临时 HOME，避免写入 VM 用户目录；
#   -  enroll code 只经 stdin 传给 enroll，不写入配置、报告或命令行日志。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
ENVELOPE_DIR="$REPO_ROOT/test/vm/envelopes"

BACKEND_HTTP=""
BACKEND_GRPC=""
ENROLL_CODE=""
VM_HOST="10.211.55.9"
AGENT_BINARY=""
BASE_CONFIG=""
OUTPUT_DIR="/tmp"
REVERSE_TUNNEL=0
SKIP_DAEMON=0
KEEP_TMP=0

usage() {
  cat <<'EOF'
用法：
  scripts/vm-runtime-matrix.sh \
    --backend-http http://192.168.1.253:8000 \
    --backend-grpc 192.168.1.253:9443 \
    --enroll-code <一次性注册码> \
    [--vm-host 10.211.55.9] \
    [--agent-binary <本机已构建的 darwin/arm64 agent>] \
    [--config <基础 agent.yaml>] \
    [--ssh-reverse-tunnel] \
    [--output-dir /tmp] \
    [--skip-daemon] [--keep]

参数：
  --backend-http URL        Backend HTTP 入口（enrollment/健康检查）。
  --backend-grpc HOST:PORT  Agent gRPC 控制流地址。
  --enroll-code CODE        一次性 enrollment code；通过 stdin 传给 enroll。
  --vm-host HOST            VM SSH 主机，默认 10.211.55.9。
  --agent-binary PATH       可选；缺省在本机构建 darwin/arm64。
  --config PATH             可选；作为基础 YAML 模板，脚本会强制覆盖 backend、
                            state、integrations 的测试值。注释不会保留。
  --ssh-reverse-tunnel      在宿主机启动 ssh -N -R，把 VM 的 127.0.0.1 端口
                            转发到宿主机同端口，并让 Agent 指向 127.0.0.1。
  --output-dir DIR          JSON 报告输出目录，默认 /tmp。
  --skip-daemon             只跑 Hook 矩阵，不启动后台 run 进程（仍会 enroll）。
  --keep                    保留本地 /tmp/axivow-vm-matrix-* 临时目录。

退出码：
  0  全部产品通过
  1  参数/本地执行错误
  2  用法错误（缺少必填参数）
  3  VM 或 Backend 预检失败（会写 unverified 报告）
  4  enroll 失败（会写 unverified 报告）
  5  矩阵中存在失败产品（报告仍会写出）
EOF
}

die() { echo "错误：$*" >&2; exit 1; }
log() { echo "[$(date -u +%H:%M:%SZ)] $*" >&2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --backend-http) BACKEND_HTTP="${2:-}"; shift 2 ;;
    --backend-grpc) BACKEND_GRPC="${2:-}"; shift 2 ;;
    --enroll-code) ENROLL_CODE="${2:-}"; shift 2 ;;
    --vm-host) VM_HOST="${2:-}"; shift 2 ;;
    --agent-binary) AGENT_BINARY="${2:-}"; shift 2 ;;
    --config) BASE_CONFIG="${2:-}"; shift 2 ;;
    --ssh-reverse-tunnel) REVERSE_TUNNEL=1; shift ;;
    --output-dir) OUTPUT_DIR="${2:-}"; shift 2 ;;
    --skip-daemon) SKIP_DAEMON=1; shift ;;
    --keep) KEEP_TMP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
done

if [[ -z "$BACKEND_HTTP" || -z "$BACKEND_GRPC" || -z "$ENROLL_CODE" ]]; then
  usage >&2
  exit 2
fi
if [[ -n "$BASE_CONFIG" && ! -f "$BASE_CONFIG" ]]; then
  die "--config 文件不存在：$BASE_CONFIG"
fi

for bin in go python3 ssh scp curl nc; do
  command -v "$bin" >/dev/null 2>&1 || die "缺少命令：$bin"
done
python3 -c 'import yaml' >/dev/null 2>&1 || die "python3 缺少 PyYAML（pip3 install pyyaml）"

# 解析 HTTP scheme/端口与 gRPC 端口；reverse tunnel 需要把两端映射到同一端口。
read -r HTTP_SCHEME HTTP_PORT < <(python3 - "$BACKEND_HTTP" <<'PY'
import sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1])
if not u.scheme or not u.hostname:
    raise SystemExit("backend-http 不是有效 URL")
port = u.port or (443 if u.scheme == "https" else 80)
print(u.scheme, port)
PY
)
GRPC_PORT="$(python3 - "$BACKEND_GRPC" <<'PY'
import sys
addr = sys.argv[1]
if addr.startswith("["):
    _, _, port = addr.rpartition("]:")
elif ":" in addr:
    _, _, port = addr.rpartition(":")
else:
    raise SystemExit("backend-grpc 必须是 host:port")
if not port.isdigit():
    raise SystemExit("backend-grpc 端口无效")
print(port)
PY
)"

TMP_DIR="$(mktemp -d /tmp/axivow-vm-matrix-XXXXXX)"
REMOTE_DIR="/tmp/axivow-vm-matrix-$(basename "$TMP_DIR")"
REMOTE_HOME="$REMOTE_DIR/home"
TUNNEL_PID=""
DAEMON_PID=""
DAEMON_RUNNING="false"
DAEMON_LOG=""
ENROLL_OUTPUT=""
REPORT_PATH=""
CLEANED=0

SSH_BASE=(ssh -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3)
SCP_BASE=(scp -q -o BatchMode=yes -o ConnectTimeout=10)
ssh_run() { "${SSH_BASE[@]}" "$VM_HOST" "$@"; }
scp_run() { "${SCP_BASE[@]}" "$@"; }

cleanup() {
  local status=$?
  if [[ "$CLEANED" -eq 1 ]]; then
    exit $status
  fi
  CLEANED=1
  set +e
  if [[ -n "$TUNNEL_PID" ]]; then
    kill "$TUNNEL_PID" >/dev/null 2>&1
  fi
  if [[ -n "$REMOTE_DIR" ]]; then
    ssh_run "if [ -f '$REMOTE_DIR/run.pid' ]; then kill \"\$(cat '$REMOTE_DIR/run.pid')\" >/dev/null 2>&1 || true; fi; rm -rf '$REMOTE_DIR'" >/dev/null 2>&1
  fi
  if [[ "$KEEP_TMP" -eq 1 ]]; then
    echo "保留本地临时目录：$TMP_DIR" >&2
  else
    rm -rf "$TMP_DIR"
  fi
  exit $status
}
trap cleanup EXIT INT TERM

report_unverified() {
  local reason="$1"
  mkdir -p "$OUTPUT_DIR"
  REPORT_PATH="$OUTPUT_DIR/axivow-vm-runtime-matrix-$(date -u +%Y%m%dT%H%M%SZ).json"
  python3 - "$REPORT_PATH" "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" "$reason" <<'PY'
import datetime, json, sys
path, vm, http, grpc, reason = sys.argv[1:]
report = {
    "schema": "axivow.vm-runtime-matrix/v1",
    "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "overall_status": "unverified",
    "reason": reason,
    "vm_host": vm,
    "backend_http": http,
    "backend_grpc": grpc,
    "cases": [],
    "summary": {"total": 0, "passed": 0, "failed": 0, "unverified": 0},
}
with open(path, "w", encoding="utf-8") as fh:
    json.dump(report, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
  echo "报告：$REPORT_PATH" >&2
}

log "检查 VM SSH：$VM_HOST"
ssh_run "true" >/dev/null 2>&1 || { report_unverified "vm_ssh_unreachable"; exit 3; }

if [[ "$REVERSE_TUNNEL" -eq 1 ]]; then
  VM_HTTP="$HTTP_SCHEME://127.0.0.1:$HTTP_PORT"
  VM_GRPC="127.0.0.1:$GRPC_PORT"
  log "启动 SSH 反向隧道：VM 127.0.0.1:$HTTP_PORT / $GRPC_PORT -> 宿主机同端口"
  ssh -N -o BatchMode=yes -o ConnectTimeout=10 -o ExitOnForwardFailure=yes \
    -R "$HTTP_PORT:127.0.0.1:$HTTP_PORT" \
    -R "$GRPC_PORT:127.0.0.1:$GRPC_PORT" "$VM_HOST" >/dev/null 2>&1 &
  TUNNEL_PID=$!
  sleep 1
  if ! kill -0 "$TUNNEL_PID" >/dev/null 2>&1; then
    report_unverified "ssh_reverse_tunnel_failed"
    exit 3
  fi
else
  VM_HTTP="$BACKEND_HTTP"
  VM_GRPC="$BACKEND_GRPC"
fi

log "从 VM 预检 Backend：$VM_HTTP 与 $VM_GRPC"
if ! ssh_run "curl -sS --max-time 5 -o /dev/null '$VM_HTTP/healthz'" >/dev/null 2>&1; then
  report_unverified "vm_cannot_reach_backend_http"
  echo "提示：VM 无法访问 $VM_HTTP；若新端口未开放，请加 --ssh-reverse-tunnel。" >&2
  exit 3
fi
GRPC_HOST="${VM_GRPC%:*}"
GRPC_PORT_ONLY="${VM_GRPC##*:}"
if ! ssh_run "nc -z -w 3 '$GRPC_HOST' '$GRPC_PORT_ONLY'" >/dev/null 2>&1; then
  report_unverified "vm_cannot_reach_backend_grpc"
  echo "提示：VM 无法访问 $VM_GRPC；若新端口未开放，请加 --ssh-reverse-tunnel。" >&2
  exit 3
fi

log "准备临时目录与 Agent 二进制"
mkdir -p "$TMP_DIR/cases" "$TMP_DIR/stage/home" "$TMP_DIR/stage/state"
if [[ -n "$AGENT_BINARY" ]]; then
  [[ -f "$AGENT_BINARY" ]] || die "--agent-binary 不存在：$AGENT_BINARY"
  cp "$AGENT_BINARY" "$TMP_DIR/axivow-agent"
  log "使用外部 Agent 二进制：$AGENT_BINARY"
else
  log "构建 darwin/arm64 Agent"
  (cd "$REPO_ROOT" && GOOS=darwin GOARCH=arm64 go build -trimpath -o "$TMP_DIR/axivow-agent" ./agent/cmd/axivow-agent)
fi
chmod +x "$TMP_DIR/axivow-agent"
if command -v file >/dev/null 2>&1 && ! file "$TMP_DIR/axivow-agent" | grep -q 'arm64'; then
  log "警告：Agent 二进制看起来不是 arm64，VM 可能无法执行"
fi

log "生成临时配置（agent.yaml 全 disabled；agent-matrix.yaml 仅打开 gate 产品的运行时开关）"
python3 - "$BASE_CONFIG" "$TMP_DIR/agent.yaml" "$TMP_DIR/agent-matrix.yaml" \
  "$VM_HTTP" "$VM_GRPC" "$REMOTE_DIR/state" "$REMOTE_HOME" <<'PY'
import copy
import os
import sys

import yaml

base, out_agent, out_matrix, http, grpc, state_dir, home = sys.argv[1:]
if base:
    with open(base, encoding="utf-8") as fh:
        cfg = yaml.safe_load(fh) or {}
else:
    cfg = {}
if not isinstance(cfg, dict):
    raise SystemExit("--config 必须是 YAML 映射")

backend = cfg.setdefault("backend", {})
backend["offline"] = False
backend["endpoint"] = http
backend["grpc_addr"] = grpc
if http.startswith("http://"):
    backend["allow_plaintext"] = True
backend.setdefault("grpc_tls", {"enabled": False})

state = cfg.setdefault("state", {})
state.update(
    {
        "identity_dir": os.path.join(state_dir, "identity"),
        "policy_cache_file": os.path.join(state_dir, "policy-cache.json"),
        "event_spool_file": os.path.join(state_dir, "events.jsonl"),
        "spool_max_bytes": 8 << 20,
        "event_file_max_bytes": 8 << 20,
    }
)
state.pop("event_spool_glob", None)

discovery = cfg.setdefault("discovery", {})
discovery["workspace_roots"] = []
discovery["project_scan_depth"] = 0
discovery.setdefault("project_scan_max_dirs", 12000)
discovery.pop("user_homes_glob", None)

integrations = cfg.setdefault("integrations", {})
for key in (
    "cursor",
    "codex",
    "kilocode",
    "qoder",
    "qoder_cn",
    "workbuddy",
    "hermes",
    "cline",
    "deepseek_harness",
):
    integrations.setdefault(key, {})["enabled"] = False
integrations.setdefault("openclaw", {})
integrations["hermes"]["fail_closed"] = False
integrations["cursor"]["fail_closed"] = False
integrations["deepseek_harness"]["home"] = os.path.join(home, ".dsh")
integrations["deepseek_harness"]["profile"] = "web"

matrix = copy.deepcopy(cfg)
# Cursor 与 DeepSeek Harness 的 HookGate 在 enabled=false 时不会进入 handler。
# 矩阵配置只打开这两个“运行时评估开关”，不执行 install；临时 HOME 中预置的
# 集成状态使 gate 能通过，真实用户配置不会被读取或写入。
matrix["integrations"]["cursor"]["enabled"] = True
matrix["integrations"]["deepseek_harness"]["enabled"] = True


def dump(path, value):
    with open(path, "w", encoding="utf-8") as fh:
        yaml.safe_dump(value, fh, allow_unicode=True, sort_keys=False)


dump(out_agent, cfg)
dump(out_matrix, matrix)
PY

log "生成临时 HOME 中的集成状态种子（不安装任何产品，只用于通过 HookGate）"
python3 - "$TMP_DIR/stage/home" "$TMP_DIR/stage/state" "$REMOTE_HOME" <<'PY'
import hashlib
import json
import os
import sys

local_home, local_state, remote_home = sys.argv[1:]
now = "2026-11-05T00:00:00Z"

cursor_dir = os.path.join(local_home, ".axivow")
os.makedirs(cursor_dir, exist_ok=True)
cursor_state = {
    "product": "cursor",
    "adapter_version": "0.1.0",
    "product_version": "3.2.16",
    "scope": "user",
    "enabled": True,
    "fail_closed": False,
    "user_path": "",
    "projects": [],
    "skipped": [],
    "hooks_hash": "",
    "git_tracked": "",
    "installed_at": now,
}
with open(os.path.join(cursor_dir, "cursor-integration.json"), "w", encoding="utf-8") as fh:
    json.dump(cursor_state, fh, indent=2)
    fh.write("\n")

harness_home = os.path.join(remote_home, ".dsh")
local_harness_home = os.path.join(local_home, ".dsh")
profile = "web"
profile_dir = os.path.join(harness_home, "profiles", profile)
bundle_dir = os.path.join(profile_dir, "node_modules", "@axivow", "dsh-security")
local_profile_dir = os.path.join(local_harness_home, "profiles", profile)
local_bundle_dir = os.path.join(local_profile_dir, "node_modules", "@axivow", "dsh-security")
os.makedirs(local_bundle_dir, exist_ok=True)
with open(os.path.join(local_profile_dir, "package.json"), "w", encoding="utf-8") as fh:
    json.dump({"name": profile, "dsh": {"profile": {"bundles": ["@axivow/dsh-security"]}}}, fh)
    fh.write("\n")
with open(os.path.join(local_bundle_dir, "package.json"), "w", encoding="utf-8") as fh:
    json.dump({"name": "@axivow/dsh-security", "version": "0.2.0"}, fh)
    fh.write("\n")
for name in ("index.js", "session.js"):
    with open(os.path.join(local_bundle_dir, name), "w", encoding="utf-8") as fh:
        fh.write("export {};\n")
with open(os.path.join(local_bundle_dir, "bridge.json"), "w", encoding="utf-8") as fh:
    json.dump({"bundleName": "@axivow/dsh-security", "profile": profile}, fh)
    fh.write("\n")

digest = hashlib.sha256(
    ("deepseek-harness\x00" + harness_home + "\x00" + profile).encode("utf-8")
).hexdigest()[:12]
state = {
    "product": "deepseek-harness",
    "adapter_version": "0.1.0",
    "bundle_name": "@axivow/dsh-security",
    "bundle_version": "0.2.0",
    "bundle_dir": bundle_dir,
    "harness_home": harness_home,
    "profile": profile,
    "profile_dir": profile_dir,
    "mode": "bundle",
    "installed_at": now,
}
os.makedirs(local_state, exist_ok=True)
with open(os.path.join(local_state, "deepseek-harness-" + digest + ".json"), "w", encoding="utf-8") as fh:
    json.dump(state, fh, indent=2)
    fh.write("\n")
PY

log "复制二进制、配置、信封与状态到 VM"
ssh_run "mkdir -p '$REMOTE_DIR/envelopes' '$REMOTE_DIR/out' '$REMOTE_DIR/state' '$REMOTE_HOME'"
scp_run "$TMP_DIR/axivow-agent" "$TMP_DIR/agent.yaml" "$TMP_DIR/agent-matrix.yaml" "$VM_HOST:$REMOTE_DIR/"
scp_run "$ENVELOPE_DIR"/*.json "$VM_HOST:$REMOTE_DIR/envelopes/"
scp_run -r "$TMP_DIR/stage/home/." "$VM_HOST:$REMOTE_HOME/"
scp_run -r "$TMP_DIR/stage/state/." "$VM_HOST:$REMOTE_DIR/state/"
ssh_run "chmod +x '$REMOTE_DIR/axivow-agent'"

log "执行 enroll（code 仅经 stdin）"
if ! ENROLL_OUTPUT="$(printf '%s' "$ENROLL_CODE" | ssh_run "cd '$REMOTE_DIR' && env HOME='$REMOTE_HOME' ./axivow-agent enroll --config agent.yaml" 2>&1)"; then
  report_unverified "enroll_failed"
  echo "enroll 失败：$ENROLL_OUTPUT" >&2
  exit 4
fi
log "enroll 完成：$ENROLL_OUTPUT"

if [[ "$SKIP_DAEMON" -eq 0 ]]; then
  log "启动临时 run 进程"
  ssh_run "cd '$REMOTE_DIR' && ( nohup env HOME='$REMOTE_HOME' ./axivow-agent run --config agent.yaml > run.log 2>&1 < /dev/null & echo \$! > run.pid )"
  sleep 2
  DAEMON_PID="$(ssh_run "cat '$REMOTE_DIR/run.pid'" 2>/dev/null || true)"
  if [[ -n "$DAEMON_PID" ]] && ssh_run "kill -0 '$DAEMON_PID'" >/dev/null 2>&1; then
    DAEMON_RUNNING="true"
  fi
  DAEMON_LOG="$(ssh_run "tail -n 20 '$REMOTE_DIR/run.log'" 2>/dev/null || true)"
  log "run 进程 running=$DAEMON_RUNNING pid=${DAEMON_PID:-none}"
else
  log "按 --skip-daemon 跳过 run 进程"
fi

# product|event|envelope|expected_native_event|expected_session_id|mode|config
CASES=(
  "claude-code|PreToolUse|claude-code.pre-tool-use.json|PreToolUse|hxvm-20261105-claude-001|observed|agent.yaml"
  "codex|PreToolUse|codex.pre-tool-use.json|PreToolUse|hxvm-20261105-codex-001|observed|agent.yaml"
  "cursor|preToolUse|cursor.pre-tool-use.json|preToolUse|hxvm-20261105-cursor-001|observed|agent-matrix.yaml"
  "qoder|PreToolUse|qoder.pre-tool-use.json|PreToolUse|hxvm-20261105-qoder-001|observed|agent.yaml"
  "qoder-cn|PreToolUse|qoder-cn.pre-tool-use.json|PreToolUse|hxvm-20261105-qoder-cn-001|observed|agent.yaml"
  "workbuddy|PreToolUse|workbuddy.pre-tool-use.json|PreToolUse|hxvm-20261105-workbuddy-001|observed|agent.yaml"
  "hermes|pre_tool_call|hermes.pre-tool-call.json|pre_tool_call|hxvm-20261105-hermes-001|observed|agent.yaml"
  "kilocode|tool.execute.before|kilocode.tool-execute-before.json|tool.execute.before|hxvm-20261105-kilo-001|observed|agent.yaml"
  "cline|PreToolUse|cline.pre-tool-use.json|PreToolUse|hxvm-20261105-cline-001|observed|agent.yaml"
  "openclaw|before_tool_call|openclaw.before-tool-call.json|before_tool_call|hxvm-20261105-openclaw-001|observed|agent.yaml"
  "deepseek-harness|tools/pre-execute|deepseek-harness.tools-pre-execute.json|tools/pre-execute|hxvm-20261105-dsh-001|observed|agent-matrix.yaml"
)
printf '%s\n' "${CASES[@]}" > "$TMP_DIR/cases/cases.txt"

log "执行 ${#CASES[@]} 个产品 Hook 用例"
for row in "${CASES[@]}"; do
  IFS='|' read -r product event envelope expected_native expected_session mode config_name <<< "$row"
  case_id="$product"
  case_dir="$TMP_DIR/cases/$case_id"
  mkdir -p "$case_dir"
  cp "$ENVELOPE_DIR/$envelope" "$case_dir/envelope.json"
  log "  - $product ($event, $config_name)"
  remote_cmd="cd '$REMOTE_DIR' && env HOME='$REMOTE_HOME' ./axivow-agent hook --agent '$product' --event '$event' --config '$config_name' --no-helper < 'envelopes/$envelope' > 'out/$case_id.stdout' 2> 'out/$case_id.stderr'; printf '%s' \$? > 'out/$case_id.exit'"
  set +e
  ssh_run "$remote_cmd"
  ssh_status=$?
  set -e
  if [[ "$ssh_status" -ne 0 ]]; then
    printf '%s\n' "ssh-exec-failed" > "$case_dir/exit"
    : > "$case_dir/stdout"
    printf 'ssh 执行失败（%s）\n' "$ssh_status" > "$case_dir/stderr"
    continue
  fi
  set +e
  scp_run "$VM_HOST:$REMOTE_DIR/out/$case_id.stdout" "$case_dir/stdout" >/dev/null 2>&1
  scp_run "$VM_HOST:$REMOTE_DIR/out/$case_id.stderr" "$case_dir/stderr" >/dev/null 2>&1
  scp_run "$VM_HOST:$REMOTE_DIR/out/$case_id.exit" "$case_dir/exit" >/dev/null 2>&1
  set -e
done

log "取回事件 spool"
set +e
scp_run "$VM_HOST:$REMOTE_DIR/state/events.jsonl" "$TMP_DIR/cases/events.jsonl" >/dev/null 2>&1
scp_status=$?
set -e
if [[ "$scp_status" -ne 0 ]]; then
  : > "$TMP_DIR/cases/events.jsonl"
fi

python3 - "$TMP_DIR/meta.json" "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" \
  "$VM_HTTP" "$VM_GRPC" "$REVERSE_TUNNEL" "$ENROLL_OUTPUT" "$DAEMON_RUNNING" \
  "$DAEMON_PID" "$DAEMON_LOG" "$REMOTE_DIR" "$REMOTE_HOME" "$SKIP_DAEMON" <<'PY'
import json
import sys

(
    path,
    vm_host,
    backend_http,
    backend_grpc,
    vm_http,
    vm_grpc,
    reverse,
    enroll_output,
    daemon_running,
    daemon_pid,
    daemon_log,
    remote_dir,
    remote_home,
    skip_daemon,
) = sys.argv[1:]
meta = {
    "vm_host": vm_host,
    "backend_http": backend_http,
    "backend_grpc": backend_grpc,
    "vm_backend_http": vm_http,
    "vm_backend_grpc": vm_grpc,
    "reverse_tunnel": reverse == "1",
    "enroll_output": enroll_output,
    "daemon": {
        "started": bool(daemon_pid),
        "running_at_check": daemon_running == "true",
        "pid": daemon_pid,
        "log_tail": daemon_log,
    },
    "remote_dir": remote_dir,
    "remote_home": remote_home,
    "daemon_skipped": skip_daemon == "1",
}
with open(path, "w", encoding="utf-8") as fh:
    json.dump(meta, fh, ensure_ascii=False)
PY

mkdir -p "$OUTPUT_DIR"
REPORT_PATH="$OUTPUT_DIR/axivow-vm-runtime-matrix-$(date -u +%Y%m%dT%H%M%SZ).json"
log "生成报告：$REPORT_PATH"

python3 - "$TMP_DIR/cases" "$TMP_DIR/cases/events.jsonl" "$TMP_DIR/cases/cases.txt" \
  "$TMP_DIR/meta.json" "$REPORT_PATH" "$ENVELOPE_DIR" <<'PY'
import datetime
import hashlib
import json
import os
import sys

cases_dir, spool_path, manifest_path, meta_path, report_path, envelope_dir = sys.argv[1:]


def read_text(path, default=""):
    try:
        with open(path, encoding="utf-8", errors="replace") as fh:
            return fh.read()
    except OSError:
        return default


with open(meta_path, encoding="utf-8") as fh:
    meta = json.load(fh)

records = []
if os.path.exists(spool_path):
    with open(spool_path, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            try:
                records.append(json.loads(line))
            except json.JSONDecodeError:
                continue

cases = []
passed = failed = unverified = 0
for raw in read_text(manifest_path).splitlines():
    if not raw.strip():
        continue
    product, event, envelope_file, expected_native, expected_session, mode, config_name = raw.split("|")
    case_dir = os.path.join(cases_dir, product)
    exit_text = read_text(os.path.join(case_dir, "exit"), "missing").strip()
    stdout = read_text(os.path.join(case_dir, "stdout"))
    stderr = read_text(os.path.join(case_dir, "stderr"))
    envelope_path = os.path.join(envelope_dir, envelope_file)
    envelope_body = None
    envelope_sha = ""
    try:
        with open(envelope_path, "rb") as fh:
            envelope_bytes = fh.read()
        envelope_sha = hashlib.sha256(envelope_bytes).hexdigest()
        envelope_body = json.loads(envelope_bytes.decode("utf-8"))
    except (OSError, ValueError):
        pass

    reasons = []
    status = "passed"
    exit_code = None
    if exit_text == "ssh-exec-failed":
        status = "unverified"
        reasons.append("SSH 执行失败，未取得 Hook 退出码")
    elif exit_text in ("missing", ""):
        status = "unverified"
        reasons.append("未取得 Hook 退出码文件")
    else:
        try:
            exit_code = int(exit_text)
        except ValueError:
            status = "unverified"
            reasons.append("Hook 退出码文件无法解析")

    stdout_valid = True
    if stdout.strip():
        try:
            json.loads(stdout)
        except json.JSONDecodeError:
            stdout_valid = False
    forbidden = [token for token in ("501", "未知产品", "未知事件", "event_name_missing") if token in (stdout + "\n" + stderr)]

    matched = []
    for rec in records:
        if rec.get("agent_product") != product:
            continue
        if mode == "disabled_gap":
            fields = rec.get("fields") or {}
            if rec.get("native_event_name") == "AxivowCoverageGap" and fields.get("native_event") == expected_native:
                matched.append(rec)
        else:
            if rec.get("native_event_name") == expected_native and rec.get("session_id") == expected_session:
                matched.append(rec)

    if status == "passed":
        if exit_code != 0:
            status = "failed"
            reasons.append("exit_code=%s（期望 0）" % exit_code)
        if not stdout_valid:
            status = "failed"
            reasons.append("stdout 不是空也不是合法 JSON")
        if forbidden:
            status = "failed"
            reasons.append("出现禁止标记：" + ", ".join(forbidden))
        if not matched:
            status = "failed"
            reasons.append("spool 中没有匹配的观测事件（product=%s native=%s session=%s）" % (product, expected_native, expected_session))

    if status == "passed":
        passed += 1
    elif status == "failed":
        failed += 1
    else:
        unverified += 1

    def trim_record(rec):
        out = dict(rec)
        raw = out.get("raw")
        if raw is not None:
            text = json.dumps(raw, ensure_ascii=False)
            if len(text) > 2000:
                out["raw"] = text[:2000] + "…(truncated)"
        fields = out.get("fields")
        if isinstance(fields, dict):
            out["field_keys"] = sorted(fields.keys())
        return out

    cases.append(
        {
            "product": product,
            "mode": mode,
            "config": config_name,
            "command": "cd <remote_dir> && env HOME=<remote_home> ./axivow-agent hook --agent %s --event %s --config %s --no-helper < envelopes/%s"
            % (product, event, config_name, envelope_file),
            "envelope": {
                "file": envelope_file,
                "sha256": envelope_sha,
                "body": envelope_body,
            },
            "exit_code": exit_code,
            "stdout": stdout[:8000],
            "stderr": stderr[:8000],
            "assertions": {
                "exit_code_zero": exit_code == 0,
                "stdout_empty_or_json": stdout_valid,
                "forbidden_tokens": forbidden,
                "spool_matched": bool(matched),
                "expected_native_event": expected_native,
                "expected_session_id": expected_session,
            },
            "spool_records": [trim_record(rec) for rec in matched],
            "status": status,
            "reason": "; ".join(reasons) if reasons else "",
        }
    )

if failed:
    overall = "failed"
elif unverified:
    overall = "unverified"
elif not meta.get("daemon_skipped") and not meta.get("daemon", {}).get("running_at_check"):
    overall = "partial"
else:
    overall = "passed"

report = {
    "schema": "axivow.vm-runtime-matrix/v1",
    "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "overall_status": overall,
    "scope": "adapter boundary envelopes; not real AI-client end-to-end",
    "configuration": {
        "daemon_config": "agent.yaml: integrations.*.enabled=false",
        "hook_configs": "agent.yaml for 9 products with all integrations disabled; agent-matrix.yaml only for cursor and deepseek-harness, whose HookGate requires enabled=true to reach the handler; install is never invoked",
        "seeded_temp_state": [
            "<remote_home>/.axivow/cursor-integration.json",
            "<remote_dir>/state/deepseek-harness-*.json",
            "<remote_home>/.dsh/profiles/web/node_modules/@axivow/dsh-security/",
        ],
        "helper": "--no-helper (process-local adapter handler)",
    },
    "meta": meta,
    "cases": cases,
    "summary": {
        "total": len(cases),
        "passed": passed,
        "failed": failed,
        "unverified": unverified,
    },
}
with open(report_path, "w", encoding="utf-8") as fh:
    json.dump(report, fh, ensure_ascii=False, indent=2)
    fh.write("\n")

print(json.dumps(report["summary"], ensure_ascii=False))
PY

echo "报告：$REPORT_PATH"
python3 - "$REPORT_PATH" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as fh:
    report = json.load(fh)
if report["overall_status"] in ("failed", "unverified", "partial"):
    for case in report["cases"]:
        if case["status"] != "passed":
            print("  %s: %s %s" % (case["product"], case["status"], case["reason"]))
    raise SystemExit(5)
PY
