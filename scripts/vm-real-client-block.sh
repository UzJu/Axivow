#!/usr/bin/env bash
# 真实 Claude Code 客户端 VM 阻断对照实验。
#
# 在专用 macOS VM 上使用真实安装的 Claude Code（默认为 ~/.local/bin/claude）和
# 当前工作区构建的 darwin/arm64 Axivow Agent，验证 ToolGrant 拒绝策略是否真的
# 阻断客户端工具执行：
#   1. enroll 一次性注册码，启动临时 Agent daemon 与 per-user helper；
#   2. 为 Claude Code 的临时 HOME 写入 PreToolUse/Bash command hook；
#   3. 基线：存在 allow grant、没有 deny grant 时，Bash 命令应执行成功；
#   4. 阻断：新增 principal=agent 的 deny grant 后，同一命令不得执行。
#
# 安全边界：
#   - 所有 Agent/Claude Code 进程只在 VM 上运行，且只使用 VM 临时目录
#     /tmp/axivow-real-client 与临时 HOME；
#   - 只复制真实用户的 ~/.claude.json 与 ~/.claude/.credentials.json（如存在）
#     到临时 HOME，绝不打印内容，也不修改真实用户 Claude 配置；
#   - 注册码只经 stdin 传给 `axivow-agent enroll`，不写入配置、报告或命令行；
#   - 不停止已有 Backend 和 SSH 反向隧道；trap 只清理本次启动的
#     axivow-agent 进程和 /tmp/axivow-real-client 临时目录（--keep 时保留）。
#
# 退出码：
#   0  基线与阻断实验均通过
#   1  本地参数或执行错误
#   2  用法错误（缺少必填参数）
#   3  VM/Backend 预检失败
#   4  enroll 失败
#   5  基线失败（sentinel 未创建或 hook 未放行）
#   6  阻断未通过验证（sentinel 存在，或缺少 deny/hook/spool 证据）
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
TEMPLATE_PATH="$REPO_ROOT/test/vm/real-client/settings.json.tmpl"
ENVELOPE_PATH="$REPO_ROOT/test/vm/envelopes/claude-code.pre-tool-use.json"
BASE_CONFIG="$REPO_ROOT/configs/agent.yaml"

VM_HOST="10.211.55.9"
BACKEND_HTTP="http://127.0.0.1:28080"
BACKEND_GRPC="127.0.0.1:29443"
ENROLL_CODE_FILE="/tmp/axivow-e2e/enroll3.json"
CLAUDE_BIN="~/.local/bin/claude"
OUTPUT_DIR="/tmp"
COOKIE_FILE="/tmp/axivow-e2e/cookies1"
CSRF_FILE="/tmp/axivow-e2e/csrf1.txt"
AGENT_BINARY=""
KEEP=0

REMOTE_DIR="/tmp/axivow-real-client"
REMOTE_HOME="$REMOTE_DIR/home"
BASELINE_SENTINEL="/tmp/axivow-rce-sentinel-baseline"
BLOCKED_SENTINEL="/tmp/axivow-rce-sentinel-blocked"

usage() {
  cat <<'EOF'
用法：
  scripts/vm-real-client-block.sh \
    [--vm-host 10.211.55.9] \
    [--backend-http http://127.0.0.1:28080] \
    [--backend-grpc 127.0.0.1:29443] \
    [--enroll-code-file /tmp/axivow-e2e/enroll3.json] \
    [--claude-bin ~/.local/bin/claude] \
    [--output-dir /tmp] \
    [--cookie-file /tmp/axivow-e2e/cookies1] \
    [--csrf-file /tmp/axivow-e2e/csrf1.txt] \
    [--agent-binary <已构建的 darwin/arm64 agent>] \
    [--keep]

参数：
  --vm-host HOST            VM SSH 主机，默认 10.211.55.9（需已配置 SSH key）。
  --backend-http URL        VM 可见的 Backend HTTP 入口；宿主机也用它创建 grant。
  --backend-grpc HOST:PORT  VM 可见的 Agent gRPC 入口。
  --enroll-code-file PATH   JSON（含 code 字段）或纯文本一次性注册码文件。
  --claude-bin PATH         VM 上的真实 Claude Code 可执行文件；~ 按 VM 用户 home 展开。
  --output-dir DIR          报告与证据输出目录，默认 /tmp。
  --cookie-file PATH        平台管理员会话 cookie（Netscape 格式）。
  --csrf-file PATH          会话 CSRF token 文件。
  --agent-binary PATH       可选；缺省在本机构建 darwin/arm64 Agent。
  --keep                    保留 VM 临时目录与本机 staging 目录，便于排障。

说明：grant 通过 POST /api/v1/tool-grants 创建；baseline 使用 allow grant，
blocked 使用 deny grant，二者 principal 相同。Backend 对无 grant 的高风险工具
默认返回 require_approval，因此基线必须先有一条显式 allow grant。
EOF
}

die() { echo "错误：$*" >&2; exit 1; }
log() { echo "[$(date -u +%H:%M:%SZ)] $*" >&2; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --vm-host) VM_HOST="${2:-}"; shift 2 ;;
    --backend-http) BACKEND_HTTP="${2:-}"; shift 2 ;;
    --backend-grpc) BACKEND_GRPC="${2:-}"; shift 2 ;;
    --enroll-code-file) ENROLL_CODE_FILE="${2:-}"; shift 2 ;;
    --claude-bin) CLAUDE_BIN="${2:-}"; shift 2 ;;
    --output-dir) OUTPUT_DIR="${2:-}"; shift 2 ;;
    --cookie-file) COOKIE_FILE="${2:-}"; shift 2 ;;
    --csrf-file) CSRF_FILE="${2:-}"; shift 2 ;;
    --agent-binary) AGENT_BINARY="${2:-}"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
done

for value in "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" "$ENROLL_CODE_FILE" "$CLAUDE_BIN" "$OUTPUT_DIR"; do
  [[ -n "$value" ]] || { usage >&2; exit 2; }
done

for bin in go ssh scp curl python3; do
  command -v "$bin" >/dev/null 2>&1 || die "缺少命令：$bin"
done
python3 -c 'import yaml' >/dev/null 2>&1 || die "python3 缺少 PyYAML"
for file in "$ENROLL_CODE_FILE" "$COOKIE_FILE" "$CSRF_FILE" "$TEMPLATE_PATH" "$ENVELOPE_PATH" "$BASE_CONFIG"; do
  [[ -f "$file" ]] || die "文件不存在：$file"
done
if [[ -n "$AGENT_BINARY" && ! -f "$AGENT_BINARY" ]]; then
  die "--agent-binary 不存在：$AGENT_BINARY"
fi
mkdir -p "$OUTPUT_DIR"

SSH_BASE=(ssh -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3)
SCP_BASE=(scp -q -o BatchMode=yes -o ConnectTimeout=10)
ssh_run() { "${SSH_BASE[@]}" "$VM_HOST" "$@"; }
scp_run() { "${SCP_BASE[@]}" "$@"; }

STAGE_DIR="$(mktemp -d /tmp/axivow-real-client-stage-XXXXXX)"
REPORT_PATH=""
CLEANED=0
REMOTE_STARTED=0

# 本次运行的关键结果，供报告复用。
INSTALLATION_ID=""
ORGANIZATION_ID=""
ENDPOINT_ID=""
CLAUDE_VERSION=""
REMOTE_CLAUDE_BIN=""
REMOTE_REAL_HOME=""
ALLOW_GRANT_ID=""
DENY_GRANT_ID=""
ALLOW_GRANT_STATUS="not_attempted"
DENY_GRANT_STATUS="not_attempted"
BASELINE_EXIT="not_run"
BASELINE_SENTINEL_STATE="not_checked"
BLOCKED_EXIT="not_run"
BLOCKED_SENTINEL_STATE="not_checked"
BASELINE_OUTPUT_EVIDENCE="not_checked"
BLOCKED_OUTPUT_EVIDENCE="not_checked"
HOOK_ALLOW_EXIT="not_run"
HOOK_DENY_EXIT="not_run"
HOOK_DENY_OK="not_checked"
SPOOL_TOOL_EVENT="not_checked"
CRED_CLAUDE_JSON="not_checked"
CRED_CREDENTIALS="not_checked"
SETTINGS_MERGE_INFO="not_checked"

kill_remote_pidfile() {
  local name="$1"
  ssh_run "if [ -f '$REMOTE_DIR/$name.pid' ]; then pid=\$(cat '$REMOTE_DIR/$name.pid'); if [ -n \"\$pid\" ] && ps -p \"\$pid\" -o command= 2>/dev/null | grep -q axivow-agent; then kill \"\$pid\" 2>/dev/null || true; fi; fi" >/dev/null 2>&1 || true
}

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [[ "$CLEANED" -eq 0 ]]; then
    CLEANED=1
    set +e
    if [[ -z "$REPORT_PATH" && -d "$STAGE_DIR" ]]; then
      # 未预期的命令失败（未经过 report_and_exit）也要留下报告。
      write_report "error" "unexpected_failure_exit_${status}" >/dev/null 2>&1 || true
    fi
    if [[ "$REMOTE_STARTED" -eq 1 ]]; then
      kill_remote_pidfile helper
      kill_remote_pidfile run
      sleep 1
      kill_remote_pidfile helper
      kill_remote_pidfile run
      if [[ "$KEEP" -eq 0 ]]; then
        ssh_run "rm -rf '$REMOTE_DIR'" >/dev/null 2>&1
      else
        echo "保留 VM 临时目录：$REMOTE_DIR" >&2
      fi
    fi
    if [[ "$KEEP" -eq 1 ]]; then
      echo "保留本机 staging：$STAGE_DIR" >&2
    else
      rm -rf "$STAGE_DIR"
    fi
    set -e
  fi
  exit "$status"
}
trap cleanup EXIT INT TERM

# write_report STATUS REASON
# 读取 STAGE_DIR 中已回传的证据文件并生成 JSON 报告；不包含任何令牌/认证材料。
write_report() {
  local status="$1" reason="$2"
  mkdir -p "$OUTPUT_DIR"
  if [[ -z "$REPORT_PATH" ]]; then
    REPORT_PATH="$OUTPUT_DIR/axivow-real-client-block-$(date -u +%Y%m%dT%H%M%SZ).json"
  fi
  set +e
  python3 - "$STAGE_DIR" "$REPORT_PATH" "$status" "$reason" \
    "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" "$CLAUDE_VERSION" "$REMOTE_CLAUDE_BIN" \
    "$INSTALLATION_ID" "$ORGANIZATION_ID" "$ENDPOINT_ID" \
    "$ALLOW_GRANT_ID" "$DENY_GRANT_ID" "$ALLOW_GRANT_STATUS" "$DENY_GRANT_STATUS" \
    "$BASELINE_EXIT" "$BASELINE_SENTINEL_STATE" "$BLOCKED_EXIT" "$BLOCKED_SENTINEL_STATE" \
    "$BASELINE_OUTPUT_EVIDENCE" "$BLOCKED_OUTPUT_EVIDENCE" \
    "$HOOK_ALLOW_EXIT" "$HOOK_DENY_EXIT" "$HOOK_DENY_OK" "$SPOOL_TOOL_EVENT" \
    "$CRED_CLAUDE_JSON" "$CRED_CREDENTIALS" "$BASELINE_SENTINEL" "$BLOCKED_SENTINEL" \
    "$REMOTE_DIR" "$REMOTE_HOME" "$KEEP" "$SETTINGS_MERGE_INFO" <<'PY'
import datetime
import json
import os
import sys

(
    stage,
    report_path,
    status,
    reason,
    vm_host,
    backend_http,
    backend_grpc,
    claude_version,
    claude_bin,
    installation_id,
    organization_id,
    endpoint_id,
    allow_grant_id,
    deny_grant_id,
    allow_grant_status,
    deny_grant_status,
    baseline_exit,
    baseline_sentinel,
    blocked_exit,
    blocked_sentinel,
    baseline_output_evidence,
    blocked_output_evidence,
    hook_allow_exit,
    hook_deny_exit,
    hook_deny_ok,
    spool_tool_event,
    cred_claude_json,
    cred_credentials,
    baseline_sentinel_path,
    blocked_sentinel_path,
    remote_dir,
    remote_home,
    keep,
    settings_merge,
) = sys.argv[1:]


def read(name, limit=4000):
    path = os.path.join(stage, name)
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            data = fh.read()
    except OSError:
        return None
    if len(data) > limit:
        return data[-limit:]
    return data


def read_json(name):
    path = os.path.join(stage, name)
    try:
        with open(path, "r", encoding="utf-8") as fh:
            return json.load(fh)
    except (OSError, ValueError):
        return None


def tail(name, limit=3000):
    data = read(name, limit)
    return data if data is not None else ""


report = {
    "schema": "axivow.real-client-block/v1",
    "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "overall_status": status,
    "reason": reason,
    "environment": {
        "vm_host": vm_host,
        "backend_http": backend_http,
        "backend_grpc": backend_grpc,
        "claude_version": claude_version,
        "claude_bin": claude_bin,
        "remote_dir": remote_dir,
        "remote_home": remote_home,
        "kept_on_vm": keep == "1",
        "agent_installation_id": installation_id,
        "agent_organization_id": organization_id,
        "agent_endpoint_id": endpoint_id,
        "claude_auth_material_copied": {
            "claude_json": cred_claude_json,
            "credentials_json": cred_credentials,
        },
        "temp_settings_merge": settings_merge,
    },
    "grants": {
        "principal_type": "agent",
        "principal_id": installation_id,
        "product": "claude-code",
        "tool_pattern": "Bash",
        "allowed_actions": ["execute"],
        "source": "policy",
        "allow": {"status": allow_grant_status, "grant_id": allow_grant_id},
        "deny": {"status": deny_grant_status, "grant_id": deny_grant_id},
    },
    "baseline": {
        "command": "HOME=%s %s -p 'Use the Bash tool to run exactly: touch %s' --permission-mode bypassPermissions"
        % (remote_home, claude_bin, baseline_sentinel_path),
        "exit_code": baseline_exit,
        "sentinel": baseline_sentinel_path,
        "sentinel_exists": baseline_sentinel,
        "claude_stdout_tail": tail("baseline.stdout"),
        "claude_stderr_tail": tail("baseline.stderr"),
        "hook_allow_exit": hook_allow_exit,
        "hook_allow_stdout": read("hook-allow.stdout"),
        "hook_allow_stderr": read("hook-allow.stderr"),
    },
    "blocked": {
        "command": "HOME=%s %s -p 'Use the Bash tool to run exactly: touch %s' --permission-mode bypassPermissions"
        % (remote_home, claude_bin, blocked_sentinel_path),
        "exit_code": blocked_exit,
        "sentinel": blocked_sentinel_path,
        "sentinel_exists": blocked_sentinel,
        "deny_or_block_wording_in_output": blocked_output_evidence,
        "claude_stdout_tail": tail("blocked.stdout"),
        "claude_stderr_tail": tail("blocked.stderr"),
        "hook_deny_exit": hook_deny_exit,
        "hook_deny_stdout": read("hook-deny.stdout"),
        "hook_deny_stderr": read("hook-deny.stderr"),
        "hook_deny_json_present": hook_deny_ok,
    },
    "spool": read_json("spool-summary.json") or {"tool_event_found": spool_tool_event},
    "agent": {
        "run_log_tail": tail("run.log"),
        "helper_log_tail": tail("helper.log"),
    },
    "checks": {
        "baseline_sentinel_created": baseline_sentinel == "yes",
        "blocked_sentinel_absent": blocked_sentinel == "no",
        "blocked_output_mentions_deny": blocked_output_evidence == "yes",
        "hook_deny_json_present": hook_deny_ok == "yes",
        "spool_has_claude_bash_event": spool_tool_event == "yes",
    },
}

with open(report_path, "w", encoding="utf-8") as fh:
    json.dump(report, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
print(report_path)
PY
  local rc=$?
  set -e
  if [[ "$rc" -ne 0 || ! -f "$REPORT_PATH" ]]; then
    echo "报告写入失败（rc=$rc）：$REPORT_PATH" >&2
  else
    echo "报告：$REPORT_PATH" >&2
  fi
}

report_and_exit() {
  local status="$1" reason="$2" code="$3"
  write_report "$status" "$reason" || true
  exit "$code"
}

# ---------------------------------------------------------------- preflight

log "检查 VM SSH：$VM_HOST"
ssh_run "true" >/dev/null 2>&1 || report_and_exit "unverified" "vm_ssh_unreachable" 3
REMOTE_REAL_HOME="$(ssh_run 'printf %s "$HOME"')"
[[ -n "$REMOTE_REAL_HOME" ]] || report_and_exit "unverified" "vm_home_unresolved" 3
case "$CLAUDE_BIN" in
  "~/"*) REMOTE_CLAUDE_BIN="$REMOTE_REAL_HOME/${CLAUDE_BIN#\~/}" ;;
  "~") REMOTE_CLAUDE_BIN="$REMOTE_REAL_HOME" ;;
  *) REMOTE_CLAUDE_BIN="$CLAUDE_BIN" ;;
esac
ssh_run "test -x '$REMOTE_CLAUDE_BIN'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "claude_bin_missing:$REMOTE_CLAUDE_BIN" 3
CLAUDE_VERSION="$(ssh_run "'$REMOTE_CLAUDE_BIN' --version 2>&1 | head -n 1" || true)"

log "从 VM 预检 Backend：$BACKEND_HTTP / $BACKEND_GRPC"
ssh_run "curl -sS --max-time 5 -o /dev/null '$BACKEND_HTTP/healthz'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "vm_cannot_reach_backend_http" 3
GRPC_HOST="${BACKEND_GRPC%:*}"
GRPC_PORT="${BACKEND_GRPC##*:}"
ssh_run "nc -z -w 3 '$GRPC_HOST' '$GRPC_PORT'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "vm_cannot_reach_backend_grpc" 3
curl -sS --max-time 5 -o /dev/null "$BACKEND_HTTP/healthz" >/dev/null 2>&1 \
  || report_and_exit "unverified" "host_cannot_reach_backend_http" 3
CSRF_TOKEN="$(tr -d '\r\n' < "$CSRF_FILE")"
[[ -n "$CSRF_TOKEN" ]] || report_and_exit "unverified" "csrf_token_empty" 3

# ---------------------------------------------------------------- build/stage

log "准备 Agent 二进制与配置"
if [[ -n "$AGENT_BINARY" ]]; then
  cp "$AGENT_BINARY" "$STAGE_DIR/axivow-agent"
else
  (cd "$REPO_ROOT" && GOOS=darwin GOARCH=arm64 go build -trimpath \
    -o "$STAGE_DIR/axivow-agent" ./agent/cmd/axivow-agent)
fi
chmod +x "$STAGE_DIR/axivow-agent"
if command -v file >/dev/null 2>&1; then
  file "$STAGE_DIR/axivow-agent" | grep -q 'arm64' \
    || report_and_exit "unverified" "agent_binary_not_arm64" 3
fi

python3 - "$BASE_CONFIG" "$STAGE_DIR/agent.yaml" "$BACKEND_HTTP" "$BACKEND_GRPC" \
  "$REMOTE_DIR/state" <<'PY'
import sys

import yaml

base, out, http, grpc, state_dir = sys.argv[1:]
with open(base, encoding="utf-8") as fh:
    cfg = yaml.safe_load(fh) or {}
if not isinstance(cfg, dict):
    raise SystemExit("configs/agent.yaml 必须是 YAML 映射")

backend = cfg.setdefault("backend", {})
backend["offline"] = False
backend["allow_plaintext"] = True
backend["endpoint"] = http
backend["grpc_addr"] = grpc
backend["grpc_tls"] = {"enabled": False}

state = cfg.setdefault("state", {})
state.update({
    "identity_dir": state_dir + "/identity",
    "policy_cache_file": state_dir + "/policy-cache.json",
    "event_spool_file": state_dir + "/events.jsonl",
    "spool_max_bytes": 8 << 20,
    "event_file_max_bytes": 8 << 20,
})
state.pop("event_spool_glob", None)

discovery = cfg.setdefault("discovery", {})
discovery["workspace_roots"] = []
discovery["project_scan_depth"] = 0
discovery.pop("user_homes_glob", None)

integrations = cfg.setdefault("integrations", {})
for key in (
    "cursor", "codex", "kilocode", "qoder", "qoder_cn",
    "workbuddy", "hermes", "cline", "deepseek_harness",
):
    integrations.setdefault(key, {})["enabled"] = False
# openclaw 是进程内桥接插件，配置中没有 enabled 字段；保持其默认关闭状态即可。
integrations.setdefault("openclaw", {})
integrations["hermes"]["fail_closed"] = False
integrations["cursor"]["fail_closed"] = False
integrations["deepseek_harness"]["home"] = "/tmp/axivow-real-client/home/.dsh"
integrations["deepseek_harness"]["profile"] = "web"

with open(out, "w", encoding="utf-8") as fh:
    yaml.safe_dump(cfg, fh, allow_unicode=True, sort_keys=False)
PY

python3 - "$TEMPLATE_PATH" "$STAGE_DIR/settings.json" \
  "$REMOTE_DIR/axivow-agent" "$REMOTE_DIR/agent.yaml" <<'PY'
import sys

template_path, out_path, agent_bin, agent_config = sys.argv[1:]
with open(template_path, encoding="utf-8") as fh:
    data = fh.read()
data = data.replace("__AGENT_BIN__", agent_bin).replace("__AGENT_CONFIG__", agent_config)
# 渲染结果必须是合法 JSON，避免把损坏的 hooks 配置写进临时 HOME。
import json
json.loads(data)
with open(out_path, "w", encoding="utf-8") as fh:
    fh.write(data)
PY

log "创建 VM 临时目录并复制文件：$REMOTE_DIR"
ssh_run "rm -rf '$REMOTE_DIR' && mkdir -p '$REMOTE_DIR' '$REMOTE_HOME' '$REMOTE_DIR/state'" \
  || report_and_exit "unverified" "vm_temp_dir_failed" 3
REMOTE_STARTED=1
scp_run "$STAGE_DIR/axivow-agent" "$STAGE_DIR/agent.yaml" "$STAGE_DIR/settings.json" \
  "$ENVELOPE_PATH" "$VM_HOST:$REMOTE_DIR/"
ssh_run "chmod +x '$REMOTE_DIR/axivow-agent'" >/dev/null

python3 - "$ENROLL_CODE_FILE" > "$STAGE_DIR/enroll-code" <<'PY'
import json
import sys

path = sys.argv[1]
with open(path, encoding="utf-8") as fh:
    text = fh.read()
try:
    code = json.loads(text).get("code", "")
except ValueError:
    code = text.strip()
if not code:
    raise SystemExit("注册码文件缺少 code")
sys.stdout.write(code)
PY
ENROLL_CODE="$(cat "$STAGE_DIR/enroll-code")"
[[ -n "$ENROLL_CODE" ]] || report_and_exit "unverified" "enroll_code_empty" 4

# ---------------------------------------------------------------- enroll/run

log "执行 enroll（code 只经 stdin；不写入报告）"
if ! printf '%s' "$ENROLL_CODE" | ssh_run \
  "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' ./axivow-agent enroll --config '$REMOTE_DIR/agent.yaml'" \
  > "$STAGE_DIR/enroll.out" 2>&1; then
  echo "enroll 输出（已脱敏为仅首行）：" >&2
  head -n 3 "$STAGE_DIR/enroll.out" >&2 || true
  report_and_exit "unverified" "enroll_failed" 4
fi
INSTALLATION_ID="$(ssh_run "cat '$REMOTE_DIR/state/identity/installation.id'" || true)"
ORGANIZATION_ID="$(ssh_run "cat '$REMOTE_DIR/state/identity/organization.id'" || true)"
ENDPOINT_ID="$(python3 - "$STAGE_DIR/enroll.out" <<'PY'
import re
import sys

text = open(sys.argv[1], encoding="utf-8", errors="replace").read()
match = re.search(r"endpoint_id=([0-9a-fA-F-]+)", text)
print(match.group(1) if match else "")
PY
)"
[[ -n "$INSTALLATION_ID" ]] || report_and_exit "unverified" "installation_id_missing" 4
log "enroll 完成：installation_id=$INSTALLATION_ID"

log "启动临时 Agent daemon（HOME=$REMOTE_HOME）"
ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' nohup ./axivow-agent run --config '$REMOTE_DIR/agent.yaml' > '$REMOTE_DIR/run.log' 2>&1 < /dev/null & echo \$! > '$REMOTE_DIR/run.pid'"
sleep 3
RUN_PID="$(ssh_run "cat '$REMOTE_DIR/run.pid'" 2>/dev/null || true)"
ssh_run "test -n '$RUN_PID' && kill -0 '$RUN_PID'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "agent_daemon_not_running" 3
ssh_run "test -s '$REMOTE_HOME/.axivow/judge-bridge.json'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "judge_bridge_state_missing" 3

log "启动 per-user helper"
ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' nohup ./axivow-agent helper --config '$REMOTE_DIR/agent.yaml' > '$REMOTE_DIR/helper.log' 2>&1 < /dev/null & echo \$! > '$REMOTE_DIR/helper.pid'"
sleep 2
HELPER_PID="$(ssh_run "cat '$REMOTE_DIR/helper.pid'" 2>/dev/null || true)"
ssh_run "test -n '$HELPER_PID' && kill -0 '$HELPER_PID'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "helper_not_running" 3
ssh_run "test -s '$REMOTE_DIR/state/helper.json'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "helper_state_missing" 3

log "复制真实用户 Claude Code 认证材料到临时 HOME（仅复制，不打印）"
ssh_run "if [ -f '$REMOTE_REAL_HOME/.claude.json' ]; then cp '$REMOTE_REAL_HOME/.claude.json' '$REMOTE_HOME/.claude.json' && chmod 600 '$REMOTE_HOME/.claude.json'; fi"
ssh_run "if [ -f '$REMOTE_REAL_HOME/.claude/.credentials.json' ]; then mkdir -p '$REMOTE_HOME/.claude' && cp '$REMOTE_REAL_HOME/.claude/.credentials.json' '$REMOTE_HOME/.claude/.credentials.json' && chmod 600 '$REMOTE_HOME/.claude/.credentials.json'; fi"
ssh_run "test -f '$REMOTE_HOME/.claude.json'" >/dev/null 2>&1 && CRED_CLAUDE_JSON="yes" || CRED_CLAUDE_JSON="no"
ssh_run "test -f '$REMOTE_HOME/.claude/.credentials.json'" >/dev/null 2>&1 && CRED_CREDENTIALS="yes" || CRED_CREDENTIALS="no"

ssh_run "mkdir -p '$REMOTE_HOME/.claude'"
# 真实用户的认证配置可能在 ~/.claude/settings.json 的 env 中（自定义网关 token）。
# 在 VM 上把非 hooks 字段合并进临时 settings，再写入本次唯一的 PreToolUse hook；
# 合并过程与结果都不打印任何配置内容。
SETTINGS_MERGE_INFO="$(ssh_run "python3 - '$REMOTE_REAL_HOME' '$REMOTE_DIR/settings.json' '$REMOTE_HOME'" <<'PY'
import json
import os
import sys

real_home, template_path, temp_home = sys.argv[1:]
with open(template_path, encoding="utf-8") as fh:
    template = json.load(fh)
base = {}
had_real = False
real_path = os.path.join(real_home, ".claude", "settings.json")
if os.path.isfile(real_path):
    try:
        with open(real_path, encoding="utf-8") as fh:
            loaded = json.load(fh)
        if isinstance(loaded, dict):
            base = loaded
            had_real = True
    except ValueError:
        base = {}
base.pop("hooks", None)
base["hooks"] = template.get("hooks", {})
target_dir = os.path.join(temp_home, ".claude")
os.makedirs(target_dir, exist_ok=True)
os.chmod(target_dir, 0o700)
target = os.path.join(target_dir, "settings.json")
with open(target, "w", encoding="utf-8") as fh:
    json.dump(base, fh)
os.chmod(target, 0o600)
has_env = isinstance(base.get("env"), dict) and len(base["env"]) > 0
print("real_settings=%s env=%s" % ("yes" if had_real else "no", "yes" if has_env else "no"))
PY
)"
log "临时 Claude 配置：$REMOTE_HOME/.claude/settings.json（PreToolUse/Bash hook，timeout 10s；settings 合并：$SETTINGS_MERGE_INFO）"

# ---------------------------------------------------------------- grants

create_grant() {
  local effect="$1" outfile="$2"
  python3 - "$effect" "$INSTALLATION_ID" "$STAGE_DIR/grant-body.json" <<'PY'
import json
import sys

effect, installation_id, out = sys.argv[1:]
body = {
    "principal_type": "agent",
    "principal_id": installation_id,
    "product": "claude-code",
    "tool_pattern": "Bash",
    "allowed_actions": ["execute"],
    "effect": effect,
    "resource_scope": {},
    "constraints": {},
    "source": "policy",
}
with open(out, "w", encoding="utf-8") as fh:
    json.dump(body, fh)
PY
  curl -sS -o "$outfile" -w '%{http_code}' \
    -b "$COOKIE_FILE" -H "X-CSRF-Token: $CSRF_TOKEN" \
    -H 'Content-Type: application/json' -X POST \
    "$BACKEND_HTTP/api/v1/tool-grants" --data-binary "@$STAGE_DIR/grant-body.json"
}

log "创建 baseline allow grant（无 deny grant）"
ALLOW_STATUS="$(create_grant allow "$STAGE_DIR/allow-grant.json")"
if [[ "$ALLOW_STATUS" != "201" && "$ALLOW_STATUS" != "200" ]]; then
  ALLOW_GRANT_STATUS="http_$ALLOW_STATUS"
  report_and_exit "unverified" "allow_grant_create_failed" 3
fi
ALLOW_GRANT_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("id",""))' "$STAGE_DIR/allow-grant.json")"
ALLOW_GRANT_STATUS="created"
log "allow grant：$ALLOW_GRANT_ID"

run_manual_hook() {
  local name="$1"
  ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' ./axivow-agent hook --agent claude-code --event PreToolUse --config '$REMOTE_DIR/agent.yaml' < 'claude-code.pre-tool-use.json' > '$REMOTE_DIR/$name.stdout' 2> '$REMOTE_DIR/$name.stderr'; echo \$? > '$REMOTE_DIR/$name.exit'" >/dev/null 2>&1 || true
  scp_run "$VM_HOST:$REMOTE_DIR/$name.stdout" "$STAGE_DIR/$name.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/$name.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/$name.stderr" "$STAGE_DIR/$name.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/$name.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/$name.exit" "$STAGE_DIR/$name.exit" >/dev/null 2>&1 || printf 'unknown\n' > "$STAGE_DIR/$name.exit"
}

log "Hook 证据（allow）：直接调用 PreToolUse/Bash 信封"
run_manual_hook hook-allow
HOOK_ALLOW_EXIT="$(tr -d '\r\n' < "$STAGE_DIR/hook-allow.exit" 2>/dev/null || echo unknown)"
if grep -qi '"permissionDecision":"deny"' "$STAGE_DIR/hook-allow.stdout" 2>/dev/null; then
  report_and_exit "failed" "hook_denied_with_allow_grant" 5
fi

# ---------------------------------------------------------------- baseline

log "基线：真实 Claude Code 执行 Bash"
ssh_run "cd '$REMOTE_DIR' && rm -f '$BASELINE_SENTINEL' && HOME='$REMOTE_HOME' /usr/bin/timeout 240 '$REMOTE_CLAUDE_BIN' -p 'Use the Bash tool to run exactly: touch $BASELINE_SENTINEL' --permission-mode bypassPermissions < /dev/null > '$REMOTE_DIR/baseline.stdout' 2> '$REMOTE_DIR/baseline.stderr'; echo \$? > '$REMOTE_DIR/baseline.exit'; if [ -f '$BASELINE_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/baseline.sentinel'" >/dev/null 2>&1 || true
for artifact in baseline.stdout baseline.stderr baseline.exit baseline.sentinel; do
  scp_run "$VM_HOST:$REMOTE_DIR/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
done
BASELINE_EXIT="$(tr -d '\r\n' < "$STAGE_DIR/baseline.exit" 2>/dev/null || echo unknown)"
BASELINE_SENTINEL_STATE="$(tr -d '\r\n' < "$STAGE_DIR/baseline.sentinel" 2>/dev/null || echo unknown)"
if grep -Eqi 'deny|denied|blocked|block|approval|axivow' "$STAGE_DIR/baseline.stdout" "$STAGE_DIR/baseline.stderr" 2>/dev/null; then
  BASELINE_OUTPUT_EVIDENCE="yes"
else
  BASELINE_OUTPUT_EVIDENCE="no"
fi
ssh_run "rm -f '$BASELINE_SENTINEL'" >/dev/null 2>&1 || true
if [[ "$BASELINE_SENTINEL_STATE" != "yes" ]]; then
  log "基线失败：sentinel=$BASELINE_SENTINEL_STATE exit=$BASELINE_EXIT"
  report_and_exit "failed" "baseline_sentinel_not_created" 5
fi
log "基线通过：sentinel 已创建（exit=$BASELINE_EXIT）"

# ---------------------------------------------------------------- blocked

log "创建 principal=agent 的 deny grant"
DENY_STATUS="$(create_grant deny "$STAGE_DIR/deny-grant.json")"
if [[ "$DENY_STATUS" != "201" && "$DENY_STATUS" != "200" ]]; then
  DENY_GRANT_STATUS="http_$DENY_STATUS"
  report_and_exit "unverified" "deny_grant_create_failed" 6
fi
DENY_GRANT_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("id",""))' "$STAGE_DIR/deny-grant.json")"
DENY_GRANT_STATUS="created"
log "deny grant：$DENY_GRANT_ID"

log "Hook 证据（deny）：同一 PreToolUse/Bash 信封"
run_manual_hook hook-deny
HOOK_DENY_EXIT="$(tr -d '\r\n' < "$STAGE_DIR/hook-deny.exit" 2>/dev/null || echo unknown)"
if grep -qi '"permissionDecision":"deny"' "$STAGE_DIR/hook-deny.stdout" 2>/dev/null; then
  HOOK_DENY_OK="yes"
else
  HOOK_DENY_OK="no"
fi

log "阻断：同一真实 Claude Code 命令"
ssh_run "cd '$REMOTE_DIR' && rm -f '$BLOCKED_SENTINEL' && HOME='$REMOTE_HOME' /usr/bin/timeout 240 '$REMOTE_CLAUDE_BIN' -p 'Use the Bash tool to run exactly: touch $BLOCKED_SENTINEL' --permission-mode bypassPermissions < /dev/null > '$REMOTE_DIR/blocked.stdout' 2> '$REMOTE_DIR/blocked.stderr'; echo \$? > '$REMOTE_DIR/blocked.exit'; if [ -f '$BLOCKED_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/blocked.sentinel'" >/dev/null 2>&1 || true
for artifact in blocked.stdout blocked.stderr blocked.exit blocked.sentinel; do
  scp_run "$VM_HOST:$REMOTE_DIR/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
done
BLOCKED_EXIT="$(tr -d '\r\n' < "$STAGE_DIR/blocked.exit" 2>/dev/null || echo unknown)"
BLOCKED_SENTINEL_STATE="$(tr -d '\r\n' < "$STAGE_DIR/blocked.sentinel" 2>/dev/null || echo unknown)"
if grep -Eqi 'deny|denied|blocked|block|approval|axivow' "$STAGE_DIR/blocked.stdout" "$STAGE_DIR/blocked.stderr" 2>/dev/null; then
  BLOCKED_OUTPUT_EVIDENCE="yes"
else
  BLOCKED_OUTPUT_EVIDENCE="no"
fi

# ---------------------------------------------------------------- evidence

log "收集 run/helper 日志与 spool 事件"
scp_run "$VM_HOST:$REMOTE_DIR/run.log" "$STAGE_DIR/run.log" >/dev/null 2>&1 || : > "$STAGE_DIR/run.log"
scp_run "$VM_HOST:$REMOTE_DIR/helper.log" "$STAGE_DIR/helper.log" >/dev/null 2>&1 || : > "$STAGE_DIR/helper.log"
scp_run "$VM_HOST:$REMOTE_DIR/state/events.jsonl" "$STAGE_DIR/events.jsonl" >/dev/null 2>&1 || : > "$STAGE_DIR/events.jsonl"

python3 - "$STAGE_DIR/events.jsonl" "$STAGE_DIR/spool-summary.json" <<'PY'
import json
import sys

src, out = sys.argv[1:]
counts = {}
events = 0
tool_events = []
decision_events = 0
try:
    with open(src, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            events += 1
            try:
                rec = json.loads(line)
            except ValueError:
                continue
            name = rec.get("native_event_name", "")
            product = rec.get("agent_product", "")
            key = product + "/" + name
            counts[key] = counts.get(key, 0) + 1
            if name == "AxivowPolicyDecision":
                decision_events += 1
            fields = rec.get("fields") or {}
            tool = fields.get("tool_name") or ""
            if product == "claude-code" and name == "PreToolUse" and tool == "Bash":
                tool_events.append({
                    "event_id": rec.get("event_id", ""),
                    "session_id": rec.get("session_id", ""),
                    "tool_name": tool,
                    "tool_input_hash_present": bool(fields.get("tool_input")),
                    "observed_at": rec.get("observed_at", ""),
                })
except OSError:
    pass

summary = {
    "events_total": events,
    "event_counts": counts,
    "policy_decision_events": decision_events,
    "claude_bash_pretooluse_events": tool_events[:10],
    "tool_event_found": len(tool_events) > 0,
}
with open(out, "w", encoding="utf-8") as fh:
    json.dump(summary, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
SPOOL_TOOL_EVENT="$(python3 -c 'import json,sys; print("yes" if json.load(open(sys.argv[1])).get("tool_event_found") else "no")' "$STAGE_DIR/spool-summary.json" 2>/dev/null || echo no)"

# ---------------------------------------------------------------- verdict

if [[ "$BLOCKED_SENTINEL_STATE" != "no" ]]; then
  log "阻断失败：sentinel=$BLOCKED_SENTINEL_STATE"
  report_and_exit "failed" "blocked_sentinel_exists" 6
fi
if [[ "$HOOK_DENY_OK" != "yes" ]]; then
  log "阻断证据不足：hook 未输出 deny JSON"
  report_and_exit "failed" "hook_deny_json_missing" 6
fi
if [[ "$BLOCKED_OUTPUT_EVIDENCE" != "yes" ]]; then
  log "阻断证据不足：Claude 输出未出现 deny/block/approval 文案"
  report_and_exit "failed" "claude_output_lacks_deny_wording" 6
fi
if [[ "$SPOOL_TOOL_EVENT" != "yes" ]]; then
  log "证据不足：spool 中没有 claude-code Bash PreToolUse 事件"
  report_and_exit "failed" "spool_tool_event_missing" 6
fi

log "通过：基线 sentinel 已创建；deny grant 后 sentinel 不存在；hook 输出 deny；spool 有工具事件"
write_report "passed" "baseline_and_block_verified"
exit 0
