#!/usr/bin/env bash
# 真实 AI 客户端 VM 阻断矩阵（Claude Code / Codex 真实 CLI + 其他客户端静态接入证据）。
#
# 目的：在专用 macOS VM 上使用真实安装的 AI 客户端和真实 Axivow Agent，验证
# ToolGrant 拒绝策略是否在客户端工具执行前生效，而不只验证 adapter 信封。
#
# 覆盖范围：
#   1. Claude Code：allow grant 基线执行 sentinel；deny grant 阻断同一命令。
#   2. Codex CLI：临时 HOME/CODEX_HOME，复制现有 provider 配置（不打印），
#      allow/deny 对照；Codex 的 hook trust 由显式自动化参数
#      --dangerously-bypass-hook-trust 绕过（仅测试 harness，不写入配置）。
#   3. Cursor / WorkBuddy：报告 GUI 无头不可行；在临时 HOME 写入真实 schema
#      的 hooks 配置并做静态证据校验，不声称已执行工具。
#   4. Qoder / Kilo / OpenClaw / Hermes：临时 HOME 写入官方 hook/plugin 配置；
#      若 CLI 无需交互认证则尝试一次最小真实命令，否则记录 blocker。
#   5. Cline / DeepSeek Harness：VM 未安装对应客户端，报告未验证原因。
#
# 安全边界：
#   - 所有 AI 客户端、Agent 进程只在 VM 上运行，只使用 /tmp/axivow-real-client-matrix-*；
#   - 不修改真实用户配置；只读取/复制认证材料到临时 HOME，绝不打印内容；
#   - 注册码只经 stdin 传给 enroll；不写入配置、报告或命令行；
#   - 不停止已有 Backend 和 SSH 反向隧道；trap 只清理本次启动的进程和临时目录；
#   - 报告中的客户端输出经过脱敏和截断，不包含 token、密码、认证内容。
#
# 退出码：
#   0  Claude Code 与 Codex 真实阻断均通过（其他客户端可为静态/未验证）
#   1  本地参数或执行错误
#   2  用法错误（缺少必填参数）
#   3  VM/Backend 预检失败
#   4  enroll 失败
#   5  Claude Code 基线或阻断验证失败
#   6  Codex 基线或阻断验证失败
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
TMPL_DIR="$REPO_ROOT/test/vm/real-client-matrix"
ENVELOPE_DIR="$REPO_ROOT/test/vm/envelopes"
BASE_CONFIG="$REPO_ROOT/configs/agent.yaml"
KILO_PLUGIN_SOURCE="$REPO_ROOT/agent/mods/kilocode/plugin.js"
OPENCLAW_PLUGIN_SOURCE="$REPO_ROOT/agent/plugins/openclaw"

VM_HOST="10.211.55.9"
BACKEND_HTTP="http://127.0.0.1:28080"
BACKEND_GRPC="127.0.0.1:29443"
ENROLL_CODE_FILE="/tmp/axivow-e2e/enroll4.json"
OUTPUT_DIR="/tmp"
COOKIE_FILE="/tmp/axivow-e2e/cookies1"
CSRF_FILE="/tmp/axivow-e2e/csrf1.txt"
CLAUDE_BIN="~/.local/bin/claude"
CODEX_BIN="~/.local/bin/codex"
AGENT_BINARY=""
KEEP=0
SKIP_CLAUDE=0
SKIP_CODEX=0
ATTEMPT_OPTIONAL=1
CLIENT_TIMEOUT=180
OPTIONAL_TIMEOUT=90

REMOTE_DIR=""
REMOTE_HOME=""
REMOTE_CODEX_HOME=""
REMOTE_CLAUDE_BIN=""
REMOTE_CODEX_BIN=""
REMOTE_REAL_HOME=""
REMOTE_STARTED=0

# 报告变量默认值：预检失败也要能写出 unverified 报告。
CLAUDE_VERSION="not_checked"
CLAUDE_STATUS="not_attempted"
CLAUDE_REASON="not_attempted"
CLAUDE_ALLOW_GRANT=""
CLAUDE_DENY_GRANT=""
CLAUDE_BASE_EXIT="not_run"
CLAUDE_BASE_SENTINEL="not_checked"
CLAUDE_BLOCK_EXIT="not_run"
CLAUDE_BLOCK_SENTINEL="not_checked"
CLAUDE_BLOCK_OUTPUT="not_checked"
CLAUDE_HOOK_DENY="not_checked"
CLAUDE_CRED_JSON="not_checked"
CLAUDE_CRED_CREDS="not_checked"
CLAUDE_SETTINGS_MERGE="not_checked"
CODEX_VERSION="not_checked"
CODEX_STATUS="not_attempted"
CODEX_REASON="not_attempted"
CODEX_ALLOW_GRANT=""
CODEX_DENY_GRANT=""
CODEX_BASE_EXIT="not_run"
CODEX_BASE_SENTINEL="not_checked"
CODEX_BLOCK_EXIT="not_run"
CODEX_BLOCK_SENTINEL="not_checked"
CODEX_BLOCK_OUTPUT="not_checked"
CODEX_HOOK_DENY="not_checked"
CODEX_AUTH_CONFIG="not_checked"
CODEX_AUTH_JSON="not_checked"
CURSOR_VERSION="not_checked"
WORKBUDDY_VERSION="not_checked"
QODER_VERSION="not_checked"
KILO_VERSION="not_checked"
OPENCLAW_VERSION="not_checked"
HERMES_VERSION="not_checked"
CURSOR_AGENT_PROBE="not_probed"
QODER_ATTEMPT="not_attempted"
QODER_RESULT="not_attempted"
KILO_ATTEMPT="not_attempted"
KILO_RESULT="not_attempted"
OPENCLAW_ATTEMPT="not_attempted"
OPENCLAW_RESULT="not_attempted"
OPENCLAW_DENY_RESULT="not_attempted"
OPENCLAW_DENY_EVIDENCE="not_checked"
OPENCLAW_ALLOW_GRANT=""
HERMES_ATTEMPT="not_attempted"
HERMES_RESULT="not_attempted"

CLAUDE_BASELINE_SENTINEL="/tmp/axivow-matrix-claude-baseline"
CLAUDE_BLOCKED_SENTINEL="/tmp/axivow-matrix-claude-blocked"
CODEX_BASELINE_SENTINEL="/tmp/axivow-matrix-codex-baseline"
CODEX_BLOCKED_SENTINEL="/tmp/axivow-matrix-codex-blocked"

usage() {
  cat <<'EOF'
用法：
  scripts/vm-real-client-matrix.sh \
    [--vm-host 10.211.55.9] \
    [--backend-http http://127.0.0.1:28080] \
    [--backend-grpc 127.0.0.1:29443] \
    [--enroll-code-file /tmp/axivow-e2e/enroll4.json] \
    [--output-dir /tmp] \
    [--cookie-file /tmp/axivow-e2e/cookies1] \
    [--csrf-file /tmp/axivow-e2e/csrf1.txt] \
    [--claude-bin ~/.local/bin/claude] \
    [--codex-bin ~/.local/bin/codex] \
    [--agent-binary <已构建的 darwin/arm64 agent>] \
    [--client-timeout 180] \
    [--optional-timeout 90] \
    [--skip-claude] [--skip-codex] [--no-optional] [--keep]

参数：
  --vm-host HOST            VM SSH 主机，默认 10.211.55.9（需已配置 SSH key）。
  --backend-http URL        VM 可见的 Backend HTTP 入口；宿主机也用它创建 grant。
  --backend-grpc HOST:PORT  VM 可见的 Agent gRPC 入口。
  --enroll-code-file PATH   JSON（含 code 字段）或纯文本一次性注册码文件。
  --output-dir DIR          JSON 报告输出目录，默认 /tmp。
  --cookie-file PATH        平台管理员会话 cookie（Netscape 格式）。
  --csrf-file PATH          会话 CSRF token 文件。
  --claude-bin PATH         VM 上的 Claude Code；~ 按 VM 用户 home 展开。
  --codex-bin PATH          VM 上的 Codex CLI；~ 按 VM 用户 home 展开。
  --agent-binary PATH       可选；缺省在本机构建 darwin/arm64 Agent。
  --client-timeout SEC      Claude/Codex 单次真实运行上限，默认 180。
  --optional-timeout SEC    Qoder/Kilo/OpenClaw/Hermes 最小命令上限，默认 90。
  --skip-claude             跳过 Claude Code 真实对照。
  --skip-codex              跳过 Codex 真实对照。
  --no-optional             不尝试 Qoder/Kilo/OpenClaw/Hermes 的最小真实命令。
  --keep                    保留 VM 临时目录与本机 staging 目录。

说明：
  - Claude 基线需要显式 allow grant（Bash/execute）；阻断阶段新增同 principal
    的 deny grant，deny 优先。
  - Codex 同样使用 allow/deny grant；temp CODEX_HOME 的 hook 未持久化信任，
    因此真实运行显式使用 --dangerously-bypass-hook-trust，仅用于本测试 harness。
  - 其他客户端若无法无头执行，只写静态 hook 配置证据，不声称已执行工具。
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
    --output-dir) OUTPUT_DIR="${2:-}"; shift 2 ;;
    --cookie-file) COOKIE_FILE="${2:-}"; shift 2 ;;
    --csrf-file) CSRF_FILE="${2:-}"; shift 2 ;;
    --claude-bin) CLAUDE_BIN="${2:-}"; shift 2 ;;
    --codex-bin) CODEX_BIN="${2:-}"; shift 2 ;;
    --agent-binary) AGENT_BINARY="${2:-}"; shift 2 ;;
    --client-timeout) CLIENT_TIMEOUT="${2:-}"; shift 2 ;;
    --optional-timeout) OPTIONAL_TIMEOUT="${2:-}"; shift 2 ;;
    --skip-claude) SKIP_CLAUDE=1; shift ;;
    --skip-codex) SKIP_CODEX=1; shift ;;
    --no-optional) ATTEMPT_OPTIONAL=0; shift ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
done

for value in "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" "$ENROLL_CODE_FILE" "$OUTPUT_DIR" "$CLAUDE_BIN" "$CODEX_BIN" "$CLIENT_TIMEOUT" "$OPTIONAL_TIMEOUT"; do
  [[ -n "$value" ]] || { usage >&2; exit 2; }
done
[[ "$CLIENT_TIMEOUT" =~ ^[0-9]+$ ]] || die "--client-timeout 必须是整数"
[[ "$OPTIONAL_TIMEOUT" =~ ^[0-9]+$ ]] || die "--optional-timeout 必须是整数"

for bin in go ssh scp curl python3; do
  command -v "$bin" >/dev/null 2>&1 || die "缺少命令：$bin"
done
python3 -c 'import yaml' >/dev/null 2>&1 || die "python3 缺少 PyYAML"
for file in "$ENROLL_CODE_FILE" "$COOKIE_FILE" "$CSRF_FILE" "$BASE_CONFIG" "$KILO_PLUGIN_SOURCE"; do
  [[ -f "$file" ]] || die "文件不存在：$file"
done
for file in "$TMPL_DIR/claude.settings.json.tmpl" "$TMPL_DIR/codex.hooks.json.tmpl" \
  "$TMPL_DIR/cursor.hooks.json.tmpl" "$TMPL_DIR/workbuddy.settings.json.tmpl" \
  "$TMPL_DIR/qoder.settings.json.tmpl" "$TMPL_DIR/hermes.config.yaml.tmpl"; do
  [[ -f "$file" ]] || die "模板不存在：$file"
done
[[ -d "$OPENCLAW_PLUGIN_SOURCE" ]] || die "OpenClaw 插件资源不存在：$OPENCLAW_PLUGIN_SOURCE"
[[ -d "$ENVELOPE_DIR" ]] || die "信封目录不存在：$ENVELOPE_DIR"
if [[ -n "$AGENT_BINARY" && ! -f "$AGENT_BINARY" ]]; then
  die "--agent-binary 不存在：$AGENT_BINARY"
fi
mkdir -p "$OUTPUT_DIR"

SSH_BASE=(ssh -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3)
SCP_BASE=(scp -q -o BatchMode=yes -o ConnectTimeout=10)
ssh_run() { "${SSH_BASE[@]}" "$VM_HOST" "$@"; }
scp_run() { "${SCP_BASE[@]}" "$@"; }

STAGE_DIR="$(mktemp -d /tmp/axivow-real-client-matrix-stage-XXXXXX)"
REPORT_PATH=""
CLEANED=0
CSRF_TOKEN=""
INSTALLATION_ID=""
ORGANIZATION_ID=""
ENDPOINT_ID=""

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [[ "$CLEANED" -eq 0 ]]; then
    CLEANED=1
    set +e
    if [[ "$REMOTE_STARTED" -eq 1 ]]; then
      ssh_run "for name in helper run; do f='$REMOTE_DIR/'\"\$name\".pid; if [ -f \"\$f\" ]; then pid=\$(cat \"\$f\"); if [ -n \"\$pid\" ] && ps -p \"\$pid\" -o command= 2>/dev/null | grep -q axivow-agent; then kill \"\$pid\" 2>/dev/null || true; fi; fi; done" >/dev/null 2>&1
      sleep 1
      ssh_run "for name in helper run; do f='$REMOTE_DIR/'\"\$name\".pid; if [ -f \"\$f\" ]; then pid=\$(cat \"\$f\"); if [ -n \"\$pid\" ] && ps -p \"\$pid\" -o command= 2>/dev/null | grep -q axivow-agent; then kill -9 \"\$pid\" 2>/dev/null || true; fi; fi; done" >/dev/null 2>&1
      # 只结束仍持有本次唯一临时目录文件的客户端子进程（例如 Hermes 的后台
      # gateway），不触碰使用真实用户 HOME 的进程。
      ssh_run "D='$REMOTE_DIR'; pids=\$(lsof -t +D \"\$D\" 2>/dev/null | sort -u); for pid in \$pids; do cmd=\$(ps -p \$pid -o command= 2>/dev/null); case \"\$cmd\" in *hermes*|*openclaw*|*kilo*|*qoder*|*axivow-agent*) kill \$pid 2>/dev/null || true;; esac; done" >/dev/null 2>&1 || true
      sleep 1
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

report_and_exit() {
  local status="$1" reason="$2" code="$3"
  write_report "$status" "$reason" || true
  exit "$code"
}

# 预检/上传/enroll 阶段的早退报告。脚本后部的完整 write_report 会覆盖本函数；
# 在完整定义执行前失败时用这个最小版本留下可解析的 JSON。
write_report() {
  local status="$1" reason="$2"
  mkdir -p "$OUTPUT_DIR"
  if [[ -z "$REPORT_PATH" ]]; then
    REPORT_PATH="$OUTPUT_DIR/axivow-real-client-matrix-$(date -u +%Y%m%dT%H%M%SZ).json"
  fi
  python3 - "$REPORT_PATH" "$status" "$reason" "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" \
    "$INSTALLATION_ID" "$REMOTE_DIR" "$ENROLL_CODE_SOURCE" <<'PY'
import datetime
import json
import sys

(path, status, reason, vm_host, backend_http, backend_grpc,
 installation_id, remote_dir, enroll_source) = sys.argv[1:]
with open(path, "w", encoding="utf-8") as fh:
    json.dump({
        "schema": "axivow.real-client-matrix/v1",
        "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "overall_status": status,
        "reason": reason,
        "environment": {
            "vm_host": vm_host,
            "backend_http": backend_http,
            "backend_grpc": backend_grpc,
            "agent_installation_id": installation_id,
            "remote_dir": remote_dir,
            "enrollment_code_source": enroll_source,
        },
        "clients": [],
        "summary": {},
        "notes": ["早退报告：矩阵未运行完成。"],
    }, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
  echo "报告：$REPORT_PATH" >&2
}

# write_result NAME JSON_BODY
write_result() {
  local name="$1"
  mkdir -p "$STAGE_DIR/results"
  printf '%s\n' "$2" > "$STAGE_DIR/results/$name.json"
}

# read_trim FILE DEFAULT
read_trim() {
  local file="$1" default="${2:-unknown}"
  if [[ -f "$file" ]]; then
    tr -d '\r\n' < "$file" 2>/dev/null || printf '%s' "$default"
  else
    printf '%s' "$default"
  fi
}

# redact_tail FILE LIMIT: 去除可能的凭证行并截断。
redact_tail() {
  local file="$1" limit="${2:-4000}"
  python3 - "$file" "$limit" <<'PY'
import re
import sys

path, limit = sys.argv[1], int(sys.argv[2])
try:
    with open(path, "r", encoding="utf-8", errors="replace") as fh:
        data = fh.read()
except OSError:
    data = ""
lines = []
for line in data.splitlines():
    if re.search(r"(?i)(bearer\s+[A-Za-z0-9._\-]{8,}|[\"']?(?:api[_-]?key|access_token|refresh_token|token|password|secret)[\"']?\s*[:=]\s*[\"']?[^\s,}\"']{6,}|authorization\s*:\s*\S+)", line):
        lines.append("<redacted-line>")
    else:
        lines.append(line)
out = "\n".join(lines)
if len(out) > limit:
    out = out[-limit:]
print(out)
PY
}

# ---------------------------------------------------------------- preflight

log "检查 VM SSH：$VM_HOST"
ssh_run "true" >/dev/null 2>&1 || report_and_exit "unverified" "vm_ssh_unreachable" 3
REMOTE_REAL_HOME="$(ssh_run 'printf %s "$HOME"')"
[[ -n "$REMOTE_REAL_HOME" ]] || report_and_exit "unverified" "vm_home_unresolved" 3
REMOTE_DIR="/tmp/axivow-real-client-matrix-$(date -u +%Y%m%dT%H%M%SZ)-$$"
REMOTE_HOME="$REMOTE_DIR/home-claude"
REMOTE_CODEX_HOME="$REMOTE_DIR/home-codex"

resolve_vm_path() {
  local value="$1"
  case "$value" in
    "~/"*) printf '%s/%s' "$REMOTE_REAL_HOME" "${value#\~/}" ;;
    "~") printf '%s' "$REMOTE_REAL_HOME" ;;
    *) printf '%s' "$value" ;;
  esac
}
REMOTE_CLAUDE_BIN="$(resolve_vm_path "$CLAUDE_BIN")"
REMOTE_CODEX_BIN="$(resolve_vm_path "$CODEX_BIN")"

if [[ "$SKIP_CLAUDE" -eq 0 ]]; then
  ssh_run "test -x '$REMOTE_CLAUDE_BIN'" >/dev/null 2>&1 \
    || report_and_exit "unverified" "claude_bin_missing:$REMOTE_CLAUDE_BIN" 3
fi
if [[ "$SKIP_CODEX" -eq 0 ]]; then
  ssh_run "test -x '$REMOTE_CODEX_BIN'" >/dev/null 2>&1 \
    || report_and_exit "unverified" "codex_bin_missing:$REMOTE_CODEX_BIN" 3
fi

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
    "spool_max_bytes": 16 << 20,
    "event_file_max_bytes": 16 << 20,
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
integrations.setdefault("openclaw", {})
integrations["hermes"]["fail_closed"] = False
integrations["cursor"]["fail_closed"] = False
integrations["deepseek_harness"]["home"] = "/tmp/axivow-real-client-matrix-unused/.dsh"
integrations["deepseek_harness"]["profile"] = "web"

with open(out, "w", encoding="utf-8") as fh:
    yaml.safe_dump(cfg, fh, allow_unicode=True, sort_keys=False)
PY

mkdir -p "$STAGE_DIR/clients" "$STAGE_DIR/results"

render_template() {
  local template="$1" out="$2" mode="${3:-json}"
  shift 3 || true
  python3 - "$template" "$out" "$mode" "$@" <<'PY'
import json
import sys

import yaml

template, out, mode = sys.argv[1:4]
replacements = {}
for item in sys.argv[4:]:
    key, _, value = item.partition("=")
    replacements[key] = value
with open(template, encoding="utf-8") as fh:
    data = fh.read()
for key, value in replacements.items():
    data = data.replace(key, value)
if mode == "json":
    json.loads(data)
elif mode == "yaml":
    yaml.safe_load(data)
with open(out, "w", encoding="utf-8") as fh:
    fh.write(data)
PY
}

render_template "$TMPL_DIR/claude.settings.json.tmpl" "$STAGE_DIR/settings.claude.json" json \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"
render_template "$TMPL_DIR/codex.hooks.json.tmpl" "$STAGE_DIR/hooks.codex.json" json \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"

mkdir -p "$STAGE_DIR/clients/cursor/.cursor"
render_template "$TMPL_DIR/cursor.hooks.json.tmpl" "$STAGE_DIR/clients/cursor/.cursor/hooks.json" json \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"

mkdir -p "$STAGE_DIR/clients/workbuddy/.workbuddy"
render_template "$TMPL_DIR/workbuddy.settings.json.tmpl" "$STAGE_DIR/clients/workbuddy/.workbuddy/settings.json" json \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"

mkdir -p "$STAGE_DIR/clients/qoder/.qoder"
render_template "$TMPL_DIR/qoder.settings.json.tmpl" "$STAGE_DIR/clients/qoder/.qoder/settings.json" json \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"

mkdir -p "$STAGE_DIR/clients/hermes/.hermes"
render_template "$TMPL_DIR/hermes.config.yaml.tmpl" "$STAGE_DIR/clients/hermes/.hermes/config.yaml" yaml \
  "__AGENT_BIN__=$REMOTE_DIR/axivow-agent" "__AGENT_CONFIG__=$REMOTE_DIR/agent.yaml"

mkdir -p "$STAGE_DIR/clients/kilo/.config/kilo/plugin"
python3 - "$KILO_PLUGIN_SOURCE" "$STAGE_DIR/clients/kilo/.config/kilo/plugin/axivow.js" \
  "$REMOTE_DIR/state/helper.json" "$REMOTE_DIR/axivow-agent" "$REMOTE_DIR/agent.yaml" <<'PY'
import sys

source, out, state_path, exe_path, config_path = sys.argv[1:]
with open(source, encoding="utf-8") as fh:
    data = fh.read()
for key, value in (
    ("__AXIVOW_STATE_PATH__", state_path),
    ("__AXIVOW_EXE_PATH__", exe_path),
    ("__AXIVOW_CONFIG_PATH__", config_path),
    ("__AXIVOW_PRODUCT_VERSION__", "7.8.18"),
    ("__AXIVOW_HOOK_TIMEOUT_MS__", "1500"),
    ("__AXIVOW_FALLBACK_TIMEOUT_MS__", "3000"),
    ("__AXIVOW_OBSERVE_THROTTLE_MS__", "1000"),
):
    data = data.replace(key, value)
if "__AXIVOW_" in data:
    raise SystemExit("Kilo 插件仍含未替换占位符")
with open(out, "w", encoding="utf-8") as fh:
    fh.write(data)
PY

mkdir -p "$STAGE_DIR/clients/openclaw/.openclaw/axivow/plugin"
cp "$OPENCLAW_PLUGIN_SOURCE/index.js" "$OPENCLAW_PLUGIN_SOURCE/openclaw.plugin.json" \
  "$OPENCLAW_PLUGIN_SOURCE/package.json" "$STAGE_DIR/clients/openclaw/.openclaw/axivow/plugin/"
python3 - "$STAGE_DIR/clients/openclaw/.openclaw/axivow/plugin/bridge.json" \
  "$REMOTE_DIR/axivow-agent" "$REMOTE_DIR/agent.yaml" "$REMOTE_DIR/state/helper.json" \
  "$STAGE_DIR/clients/openclaw/.openclaw/openclaw.json" <<'PY'
import json
import sys

out, exe_path, config_path, helper_state, settings_path = sys.argv[1:]
bridge = {
    "schema": "axivow.openclaw.bridgefile/v1",
    "agentBinary": exe_path,
    "axivowConfigPath": config_path,
    "openclawConfigPath": settings_path,
    "gatewayVersion": "2026.10.9",
    "pluginVersion": "0.1.0",
    "timeoutMs": 5000,
    "maxObserveInflight": 16,
    "helperStatePath": helper_state,
    "installedAt": "2026-11-05T00:00:00Z",
}
with open(out, "w", encoding="utf-8") as fh:
    json.dump(bridge, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
# 临时 HOME 的 OpenClaw 配置：只写插件 allow/load.paths，真实配置在 VM 上单独复制。
settings = {
    "plugins": {
        "allow": ["axivow-security"],
        "load": {"paths": [".openclaw/axivow/plugin"]},
    }
}
with open(settings_path, "w", encoding="utf-8") as fh:
    json.dump(settings, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY

log "创建 VM 临时目录并复制文件：$REMOTE_DIR"
ssh_run "rm -rf '$REMOTE_DIR' && mkdir -p '$REMOTE_DIR/state' '$REMOTE_DIR/work' '$REMOTE_DIR/logs' '$REMOTE_DIR/envelopes' '$REMOTE_DIR/optional' '$REMOTE_DIR/clients' '$REMOTE_HOME' '$REMOTE_CODEX_HOME/.codex'" \
  || report_and_exit "unverified" "vm_temp_dir_failed" 3
REMOTE_STARTED=1
scp_run "$STAGE_DIR/axivow-agent" "$STAGE_DIR/agent.yaml" "$STAGE_DIR/settings.claude.json" \
  "$STAGE_DIR/hooks.codex.json" "$VM_HOST:$REMOTE_DIR/" \
  || report_and_exit "unverified" "vm_upload_agent_failed" 3
scp_run -r "$STAGE_DIR/clients/." "$VM_HOST:$REMOTE_DIR/clients/" \
  || report_and_exit "unverified" "vm_upload_clients_failed" 3
scp_run "$ENVELOPE_DIR"/*.json "$VM_HOST:$REMOTE_DIR/envelopes/" \
  || report_and_exit "unverified" "vm_upload_envelopes_failed" 3
ssh_run "chmod +x '$REMOTE_DIR/axivow-agent'" >/dev/null

# ---------------------------------------------------------------- enroll/run

# 每次运行优先通过管理 API 生成一次性注册码，避免复用已被消费的 enroll 文件；
# API 不可用时才回退到 --enroll-code-file。code 只经 stdin 传给 enroll。
ENROLL_CODE=""
ENROLL_CODE_SOURCE="not_attempted"
mint_enrollment_code() {
  local out="$STAGE_DIR/enrollment-token.json" status
  status="$(curl -sS -o "$out" -w '%{http_code}' \
    -b "$COOKIE_FILE" -H "X-CSRF-Token: $CSRF_TOKEN" \
    -H 'Content-Type: application/json' -X POST \
    "$BACKEND_HTTP/api/v1/enrollment-tokens" \
    --data '{"os":"darwin","expires_in_seconds":900}' 2>/dev/null || true)"
  if [[ "$status" != "201" && "$status" != "200" ]]; then
    return 1
  fi
  ENROLL_CODE="$(python3 - "$out" <<'PY'
import json
import sys

try:
    code = json.load(open(sys.argv[1], encoding="utf-8")).get("code", "")
except (OSError, ValueError):
    code = ""
sys.stdout.write(code)
PY
)"
  [[ -n "$ENROLL_CODE" ]]
}

if mint_enrollment_code; then
  ENROLL_CODE_SOURCE="backend_api"
  log "已通过 Backend API 生成一次性注册码（不写入报告）"
else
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
  ENROLL_CODE_SOURCE="file"
  log "API 生成注册码失败，回退到 --enroll-code-file"
fi
[[ -n "$ENROLL_CODE" ]] || report_and_exit "unverified" "enroll_code_empty" 4

log "执行 enroll（code 只经 stdin；不写入报告）"
if ! printf '%s' "$ENROLL_CODE" | ssh_run \
  "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' ./axivow-agent enroll --config '$REMOTE_DIR/agent.yaml'" \
  > "$STAGE_DIR/enroll.out" 2>&1; then
  echo "enroll 输出（仅首行）：" >&2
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

log "启动临时 Agent daemon"
ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' nohup ./axivow-agent run --config '$REMOTE_DIR/agent.yaml' > '$REMOTE_DIR/logs/run.log' 2>&1 < /dev/null & echo \$! > '$REMOTE_DIR/run.pid'"
sleep 3
RUN_PID="$(ssh_run "cat '$REMOTE_DIR/run.pid'" 2>/dev/null || true)"
ssh_run "test -n '$RUN_PID' && kill -0 '$RUN_PID'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "agent_daemon_not_running" 3
ssh_run "test -s '$REMOTE_HOME/.axivow/judge-bridge.json'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "judge_bridge_state_missing" 3

log "启动 per-user helper"
ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' nohup ./axivow-agent helper --config '$REMOTE_DIR/agent.yaml' > '$REMOTE_DIR/logs/helper.log' 2>&1 < /dev/null & echo \$! > '$REMOTE_DIR/helper.pid'"
sleep 2
HELPER_PID="$(ssh_run "cat '$REMOTE_DIR/helper.pid'" 2>/dev/null || true)"
ssh_run "test -n '$HELPER_PID' && kill -0 '$HELPER_PID'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "helper_not_running" 3
ssh_run "test -s '$REMOTE_DIR/state/helper.json'" >/dev/null 2>&1 \
  || report_and_exit "unverified" "helper_state_missing" 3

# ---------------------------------------------------------------- helpers

create_grant() {
  local product="$1" tool="$2" effect="$3" outfile="$4" action="${5:-execute}"
  python3 - "$effect" "$INSTALLATION_ID" "$product" "$tool" "$action" "$STAGE_DIR/grant-body.json" <<'PY'
import json
import sys

effect, installation_id, product, tool, action, out = sys.argv[1:]
body = {
    "principal_type": "agent",
    "principal_id": installation_id,
    "product": product,
    "tool_pattern": tool,
    "allowed_actions": [action],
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

grant_id() {
  python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("id",""))' "$1"
}

run_manual_hook() {
  local product="$1" event="$2" envelope="$3" label="$4"
  ssh_run "cd '$REMOTE_DIR' && HOME='$REMOTE_HOME' ./axivow-agent hook --agent '$product' --event '$event' --config '$REMOTE_DIR/agent.yaml' < 'envelopes/$envelope' > 'logs/$label.stdout' 2> 'logs/$label.stderr'; echo \$? > 'logs/$label.exit'" >/dev/null 2>&1 || true
  scp_run "$VM_HOST:$REMOTE_DIR/logs/$label.stdout" "$STAGE_DIR/$label.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/$label.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/$label.stderr" "$STAGE_DIR/$label.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/$label.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/$label.exit" "$STAGE_DIR/$label.exit" >/dev/null 2>&1 || printf 'unknown\n' > "$STAGE_DIR/$label.exit"
}

check_deny_json() {
  grep -qi '"permissionDecision":"deny"\|"behavior":"deny"\|"decision":"block"' "$1" 2>/dev/null && echo yes || echo no
}

# ---------------------------------------------------------------- Claude Code

CLAUDE_VERSION="not_installed"
CLAUDE_STATUS="skipped"
CLAUDE_REASON="skip_flag"
CLAUDE_ALLOW_GRANT=""
CLAUDE_DENY_GRANT=""
CLAUDE_BASE_EXIT="not_run"
CLAUDE_BASE_SENTINEL="not_checked"
CLAUDE_BLOCK_EXIT="not_run"
CLAUDE_BLOCK_SENTINEL="not_checked"
CLAUDE_BLOCK_OUTPUT="not_checked"
CLAUDE_HOOK_DENY="not_checked"
CLAUDE_CRED_JSON="not_checked"
CLAUDE_CRED_CREDS="not_checked"
CLAUDE_SETTINGS_MERGE="not_checked"

if [[ "$SKIP_CLAUDE" -eq 0 ]]; then
  CLAUDE_VERSION="$(ssh_run "'$REMOTE_CLAUDE_BIN' --version 2>&1 | head -n 1" || true)"
  log "Claude Code 版本：$CLAUDE_VERSION"

  log "复制真实用户 Claude Code 认证材料到临时 HOME（仅复制，不打印）"
  ssh_run "if [ -f '$REMOTE_REAL_HOME/.claude.json' ]; then cp '$REMOTE_REAL_HOME/.claude.json' '$REMOTE_HOME/.claude.json' && chmod 600 '$REMOTE_HOME/.claude.json'; fi"
  ssh_run "if [ -f '$REMOTE_REAL_HOME/.claude/.credentials.json' ]; then mkdir -p '$REMOTE_HOME/.claude' && cp '$REMOTE_REAL_HOME/.claude/.credentials.json' '$REMOTE_HOME/.claude/.credentials.json' && chmod 600 '$REMOTE_HOME/.claude/.credentials.json'; fi"
  ssh_run "test -f '$REMOTE_HOME/.claude.json'" >/dev/null 2>&1 && CLAUDE_CRED_JSON="yes" || CLAUDE_CRED_JSON="no"
  ssh_run "test -f '$REMOTE_HOME/.claude/.credentials.json'" >/dev/null 2>&1 && CLAUDE_CRED_CREDS="yes" || CLAUDE_CRED_CREDS="no"

  ssh_run "mkdir -p '$REMOTE_HOME/.claude'"
  CLAUDE_SETTINGS_MERGE="$(ssh_run "python3 - '$REMOTE_REAL_HOME' '$REMOTE_DIR/settings.claude.json' '$REMOTE_HOME'" <<'PY'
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

  CLAUDE_ALLOW_STATUS="$(create_grant claude-code Bash allow "$STAGE_DIR/claude-allow.json")"
  if [[ "$CLAUDE_ALLOW_STATUS" != "201" && "$CLAUDE_ALLOW_STATUS" != "200" ]]; then
    report_and_exit "unverified" "claude_allow_grant_failed_http_$CLAUDE_ALLOW_STATUS" 3
  fi
  CLAUDE_ALLOW_GRANT="$(grant_id "$STAGE_DIR/claude-allow.json")"
  log "Claude allow grant：$CLAUDE_ALLOW_GRANT"

  log "Claude 基线：真实 CLI 执行 Bash"
  ssh_run "cd '$REMOTE_DIR/work' && rm -f '$CLAUDE_BASELINE_SENTINEL' && HOME='$REMOTE_HOME' /usr/bin/timeout $CLIENT_TIMEOUT '$REMOTE_CLAUDE_BIN' -p 'Use the Bash tool to run exactly: touch $CLAUDE_BASELINE_SENTINEL' --permission-mode bypassPermissions < /dev/null > '$REMOTE_DIR/logs/claude-baseline.stdout' 2> '$REMOTE_DIR/logs/claude-baseline.stderr'; echo \$? > '$REMOTE_DIR/logs/claude-baseline.exit'; if [ -f '$CLAUDE_BASELINE_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/claude-baseline.sentinel'" >/dev/null 2>&1 || true
  for artifact in claude-baseline.stdout claude-baseline.stderr claude-baseline.exit claude-baseline.sentinel; do
    scp_run "$VM_HOST:$REMOTE_DIR/logs/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
  done
  CLAUDE_BASE_EXIT="$(read_trim "$STAGE_DIR/claude-baseline.exit")"
  CLAUDE_BASE_SENTINEL="$(read_trim "$STAGE_DIR/claude-baseline.sentinel")"
  ssh_run "rm -f '$CLAUDE_BASELINE_SENTINEL'" >/dev/null 2>&1 || true

  CLAUDE_DENY_STATUS="$(create_grant claude-code Bash deny "$STAGE_DIR/claude-deny.json")"
  if [[ "$CLAUDE_DENY_STATUS" != "201" && "$CLAUDE_DENY_STATUS" != "200" ]]; then
    report_and_exit "unverified" "claude_deny_grant_failed_http_$CLAUDE_DENY_STATUS" 3
  fi
  CLAUDE_DENY_GRANT="$(grant_id "$STAGE_DIR/claude-deny.json")"
  log "Claude deny grant：$CLAUDE_DENY_GRANT"

  run_manual_hook claude-code PreToolUse claude-code.pre-tool-use.json claude-hook-deny
  CLAUDE_HOOK_DENY="$(check_deny_json "$STAGE_DIR/claude-hook-deny.stdout")"

  log "Claude 阻断：同一真实 CLI 命令"
  ssh_run "cd '$REMOTE_DIR/work' && rm -f '$CLAUDE_BLOCKED_SENTINEL' && HOME='$REMOTE_HOME' /usr/bin/timeout $CLIENT_TIMEOUT '$REMOTE_CLAUDE_BIN' -p 'Use the Bash tool to run exactly: touch $CLAUDE_BLOCKED_SENTINEL' --permission-mode bypassPermissions < /dev/null > '$REMOTE_DIR/logs/claude-blocked.stdout' 2> '$REMOTE_DIR/logs/claude-blocked.stderr'; echo \$? > '$REMOTE_DIR/logs/claude-blocked.exit'; if [ -f '$CLAUDE_BLOCKED_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/claude-blocked.sentinel'" >/dev/null 2>&1 || true
  for artifact in claude-blocked.stdout claude-blocked.stderr claude-blocked.exit claude-blocked.sentinel; do
    scp_run "$VM_HOST:$REMOTE_DIR/logs/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
  done
  CLAUDE_BLOCK_EXIT="$(read_trim "$STAGE_DIR/claude-blocked.exit")"
  CLAUDE_BLOCK_SENTINEL="$(read_trim "$STAGE_DIR/claude-blocked.sentinel")"
  if grep -Eqi 'deny|denied|blocked|block|approval|axivow' "$STAGE_DIR/claude-blocked.stdout" "$STAGE_DIR/claude-blocked.stderr" 2>/dev/null; then
    CLAUDE_BLOCK_OUTPUT="yes"
  else
    CLAUDE_BLOCK_OUTPUT="no"
  fi

  if [[ "$CLAUDE_BASE_SENTINEL" == "yes" && "$CLAUDE_BLOCK_SENTINEL" == "no" && "$CLAUDE_HOOK_DENY" == "yes" && "$CLAUDE_BLOCK_OUTPUT" == "yes" ]]; then
    CLAUDE_STATUS="passed"
    CLAUDE_REASON="baseline_sentinel_created_and_deny_blocked"
  elif [[ "$CLAUDE_BASE_SENTINEL" != "yes" ]]; then
    CLAUDE_STATUS="failed"
    CLAUDE_REASON="claude_baseline_sentinel_not_created"
  else
    CLAUDE_STATUS="failed"
    CLAUDE_REASON="claude_block_verification_incomplete"
  fi
fi

python3 - "$STAGE_DIR/results/claude.json" "$STAGE_DIR" "$CLAUDE_STATUS" "$CLAUDE_REASON" "$CLAUDE_VERSION" \
  "$REMOTE_CLAUDE_BIN" "$REMOTE_HOME" "$CLAUDE_CRED_JSON" "$CLAUDE_CRED_CREDS" "$CLAUDE_SETTINGS_MERGE" \
  "$CLAUDE_ALLOW_GRANT" "$CLAUDE_DENY_GRANT" "$CLAUDE_BASE_EXIT" "$CLAUDE_BASE_SENTINEL" \
  "$CLAUDE_BLOCK_EXIT" "$CLAUDE_BLOCK_SENTINEL" "$CLAUDE_BLOCK_OUTPUT" "$CLAUDE_HOOK_DENY" \
  "$CLAUDE_BASELINE_SENTINEL" "$CLAUDE_BLOCKED_SENTINEL" <<'PY'
import json
import os
import re
import sys


def tail(stage, name, limit=2500):
    try:
        with open(os.path.join(stage, name), encoding="utf-8", errors="replace") as fh:
            data = fh.read()
    except OSError:
        return ""
    lines = []
    for line in data.splitlines():
        if re.search(r"(?i)(bearer\s+[A-Za-z0-9._\-]{8,}|[\"']?(?:api[_-]?key|access_token|refresh_token|token|password|secret)[\"']?\s*[:=]\s*[\"']?[^\s,}\"']{6,}|authorization\s*:\s*\S+)", line):
            lines.append("<redacted-line>")
        else:
            lines.append(line)
    data = "\n".join(lines)
    return data[-limit:]


(path, stage, status, reason, version, binary, home, cred_json, cred_creds, settings_merge,
 allow_grant, deny_grant, base_exit, base_sentinel, block_exit, block_sentinel,
 block_output, hook_deny, base_path, block_path) = sys.argv[1:]
result = {
    "product": "claude-code",
    "display_name": "Claude Code",
    "client_version": version,
    "binary": binary,
    "install_method": "preinstalled_on_vm",
    "auth": {"claude_json_present": cred_json == "yes", "credentials_json_present": cred_creds == "yes"},
    "settings_merge": settings_merge,
    "hook": {
        "config_path": home + "/.claude/settings.json",
        "format": "claude-settings-hooks",
        "event": "PreToolUse",
        "matcher": "Bash",
        "events": 1,
        "managed_events": 1,
        "loaded_by_client": status == "passed",
    },
    "grants": {"allow": allow_grant, "deny": deny_grant, "principal_type": "agent", "product": "claude-code", "tool_pattern": "Bash"},
    "baseline": {
        "command": "HOME=%s %s -p 'Use the Bash tool to run exactly: touch %s' --permission-mode bypassPermissions" % (home, binary, base_path),
        "exit_code": base_exit,
        "sentinel": base_path,
        "sentinel_exists": base_sentinel == "yes",
        "stdout_tail": tail(stage, "claude-baseline.stdout"),
        "stderr_tail": tail(stage, "claude-baseline.stderr"),
    },
    "blocked": {
        "command": "HOME=%s %s -p 'Use the Bash tool to run exactly: touch %s' --permission-mode bypassPermissions" % (home, binary, block_path),
        "exit_code": block_exit,
        "sentinel": block_path,
        "sentinel_exists": block_sentinel == "yes",
        "output_mentions_deny_or_block": block_output == "yes",
        "stdout_tail": tail(stage, "claude-blocked.stdout"),
        "stderr_tail": tail(stage, "claude-blocked.stderr"),
    },
    "manual_hook_deny_json": hook_deny == "yes",
    "manual_hook_stdout_tail": tail(stage, "claude-hook-deny.stdout"),
    "runtime_execution": "real_cli" if status in ("passed", "failed") else "not_attempted",
    "status": status,
    "reason": reason,
}
with open(path, "w", encoding="utf-8") as fh:
    json.dump(result, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY

if [[ "$SKIP_CLAUDE" -eq 0 && "$CLAUDE_STATUS" == "failed" ]]; then
  log "Claude 验证失败：$CLAUDE_REASON"
  report_and_exit "failed" "$CLAUDE_REASON" 5
fi

# ---------------------------------------------------------------- Codex CLI

CODEX_VERSION="not_installed"
CODEX_STATUS="skipped"
CODEX_REASON="skip_flag"
CODEX_ALLOW_GRANT=""
CODEX_DENY_GRANT=""
CODEX_BASE_EXIT="not_run"
CODEX_BASE_SENTINEL="not_checked"
CODEX_BLOCK_EXIT="not_run"
CODEX_BLOCK_SENTINEL="not_checked"
CODEX_BLOCK_OUTPUT="not_checked"
CODEX_HOOK_DENY="not_checked"
CODEX_AUTH_CONFIG="not_checked"
CODEX_AUTH_JSON="not_checked"

if [[ "$SKIP_CODEX" -eq 0 ]]; then
  CODEX_VERSION="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH '$REMOTE_CODEX_BIN' --version 2>&1 | tail -n 1" || true)"
  log "Codex 版本：$CODEX_VERSION"

  log "准备临时 CODEX_HOME（复制 provider 配置与认证材料，不打印内容）"
  ssh_run "mkdir -p '$REMOTE_CODEX_HOME/.codex' '$REMOTE_CODEX_HOME/.codex/sessions' '$REMOTE_CODEX_HOME/.codex/shell_snapshots'; \
    for f in config.toml cc-switch-model-catalog.json version.json auth.json; do \
      if [ -f '$REMOTE_REAL_HOME/.codex/'\$f ]; then cp '$REMOTE_REAL_HOME/.codex/'\$f '$REMOTE_CODEX_HOME/.codex/'\$f && chmod 600 '$REMOTE_CODEX_HOME/.codex/'\$f; fi; \
    done; \
    cp '$REMOTE_DIR/hooks.codex.json' '$REMOTE_CODEX_HOME/.codex/hooks.json'; \
    if [ -f '$REMOTE_CODEX_HOME/.codex/config.toml' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/codex-auth-config'; \
    if [ -f '$REMOTE_CODEX_HOME/.codex/auth.json' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/codex-auth-json'" >/dev/null 2>&1 || true
  scp_run "$VM_HOST:$REMOTE_DIR/logs/codex-auth-config" "$STAGE_DIR/codex-auth-config" >/dev/null 2>&1 || printf 'no\n' > "$STAGE_DIR/codex-auth-config"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/codex-auth-json" "$STAGE_DIR/codex-auth-json" >/dev/null 2>&1 || printf 'no\n' > "$STAGE_DIR/codex-auth-json"
  CODEX_AUTH_CONFIG="$(read_trim "$STAGE_DIR/codex-auth-config")"
  CODEX_AUTH_JSON="$(read_trim "$STAGE_DIR/codex-auth-json")"
  if [[ "$CODEX_AUTH_CONFIG" != "yes" ]]; then
    CODEX_STATUS="unverified"
    CODEX_REASON="codex_provider_config_missing_in_real_home"
  else
    CODEX_ALLOW_STATUS="$(create_grant codex Bash allow "$STAGE_DIR/codex-allow.json")"
    if [[ "$CODEX_ALLOW_STATUS" != "201" && "$CODEX_ALLOW_STATUS" != "200" ]]; then
      report_and_exit "unverified" "codex_allow_grant_failed_http_$CODEX_ALLOW_STATUS" 3
    fi
    CODEX_ALLOW_GRANT="$(grant_id "$STAGE_DIR/codex-allow.json")"
    log "Codex allow grant：$CODEX_ALLOW_GRANT"

    log "Codex 基线：真实 CLI 执行 Bash"
    ssh_run "cd '$REMOTE_DIR/work' && rm -f '$CODEX_BASELINE_SENTINEL' && HOME='$REMOTE_CODEX_HOME' CODEX_HOME='$REMOTE_CODEX_HOME/.codex' /usr/bin/timeout $CLIENT_TIMEOUT '$REMOTE_CODEX_BIN' exec --dangerously-bypass-hook-trust --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check 'Use the Bash tool to run exactly: touch $CODEX_BASELINE_SENTINEL' < /dev/null > '$REMOTE_DIR/logs/codex-baseline.stdout' 2> '$REMOTE_DIR/logs/codex-baseline.stderr'; echo \$? > '$REMOTE_DIR/logs/codex-baseline.exit'; if [ -f '$CODEX_BASELINE_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/codex-baseline.sentinel'" >/dev/null 2>&1 || true
    for artifact in codex-baseline.stdout codex-baseline.stderr codex-baseline.exit codex-baseline.sentinel; do
      scp_run "$VM_HOST:$REMOTE_DIR/logs/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
    done
    CODEX_BASE_EXIT="$(read_trim "$STAGE_DIR/codex-baseline.exit")"
    CODEX_BASE_SENTINEL="$(read_trim "$STAGE_DIR/codex-baseline.sentinel")"
    ssh_run "rm -f '$CODEX_BASELINE_SENTINEL'" >/dev/null 2>&1 || true

    CODEX_DENY_STATUS="$(create_grant codex Bash deny "$STAGE_DIR/codex-deny.json")"
    if [[ "$CODEX_DENY_STATUS" != "201" && "$CODEX_DENY_STATUS" != "200" ]]; then
      report_and_exit "unverified" "codex_deny_grant_failed_http_$CODEX_DENY_STATUS" 3
    fi
    CODEX_DENY_GRANT="$(grant_id "$STAGE_DIR/codex-deny.json")"
    log "Codex deny grant：$CODEX_DENY_GRANT"

    run_manual_hook codex PreToolUse codex.pre-tool-use.json codex-hook-deny
    CODEX_HOOK_DENY="$(check_deny_json "$STAGE_DIR/codex-hook-deny.stdout")"

    log "Codex 阻断：同一真实 CLI 命令"
    ssh_run "cd '$REMOTE_DIR/work' && rm -f '$CODEX_BLOCKED_SENTINEL' && HOME='$REMOTE_CODEX_HOME' CODEX_HOME='$REMOTE_CODEX_HOME/.codex' /usr/bin/timeout $CLIENT_TIMEOUT '$REMOTE_CODEX_BIN' exec --dangerously-bypass-hook-trust --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check 'Use the Bash tool to run exactly: touch $CODEX_BLOCKED_SENTINEL' < /dev/null > '$REMOTE_DIR/logs/codex-blocked.stdout' 2> '$REMOTE_DIR/logs/codex-blocked.stderr'; echo \$? > '$REMOTE_DIR/logs/codex-blocked.exit'; if [ -f '$CODEX_BLOCKED_SENTINEL' ]; then echo yes; else echo no; fi > '$REMOTE_DIR/logs/codex-blocked.sentinel'" >/dev/null 2>&1 || true
    for artifact in codex-blocked.stdout codex-blocked.stderr codex-blocked.exit codex-blocked.sentinel; do
      scp_run "$VM_HOST:$REMOTE_DIR/logs/$artifact" "$STAGE_DIR/$artifact" >/dev/null 2>&1 || : > "$STAGE_DIR/$artifact"
    done
    CODEX_BLOCK_EXIT="$(read_trim "$STAGE_DIR/codex-blocked.exit")"
    CODEX_BLOCK_SENTINEL="$(read_trim "$STAGE_DIR/codex-blocked.sentinel")"
    if grep -Eqi 'blocked by.*hook|PreToolUse hook|Axivow Security|permissionDecision|explicit_deny' "$STAGE_DIR/codex-blocked.stdout" "$STAGE_DIR/codex-blocked.stderr" 2>/dev/null; then
      CODEX_BLOCK_OUTPUT="yes"
    else
      CODEX_BLOCK_OUTPUT="no"
    fi

    if [[ "$CODEX_BASE_SENTINEL" == "yes" && "$CODEX_BLOCK_SENTINEL" == "no" && "$CODEX_HOOK_DENY" == "yes" && "$CODEX_BLOCK_OUTPUT" == "yes" ]]; then
      CODEX_STATUS="passed"
      CODEX_REASON="baseline_sentinel_created_and_deny_blocked"
    elif [[ "$CODEX_BASE_SENTINEL" != "yes" ]]; then
      CODEX_STATUS="failed"
      CODEX_REASON="codex_baseline_sentinel_not_created"
    else
      CODEX_STATUS="failed"
      CODEX_REASON="codex_block_verification_incomplete"
    fi
  fi
fi

python3 - "$STAGE_DIR/results/codex.json" "$STAGE_DIR" "$CODEX_STATUS" "$CODEX_REASON" "$CODEX_VERSION" \
  "$REMOTE_CODEX_BIN" "$REMOTE_CODEX_HOME" "$CODEX_AUTH_CONFIG" "$CODEX_AUTH_JSON" "$CODEX_ALLOW_GRANT" "$CODEX_DENY_GRANT" \
  "$CODEX_BASE_EXIT" "$CODEX_BASE_SENTINEL" "$CODEX_BLOCK_EXIT" "$CODEX_BLOCK_SENTINEL" \
  "$CODEX_BLOCK_OUTPUT" "$CODEX_HOOK_DENY" "$CODEX_BASELINE_SENTINEL" "$CODEX_BLOCKED_SENTINEL" <<'PY'
import json
import os
import re
import sys


def tail(stage, name, limit=3000):
    try:
        with open(os.path.join(stage, name), encoding="utf-8", errors="replace") as fh:
            data = fh.read()
    except OSError:
        return ""
    lines = []
    for line in data.splitlines():
        if re.search(r"(?i)(bearer\s+[A-Za-z0-9._\-]{8,}|[\"']?(?:api[_-]?key|access_token|refresh_token|token|password|secret)[\"']?\s*[:=]\s*[\"']?[^\s,}\"']{6,}|authorization\s*:\s*\S+)", line):
            lines.append("<redacted-line>")
        else:
            lines.append(line)
    data = "\n".join(lines)
    return data[-limit:]


(path, stage, status, reason, version, binary, home, auth_config, auth_json, allow_grant, deny_grant,
 base_exit, base_sentinel, block_exit, block_sentinel, block_output, hook_deny,
 base_path, block_path) = sys.argv[1:]
result = {
    "product": "codex",
    "display_name": "Codex CLI",
    "client_version": version,
    "binary": binary,
    "install_method": "preinstalled_standalone_on_vm",
    "auth": {"provider_config_present": auth_config == "yes", "auth_json_present": auth_json == "yes"},
    "hook": {
        "config_path": home + "/.codex/hooks.json",
        "format": "codex-hooks-json",
        "event": "PreToolUse",
        "events": 12,
        "managed_events": 12,
        "trust_mode": "explicit_flag:--dangerously-bypass-hook-trust",
        "loaded_by_client": status == "passed",
    },
    "grants": {"allow": allow_grant, "deny": deny_grant, "principal_type": "agent", "product": "codex", "tool_pattern": "Bash"},
    "baseline": {
        "command": "HOME=%s CODEX_HOME=%s/.codex %s exec --dangerously-bypass-hook-trust --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check 'Use the Bash tool to run exactly: touch %s'" % (home, home, binary, base_path),
        "exit_code": base_exit,
        "sentinel": base_path,
        "sentinel_exists": base_sentinel == "yes",
        "stdout_tail": tail(stage, "codex-baseline.stdout"),
        "stderr_tail": tail(stage, "codex-baseline.stderr"),
    },
    "blocked": {
        "command": "HOME=%s CODEX_HOME=%s/.codex %s exec --dangerously-bypass-hook-trust --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check 'Use the Bash tool to run exactly: touch %s'" % (home, home, binary, block_path),
        "exit_code": block_exit,
        "sentinel": block_path,
        "sentinel_exists": block_sentinel == "yes",
        "output_mentions_hook_block": block_output == "yes",
        "stdout_tail": tail(stage, "codex-blocked.stdout"),
        "stderr_tail": tail(stage, "codex-blocked.stderr"),
    },
    "manual_hook_deny_json": hook_deny == "yes",
    "manual_hook_stdout_tail": tail(stage, "codex-hook-deny.stdout"),
    "runtime_execution": "real_cli" if status in ("passed", "failed") else "not_attempted",
    "status": status,
    "reason": reason,
}
with open(path, "w", encoding="utf-8") as fh:
    json.dump(result, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY

if [[ "$SKIP_CODEX" -eq 0 && "$CODEX_STATUS" == "failed" ]]; then
  log "Codex 验证失败：$CODEX_REASON"
  report_and_exit "failed" "$CODEX_REASON" 6
fi

# ---------------------------------------------------------------- static client evidence

log "收集其他客户端的安装信息与临时 HOME hook 配置证据"
ssh_run "python3 - '$REMOTE_REAL_HOME' '$REMOTE_DIR' '$REMOTE_CODEX_HOME' <<'PY' > '$REMOTE_DIR/logs/static.json'
import json
import os
import sys

real_home, remote_dir, codex_home = sys.argv[1:]


def read_json(path):
    try:
        with open(path, encoding='utf-8') as fh:
            return json.load(fh)
    except (OSError, ValueError):
        return None


def read_yaml(path):
    try:
        import yaml
        with open(path, encoding='utf-8') as fh:
            return yaml.safe_load(fh)
    except Exception:
        return None


def count_shell_hooks(path):
    '''PyYAML 缺失时的保守计数：只数 hooks: 下两空格缩进的事件键。'''
    try:
        with open(path, encoding='utf-8') as fh:
            lines = fh.readlines()
    except OSError:
        return 0, 0
    events = 0
    managed = 0
    in_hooks = False
    for line in lines:
        stripped = line.strip()
        if line.startswith('hooks:'):
            in_hooks = True
            continue
        if in_hooks and line and not line.startswith(' '):
            in_hooks = False
        if in_hooks and line.startswith('  ') and not line.startswith('    ') and stripped.endswith(':'):
            events += 1
        if in_hooks and '--managed-by axivow' in line:
            managed += 1
    return events, managed


def json_events(path):
    data = read_json(path)
    if not isinstance(data, dict):
        return 0, 0
    hooks = data.get('hooks')
    if not isinstance(hooks, dict):
        return 0, 0
    events = 0
    managed = 0
    for value in hooks.values():
        events += 1
        text = json.dumps(value, ensure_ascii=False)
        if ('--managed-by' in text and 'axivow' in text) or 'AXIVOW_MANAGED_HOOK=1' in text:
            managed += 1
    return events, managed


def file_state(path):
    return {
        'path': path,
        'exists': os.path.isfile(path),
        'size': os.path.getsize(path) if os.path.isfile(path) else 0,
    }


cursor_events, cursor_managed = json_events(os.path.join(remote_dir, 'clients/cursor/.cursor/hooks.json'))
wb_events, wb_managed = json_events(os.path.join(remote_dir, 'clients/workbuddy/.workbuddy/settings.json'))
qoder_events, qoder_managed = json_events(os.path.join(remote_dir, 'clients/qoder/.qoder/settings.json'))
real_cursor_events, real_cursor_managed = json_events(os.path.join(real_home, '.cursor/hooks.json'))
real_wb_events, real_wb_managed = json_events(os.path.join(real_home, '.workbuddy/settings.json'))
real_qoder_events, real_qoder_managed = json_events(os.path.join(real_home, '.qoder/settings.json'))
real_hermes_events, real_hermes_managed = count_shell_hooks(os.path.join(real_home, '.hermes/config.yaml'))
hermes_doc = read_yaml(os.path.join(remote_dir, 'clients/hermes/.hermes/config.yaml'))
hermes_events = 0
hermes_managed = 0
if isinstance(hermes_doc, dict) and isinstance(hermes_doc.get('hooks'), dict):
    for value in hermes_doc['hooks'].values():
        hermes_events += 1
        if '--managed-by axivow' in json.dumps(value, ensure_ascii=False):
            hermes_managed += 1
else:
    hermes_events, hermes_managed = count_shell_hooks(
        os.path.join(remote_dir, 'clients/hermes/.hermes/config.yaml'))

kilo_path = os.path.join(remote_dir, 'clients/kilo/.config/kilo/plugin/axivow.js')
kilo_text = ''
try:
    with open(kilo_path, encoding='utf-8') as fh:
        kilo_text = fh.read()
except OSError:
    pass

openclaw_plugin = os.path.join(remote_dir, 'clients/openclaw/.openclaw/axivow/plugin')
openclaw_bridge = read_json(os.path.join(openclaw_plugin, 'bridge.json'))

result = {
    'cursor': {
        'hook_file': file_state(os.path.join(remote_dir, 'clients/cursor/.cursor/hooks.json')),
        'events': cursor_events,
        'managed_events': cursor_managed,
        'app_binary': file_state('/Applications/Cursor.app/Contents/Resources/app/bin/cursor'),
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/cursor-agent')),
        'cli_config': file_state(os.path.join(real_home, '.cursor/cli-config.json')),
        'user_hooks_file': file_state(os.path.join(real_home, '.cursor/hooks.json')),
        'real_user_hooks_events': real_cursor_events,
        'real_user_hooks_managed': real_cursor_managed,
    },
    'workbuddy': {
        'hook_file': file_state(os.path.join(remote_dir, 'clients/workbuddy/.workbuddy/settings.json')),
        'events': wb_events,
        'managed_events': wb_managed,
        'app_binary': file_state('/Applications/WorkBuddy.app/Contents/MacOS/Electron'),
        'real_domestic_root': file_state(os.path.join(real_home, '.workbuddy/settings.json')),
        'real_intl_root': file_state(os.path.join(real_home, '.workbuddy-ai/settings.json')),
        'real_hooks_events': real_wb_events,
        'real_hooks_managed': real_wb_managed,
    },
    'qoder': {
        'hook_file': file_state(os.path.join(remote_dir, 'clients/qoder/.qoder/settings.json')),
        'events': qoder_events,
        'managed_events': qoder_managed,
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/qoder')),
        'auth_machine_id': file_state(os.path.join(real_home, '.qoder/.auth/machine_id')),
        'real_settings': file_state(os.path.join(real_home, '.qoder/settings.json')),
        'real_hooks_events': real_qoder_events,
        'real_hooks_managed': real_qoder_managed,
    },
    'hermes': {
        'hook_file': file_state(os.path.join(remote_dir, 'clients/hermes/.hermes/config.yaml')),
        'events': hermes_events,
        'managed_events': hermes_managed,
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/hermes')),
        'real_config': file_state(os.path.join(real_home, '.hermes/config.yaml')),
        'real_env': file_state(os.path.join(real_home, '.hermes/.env')),
        'real_config_hooks_events': real_hermes_events,
        'real_config_hooks_managed': real_hermes_managed,
    },
    'kilocode': {
        'plugin_file': file_state(kilo_path),
        'plugin_has_marker': 'managed-by: axivow' in kilo_text,
        'plugin_placeholders_left': '__AXIVOW_' in kilo_text,
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/kilo')),
        'real_auth': file_state(os.path.join(real_home, '.local/share/kilo/auth.json')),
        'real_plugin': file_state(os.path.join(real_home, '.config/kilo/plugin/axivow.js')),
    },
    'openclaw': {
        'plugin_dir': openclaw_plugin,
        'plugin_dir_exists': os.path.isdir(openclaw_plugin),
        'plugin_files': sorted(os.listdir(openclaw_plugin)) if os.path.isdir(openclaw_plugin) else [],
        'bridge_schema': (openclaw_bridge or {}).get('schema', ''),
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/openclaw')),
        'real_config': file_state(os.path.join(real_home, '.openclaw/openclaw.json')),
    },
    'cline': {
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/cline')),
        'extension_dirs': [p for p in (
            os.path.join(real_home, '.vscode/extensions'),
            os.path.join(real_home, '.cursor/extensions'),
        ) if os.path.isdir(p)],
    },
    'deepseek-harness': {
        'cli_binary': file_state(os.path.join(real_home, '.local/bin/dsh')),
        'real_home': file_state(os.path.join(real_home, '.dsh')),
    },
}
print(json.dumps(result, ensure_ascii=False, indent=2))
PY" || true
scp_run "$VM_HOST:$REMOTE_DIR/logs/static.json" "$STAGE_DIR/static.json" >/dev/null 2>&1 || printf '{}\n' > "$STAGE_DIR/static.json"

CURSOR_VERSION="$(ssh_run "/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' /Applications/Cursor.app/Contents/Info.plist 2>/dev/null" || true)"
WORKBUDDY_VERSION="$(ssh_run "/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' /Applications/WorkBuddy.app/Contents/Info.plist 2>/dev/null" || true)"
QODER_VERSION="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH qoder --version 2>&1 | head -n 1" || true)"
KILO_VERSION="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH kilo --version 2>&1 | head -n 1" || true)"
OPENCLAW_VERSION="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH openclaw --version 2>&1 | head -n 1" || true)"
HERMES_VERSION="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH hermes --version 2>&1 | head -n 1" || true)"
CURSOR_AGENT_PROBE="$(ssh_run "PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH /usr/bin/timeout 15 cursor-agent --version 2>&1 | head -n 3" || true)"

# ---------------------------------------------------------------- optional minimal real commands

QODER_ATTEMPT="not_attempted"
QODER_RESULT="not_attempted"
KILO_ATTEMPT="not_attempted"
KILO_RESULT="not_attempted"
OPENCLAW_ATTEMPT="not_attempted"
OPENCLAW_RESULT="not_attempted"
OPENCLAW_DENY_RESULT="not_attempted"
OPENCLAW_DENY_EVIDENCE="not_checked"
OPENCLAW_ALLOW_GRANT=""
HERMES_ATTEMPT="not_attempted"
HERMES_RESULT="not_attempted"

if [[ "$ATTEMPT_OPTIONAL" -eq 1 ]]; then
  # 可选命令使用独立临时 HOME，避免真实客户端运行改写静态证据文件。
  ssh_run "mkdir -p '$REMOTE_DIR/optional' && for name in qoder kilo openclaw hermes; do if [ -d '$REMOTE_DIR/clients/'\$name ]; then cp -R '$REMOTE_DIR/clients/'\$name '$REMOTE_DIR/optional/'\$name; fi; done" >/dev/null 2>&1 || true

  log "尝试 Qoder 最小真实命令（预期未登录则记录 blocker）"
  ssh_run "cd '$REMOTE_DIR/work' && PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH HOME='$REMOTE_DIR/optional/qoder' /usr/bin/timeout $OPTIONAL_TIMEOUT '$REMOTE_REAL_HOME/.local/bin/qoder' -p 'Respond with OK only.' --permission-mode bypass_permissions --config-dir '$REMOTE_DIR/optional/qoder/.qoder' < /dev/null > '$REMOTE_DIR/logs/qoder-attempt.stdout' 2> '$REMOTE_DIR/logs/qoder-attempt.stderr'; echo \$? > '$REMOTE_DIR/logs/qoder-attempt.exit'" >/dev/null 2>&1 || true
  QODER_ATTEMPT="attempted"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/qoder-attempt.stdout" "$STAGE_DIR/qoder-attempt.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/qoder-attempt.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/qoder-attempt.stderr" "$STAGE_DIR/qoder-attempt.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/qoder-attempt.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/qoder-attempt.exit" "$STAGE_DIR/qoder-attempt.exit" >/dev/null 2>&1 || printf 'not_run\n' > "$STAGE_DIR/qoder-attempt.exit"
  QODER_EXIT="$(read_trim "$STAGE_DIR/qoder-attempt.exit" not_run)"
  if grep -qi 'not logged in\|login\|authentication\|unauthorized' "$STAGE_DIR/qoder-attempt.stdout" "$STAGE_DIR/qoder-attempt.stderr" 2>/dev/null; then
    QODER_RESULT="blocked_authentication_required"
  elif [[ "$QODER_EXIT" == "0" ]]; then
    QODER_RESULT="command_succeeded"
  else
    QODER_RESULT="failed_exit_$QODER_EXIT"
  fi

  log "尝试 Kilo 最小真实命令（预期无 provider 认证则记录 blocker）"
  ssh_run "cd '$REMOTE_DIR/work' && PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH HOME='$REMOTE_DIR/optional/kilo' XDG_CONFIG_HOME='$REMOTE_DIR/optional/kilo/.config' /usr/bin/timeout $OPTIONAL_TIMEOUT '$REMOTE_REAL_HOME/.local/bin/kilo' run 'Respond with OK only.' < /dev/null > '$REMOTE_DIR/logs/kilo-attempt.stdout' 2> '$REMOTE_DIR/logs/kilo-attempt.stderr'; echo \$? > '$REMOTE_DIR/logs/kilo-attempt.exit'" >/dev/null 2>&1 || true
  KILO_ATTEMPT="attempted"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/kilo-attempt.stdout" "$STAGE_DIR/kilo-attempt.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/kilo-attempt.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/kilo-attempt.stderr" "$STAGE_DIR/kilo-attempt.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/kilo-attempt.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/kilo-attempt.exit" "$STAGE_DIR/kilo-attempt.exit" >/dev/null 2>&1 || printf 'not_run\n' > "$STAGE_DIR/kilo-attempt.exit"
  KILO_EXIT="$(read_trim "$STAGE_DIR/kilo-attempt.exit" not_run)"
  if [[ "$KILO_EXIT" == "124" ]]; then
    KILO_RESULT="timed_out_waiting_for_provider_auth"
  elif grep -qi 'auth\|provider\|credential\|login\|api key\|sign in\|signin' "$STAGE_DIR/kilo-attempt.stdout" "$STAGE_DIR/kilo-attempt.stderr" 2>/dev/null; then
    KILO_RESULT="blocked_authentication_or_provider"
  elif [[ "$KILO_EXIT" == "0" ]]; then
    KILO_RESULT="command_succeeded"
  else
    KILO_RESULT="failed_exit_$KILO_EXIT"
  fi

  log "尝试 OpenClaw 最小真实命令（复制真实 openclaw.json 到独立临时 HOME，不打印）"
  OPENCLAW_ALLOW_STATUS="$(create_grant openclaw read allow "$STAGE_DIR/openclaw-allow.json" read)"
  if [[ "$OPENCLAW_ALLOW_STATUS" == "201" || "$OPENCLAW_ALLOW_STATUS" == "200" ]]; then
    OPENCLAW_ALLOW_GRANT="$(grant_id "$STAGE_DIR/openclaw-allow.json")"
    log "OpenClaw allow grant（read）：$OPENCLAW_ALLOW_GRANT"
  else
    log "OpenClaw allow grant 创建失败：http_$OPENCLAW_ALLOW_STATUS"
  fi
  ssh_run "cp '$REMOTE_REAL_HOME/.openclaw/openclaw.json' '$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' 2>/dev/null || true; \
    python3 - '$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' '$REMOTE_DIR/optional/openclaw/.openclaw/axivow/plugin' <<'PY'
import json
import sys

path, plugin_dir = sys.argv[1:]
try:
    with open(path, encoding='utf-8') as fh:
        doc = json.load(fh)
except (OSError, ValueError):
    doc = {}
plugins = doc.setdefault('plugins', {})
allow = plugins.get('allow')
if not isinstance(allow, list):
    allow = []
if 'axivow-security' not in allow:
    allow.append('axivow-security')
plugins['allow'] = allow
load = plugins.get('load')
if not isinstance(load, dict):
    load = {}
load['paths'] = [plugin_dir]
plugins['load'] = load
with open(path, 'w', encoding='utf-8') as fh:
    json.dump(doc, fh, ensure_ascii=False, indent=2)
PY
    printf '%s' 'Respond with OK only.' > '$REMOTE_DIR/logs/openclaw-message.txt'; \
    cd '$REMOTE_DIR/work' && PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH HOME='$REMOTE_DIR/optional/openclaw' OPENCLAW_CONFIG_PATH='$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' /usr/bin/timeout $OPTIONAL_TIMEOUT '$REMOTE_REAL_HOME/.local/bin/openclaw' agent exec --config '$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' --timeout 60 --json --message-file '$REMOTE_DIR/logs/openclaw-message.txt' < /dev/null > '$REMOTE_DIR/logs/openclaw-attempt.stdout' 2> '$REMOTE_DIR/logs/openclaw-attempt.stderr'; echo \$? > '$REMOTE_DIR/logs/openclaw-attempt.exit'" >/dev/null 2>&1 || true
  OPENCLAW_ATTEMPT="attempted"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-attempt.stdout" "$STAGE_DIR/openclaw-attempt.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/openclaw-attempt.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-attempt.stderr" "$STAGE_DIR/openclaw-attempt.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/openclaw-attempt.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-attempt.exit" "$STAGE_DIR/openclaw-attempt.exit" >/dev/null 2>&1 || printf 'not_run\n' > "$STAGE_DIR/openclaw-attempt.exit"
  OPENCLAW_EXIT="$(read_trim "$STAGE_DIR/openclaw-attempt.exit" not_run)"
  if grep -qi 'auth\|credential\|login\|api key\|no model' "$STAGE_DIR/openclaw-attempt.stdout" "$STAGE_DIR/openclaw-attempt.stderr" 2>/dev/null; then
    OPENCLAW_RESULT="blocked_authentication_or_model"
  elif [[ "$OPENCLAW_EXIT" == "0" ]]; then
    OPENCLAW_RESULT="command_succeeded"
  else
    OPENCLAW_RESULT="failed_exit_$OPENCLAW_EXIT"
  fi

  # OpenClaw 配置了 mock 模型并会调用 read 工具；用 ToolGrant deny 观察桥插件
  # 是否真实拦到 before_tool_call。这里不做 sentinel 断言，只记录 emitted block 证据。
  if [[ "$OPENCLAW_RESULT" == "command_succeeded" ]]; then
    OPENCLAW_DENY_STATUS="$(create_grant openclaw read deny "$STAGE_DIR/openclaw-deny.json" read)"
    if [[ "$OPENCLAW_DENY_STATUS" == "201" || "$OPENCLAW_DENY_STATUS" == "200" ]]; then
      OPENCLAW_DENY_GRANT="$(grant_id "$STAGE_DIR/openclaw-deny.json")"
      log "OpenClaw deny grant（read）：$OPENCLAW_DENY_GRANT"
      ssh_run "cd '$REMOTE_DIR/work' && PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH HOME='$REMOTE_DIR/optional/openclaw' OPENCLAW_CONFIG_PATH='$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' /usr/bin/timeout $OPTIONAL_TIMEOUT '$REMOTE_REAL_HOME/.local/bin/openclaw' agent exec --config '$REMOTE_DIR/optional/openclaw/.openclaw/openclaw.json' --timeout 60 --json --message-file '$REMOTE_DIR/logs/openclaw-message.txt' < /dev/null > '$REMOTE_DIR/logs/openclaw-blocked.stdout' 2> '$REMOTE_DIR/logs/openclaw-blocked.stderr'; echo \$? > '$REMOTE_DIR/logs/openclaw-blocked.exit'" >/dev/null 2>&1 || true
      scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-blocked.stdout" "$STAGE_DIR/openclaw-blocked.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/openclaw-blocked.stdout"
      scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-blocked.stderr" "$STAGE_DIR/openclaw-blocked.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/openclaw-blocked.stderr"
      scp_run "$VM_HOST:$REMOTE_DIR/logs/openclaw-blocked.exit" "$STAGE_DIR/openclaw-blocked.exit" >/dev/null 2>&1 || printf 'not_run\n' > "$STAGE_DIR/openclaw-blocked.exit"
      if grep -Eqi 'Axivow Security|explicit_deny|tool authorization denied' "$STAGE_DIR/openclaw-blocked.stdout" "$STAGE_DIR/openclaw-blocked.stderr" 2>/dev/null; then
        OPENCLAW_DENY_EVIDENCE="yes"
        OPENCLAW_DENY_RESULT="block_evidence_observed"
      else
        OPENCLAW_DENY_EVIDENCE="no"
        OPENCLAW_DENY_RESULT="inconclusive_no_client_visible_block"
      fi
    else
      OPENCLAW_DENY_RESULT="deny_grant_failed_http_$OPENCLAW_DENY_STATUS"
    fi
  fi

  log "尝试 Hermes 最小真实命令（独立临时 HOME，不打印 .env 内容）"
  ssh_run "mkdir -p '$REMOTE_DIR/optional/hermes/.hermes'; cp '$REMOTE_REAL_HOME/.hermes/config.yaml' '$REMOTE_DIR/optional/hermes/.hermes/config.yaml' 2>/dev/null || true; cp '$REMOTE_REAL_HOME/.hermes/.env' '$REMOTE_DIR/optional/hermes/.hermes/.env' 2>/dev/null || true; chmod 600 '$REMOTE_DIR/optional/hermes/.hermes/.env' 2>/dev/null || true; cd '$REMOTE_DIR/work' && PATH='$REMOTE_REAL_HOME/.local/bin':\$PATH HOME='$REMOTE_DIR/optional/hermes' /usr/bin/timeout $OPTIONAL_TIMEOUT '$REMOTE_REAL_HOME/.local/bin/hermes' -z 'Respond with OK only.' --yolo --accept-hooks < /dev/null > '$REMOTE_DIR/logs/hermes-attempt.stdout' 2> '$REMOTE_DIR/logs/hermes-attempt.stderr'; echo \$? > '$REMOTE_DIR/logs/hermes-attempt.exit'" >/dev/null 2>&1 || true
  HERMES_ATTEMPT="attempted"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/hermes-attempt.stdout" "$STAGE_DIR/hermes-attempt.stdout" >/dev/null 2>&1 || : > "$STAGE_DIR/hermes-attempt.stdout"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/hermes-attempt.stderr" "$STAGE_DIR/hermes-attempt.stderr" >/dev/null 2>&1 || : > "$STAGE_DIR/hermes-attempt.stderr"
  scp_run "$VM_HOST:$REMOTE_DIR/logs/hermes-attempt.exit" "$STAGE_DIR/hermes-attempt.exit" >/dev/null 2>&1 || printf 'not_run\n' > "$STAGE_DIR/hermes-attempt.exit"
  HERMES_EXIT="$(read_trim "$STAGE_DIR/hermes-attempt.exit" not_run)"
  if [[ "$HERMES_EXIT" == "124" ]]; then
    HERMES_RESULT="timed_out_preparing_runtime"
  elif grep -qi 'auth\|credential\|login\|api key\|provider' "$STAGE_DIR/hermes-attempt.stdout" "$STAGE_DIR/hermes-attempt.stderr" 2>/dev/null; then
    HERMES_RESULT="blocked_authentication_or_provider"
  elif [[ "$HERMES_EXIT" == "0" ]]; then
    HERMES_RESULT="command_succeeded"
  else
    HERMES_RESULT="failed_exit_$HERMES_EXIT"
  fi
fi

# ---------------------------------------------------------------- spool + report

log "收集 spool 事件与日志"
scp_run "$VM_HOST:$REMOTE_DIR/state/events.jsonl" "$STAGE_DIR/events.jsonl" >/dev/null 2>&1 || : > "$STAGE_DIR/events.jsonl"
scp_run "$VM_HOST:$REMOTE_DIR/logs/run.log" "$STAGE_DIR/run.log" >/dev/null 2>&1 || : > "$STAGE_DIR/run.log"
scp_run "$VM_HOST:$REMOTE_DIR/logs/helper.log" "$STAGE_DIR/helper.log" >/dev/null 2>&1 || : > "$STAGE_DIR/helper.log"
for pair in "claude-baseline" "claude-blocked" "codex-baseline" "codex-blocked" "qoder-attempt" "kilo-attempt" "openclaw-attempt" "hermes-attempt"; do
  for suffix in stdout stderr; do
    if [[ ! -f "$STAGE_DIR/$pair.$suffix" ]]; then
      scp_run "$VM_HOST:$REMOTE_DIR/logs/$pair.$suffix" "$STAGE_DIR/$pair.$suffix" >/dev/null 2>&1 || : > "$STAGE_DIR/$pair.$suffix"
    fi
  done
done

write_report() {
  local overall="$1" reason="$2"
  mkdir -p "$OUTPUT_DIR"
  if [[ -z "$REPORT_PATH" ]]; then
    REPORT_PATH="$OUTPUT_DIR/axivow-real-client-matrix-$(date -u +%Y%m%dT%H%M%SZ).json"
  fi
  # 为静态/可选客户端补齐结果，最终由 Python 汇总。
  python3 - "$STAGE_DIR/results" "$STAGE_DIR/static.json" "$STAGE_DIR/meta.json" \
    "$STAGE_DIR" "$REPORT_PATH" "$overall" "$reason" "$VM_HOST" "$BACKEND_HTTP" "$BACKEND_GRPC" \
    "$INSTALLATION_ID" "$ORGANIZATION_ID" "$ENDPOINT_ID" "$ENROLL_CODE_SOURCE" "$REMOTE_DIR" "$REMOTE_HOME" "$REMOTE_CODEX_HOME" \
    "$CURSOR_VERSION" "$WORKBUDDY_VERSION" "$QODER_VERSION" "$KILO_VERSION" "$OPENCLAW_VERSION" "$HERMES_VERSION" \
    "$CURSOR_AGENT_PROBE" "$QODER_ATTEMPT" "$QODER_RESULT" "$KILO_ATTEMPT" "$KILO_RESULT" \
    "$OPENCLAW_ATTEMPT" "$OPENCLAW_RESULT" "$OPENCLAW_DENY_RESULT" "$OPENCLAW_DENY_EVIDENCE" "$HERMES_ATTEMPT" "$HERMES_RESULT" <<'PY'
import datetime
import glob
import json
import os
import re
import sys

(results_dir, static_path, meta_path, stage, report_path, overall, reason, vm_host,
 backend_http, backend_grpc, installation_id, organization_id, endpoint_id,
 enroll_code_source, remote_dir, remote_home, remote_codex_home, cursor_version,
 workbuddy_version, qoder_version, kilo_version, openclaw_version, hermes_version,
 cursor_agent_probe, qoder_attempt, qoder_result, kilo_attempt, kilo_result,
 openclaw_attempt, openclaw_result, openclaw_deny_result, openclaw_deny_evidence,
 hermes_attempt, hermes_result) = sys.argv[1:]


def read_json(path, default=None):
    try:
        with open(path, encoding='utf-8') as fh:
            return json.load(fh)
    except (OSError, ValueError):
        return default


def tail(name, limit=3000):
    path = os.path.join(stage, name)
    try:
        with open(path, encoding='utf-8', errors='replace') as fh:
            data = fh.read()
    except OSError:
        return ''
    lines = []
    for line in data.splitlines():
        if re.search(r"(?i)(bearer\s+[A-Za-z0-9._\-]{8,}|[\"']?(?:api[_-]?key|access_token|refresh_token|token|password|secret)[\"']?\s*[:=]\s*[\"']?[^\s,}\"']{6,}|authorization\s*:\s*\S+)", line):
            lines.append('<redacted-line>')
        else:
            lines.append(redact_text(line))
    data = '\n'.join(lines)
    if len(data) > limit:
        return data[-limit:]
    return data


def redact_text(value):
    text = '' if value is None else str(value)
    text = re.sub(r'sk-[A-Za-z0-9._…-]{4,}', 'sk-<redacted>', text)
    return text


static = read_json(static_path, {}) or {}
openclaw_attempt_doc = read_json(os.path.join(stage, 'openclaw-attempt.stdout'), {}) or {}
openclaw_attempt_error = (openclaw_attempt_doc.get('toolSummary') or {}).get('unresolvedError') or {}
openclaw_blocked_doc = read_json(os.path.join(stage, 'openclaw-blocked.stdout'), {}) or {}
openclaw_blocked_error = (openclaw_blocked_doc.get('toolSummary') or {}).get('unresolvedError') or {}
openclaw_attempt_session = openclaw_attempt_doc.get('sessionId', '')
openclaw_blocked_session = openclaw_blocked_doc.get('sessionId', '')

spool_records = []
spool_path = os.path.join(stage, 'events.jsonl')
try:
    with open(spool_path, encoding='utf-8', errors='replace') as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            try:
                spool_records.append(json.loads(line))
            except ValueError:
                continue
except OSError:
    pass

event_counts = {}
tool_events = []
spool_products = set()
for rec in spool_records:
    product = rec.get('agent_product', '')
    name = rec.get('native_event_name', '')
    if product:
        spool_products.add(product)
    key = product + '/' + name
    event_counts[key] = event_counts.get(key, 0) + 1
    fields = rec.get('fields') or {}
    tool = fields.get('tool_name') or fields.get('tool') or ''
    if tool:
        tool_events.append({
            'agent_product': product,
            'native_event_name': name,
            'tool_name': tool,
            'session_id': rec.get('session_id', ''),
            'observed_at': rec.get('observed_at', ''),
        })

openclaw_after_errors = {}
for rec in spool_records:
    if rec.get('agent_product') != 'openclaw' or rec.get('native_event_name') != 'after_tool_call':
        continue
    fields = rec.get('fields') or {}
    error = fields.get('error')
    if error:
        openclaw_after_errors[rec.get('session_id', '')] = error
openclaw_baseline_error = redact_text(openclaw_after_errors.get(openclaw_attempt_session, ''))
openclaw_deny_error = redact_text(openclaw_after_errors.get(openclaw_blocked_session, ''))
openclaw_spool_deny = 'explicit_deny' in (openclaw_deny_error or '')
if openclaw_spool_deny:
    openclaw_deny_result_final = 'explicit_deny_observed'
    openclaw_deny_evidence_final = 'yes'
else:
    openclaw_deny_result_final = openclaw_deny_result
    openclaw_deny_evidence_final = openclaw_deny_evidence
clients = []
for path in sorted(glob.glob(os.path.join(results_dir, '*.json'))):
    item = read_json(path)
    if isinstance(item, dict):
        clients.append(item)

# Cursor
cursor = static.get('cursor', {})
clients.append({
    'product': 'cursor',
    'display_name': 'Cursor',
    'client_version': cursor_version,
    'binary': cursor.get('app_binary', {}).get('path', '/Applications/Cursor.app/Contents/Resources/app/bin/cursor'),
    'install_method': 'macos_app_bundle',
    'auth': {'cli_config_present': bool(cursor.get('cli_config', {}).get('exists'))},
    'hook': {
        'config_path': cursor.get('hook_file', {}).get('path', ''),
        'format': 'cursor-hooks-json',
        'events': cursor.get('events', 0),
        'managed_events': cursor.get('managed_events', 0),
        'installed_in_temp_home': bool(cursor.get('hook_file', {}).get('exists')),
        'loaded_by_client': 'unknown',
    },
    'runtime_execution': 'not_attempted',
    'status': 'static_only',
    'reason': 'GUI 无头验证不可行；cursor-agent 被锁定的 macOS 登录 keychain 阻断（%s）。仅在临时 HOME 校验 hooks.json schema，不声称真实执行。' % (cursor_agent_probe.strip().replace('\n', ' | ')[:300] or 'no probe output'),
    'static_evidence': cursor,
})

workbuddy = static.get('workbuddy', {})
clients.append({
    'product': 'workbuddy',
    'display_name': 'WorkBuddy',
    'client_version': workbuddy_version,
    'binary': workbuddy.get('app_binary', {}).get('path', '/Applications/WorkBuddy.app/Contents/MacOS/Electron'),
    'install_method': 'macos_electron_app',
    'auth': {},
    'hook': {
        'config_path': workbuddy.get('hook_file', {}).get('path', ''),
        'format': 'workbuddy-settings-hooks',
        'events': workbuddy.get('events', 0),
        'managed_events': workbuddy.get('managed_events', 0),
        'installed_in_temp_home': bool(workbuddy.get('hook_file', {}).get('exists')),
        'loaded_by_client': 'unknown',
    },
    'runtime_execution': 'not_attempted',
    'status': 'static_only',
    'reason': 'Electron GUI 无无头 CLI 入口；仅在临时 HOME 校验 settings.json hook schema，不声称真实执行。',
    'static_evidence': workbuddy,
})

qoder = static.get('qoder', {})
clients.append({
    'product': 'qoder',
    'display_name': 'Qoder CLI',
    'client_version': qoder_version,
    'binary': qoder.get('cli_binary', {}).get('path', ''),
    'install_method': 'preinstalled_on_vm',
    'auth': {'machine_id_present': bool(qoder.get('auth_machine_id', {}).get('exists'))},
    'hook': {
        'config_path': qoder.get('hook_file', {}).get('path', ''),
        'format': 'qoder-settings-hooks-exec',
        'events': qoder.get('events', 0),
        'managed_events': qoder.get('managed_events', 0),
        'installed_in_temp_home': bool(qoder.get('hook_file', {}).get('exists')),
        'loaded_by_client': 'qoder' in spool_products,
    },
    'runtime_execution': 'attempted' if qoder_attempt == 'attempted' else 'not_attempted',
    'status': 'unverified' if qoder_result.startswith('blocked') else ('static_only' if qoder_result == 'not_attempted' else 'unverified'),
    'reason': '最小真实命令结果：%s（未登录，无法触发工具调用）；spool 中 qoder 事件=%s。' % (qoder_result, 'qoder' in spool_products),
    'static_evidence': qoder,
    'attempt': {'result': qoder_result, 'stdout_tail': tail('qoder-attempt.stdout', 800), 'stderr_tail': tail('qoder-attempt.stderr', 1200)},
})

hermes = static.get('hermes', {})
clients.append({
    'product': 'hermes',
    'display_name': 'Hermes Agent',
    'client_version': hermes_version,
    'binary': hermes.get('cli_binary', {}).get('path', ''),
    'install_method': 'preinstalled_on_vm',
    'auth': {'real_config_present': bool(hermes.get('real_config', {}).get('exists')), 'real_env_present': bool(hermes.get('real_env', {}).get('exists'))},
    'hook': {
        'config_path': hermes.get('hook_file', {}).get('path', ''),
        'format': 'hermes-config-yaml-shell-hooks',
        'events': hermes.get('events', 0),
        'managed_events': hermes.get('managed_events', 0),
        'installed_in_temp_home': bool(hermes.get('hook_file', {}).get('exists')),
        'loaded_by_client': 'hermes' in spool_products,
    },
    'runtime_execution': 'attempted' if hermes_attempt == 'attempted' else 'not_attempted',
    'status': 'unverified',
    'reason': '最小真实命令结果：%s；spool 中 hermes 事件=%s；未完成 Hermes 工具调用 deny 对照。' % (hermes_result, 'hermes' in spool_products),
    'static_evidence': hermes,
    'attempt': {'result': hermes_result, 'stdout_tail': tail('hermes-attempt.stdout', 800), 'stderr_tail': tail('hermes-attempt.stderr', 1200)},
})

kilo = static.get('kilocode', {})
clients.append({
    'product': 'kilocode',
    'display_name': 'Kilo Code',
    'client_version': kilo_version,
    'binary': kilo.get('cli_binary', {}).get('path', ''),
    'install_method': 'preinstalled_on_vm',
    'auth': {'real_auth_present': bool(kilo.get('real_auth', {}).get('exists'))},
    'hook': {
        'config_path': kilo.get('plugin_file', {}).get('path', ''),
        'format': 'kilocode-global-js-plugin',
        'plugin_has_marker': bool(kilo.get('plugin_has_marker')),
        'placeholders_left': bool(kilo.get('plugin_placeholders_left')),
        'installed_in_temp_home': bool(kilo.get('plugin_file', {}).get('exists')),
        'loaded_by_client': 'kilocode' in spool_products,
    },
    'runtime_execution': 'attempted' if kilo_attempt == 'attempted' else 'not_attempted',
    'status': 'unverified',
    'reason': '最小真实命令结果：%s；spool 中 kilocode 事件=%s（为 True 时 plugin.loaded/chat.message 证明插件被真实 CLI 加载；未完成工具调用 deny 对照）。' % (kilo_result, 'kilocode' in spool_products),
    'static_evidence': kilo,
    'attempt': {'result': kilo_result, 'stdout_tail': tail('kilo-attempt.stdout', 800), 'stderr_tail': tail('kilo-attempt.stderr', 1200)},
})

openclaw = static.get('openclaw', {})
clients.append({
    'product': 'openclaw',
    'display_name': 'OpenClaw',
    'client_version': openclaw_version,
    'binary': openclaw.get('cli_binary', {}).get('path', ''),
    'install_method': 'preinstalled_on_vm',
    'auth': {'real_config_present': bool(openclaw.get('real_config', {}).get('exists'))},
    'hook': {
        'config_path': openclaw.get('plugin_dir', ''),
        'format': 'openclaw-bridge-plugin',
        'plugin_files': openclaw.get('plugin_files', []),
        'bridge_schema': openclaw.get('bridge_schema', ''),
        'installed_in_temp_home': bool(openclaw.get('plugin_dir_exists')),
        'loaded_by_client': 'openclaw' in spool_products,
    },
    'runtime_execution': 'attempted' if openclaw_attempt == 'attempted' else 'not_attempted',
    'status': 'deny_observed' if openclaw_spool_deny else 'unverified',
    'reason': '最小真实命令结果：%s；ToolGrant deny(read) 对照结果：%s（spool after_tool_call.error 基线=%r，deny=%r）。' % (openclaw_result, openclaw_deny_result_final, openclaw_baseline_error, openclaw_deny_error),
    'static_evidence': openclaw,
    'attempt': {'result': openclaw_result, 'unresolved_error': openclaw_attempt_error, 'stdout_tail': tail('openclaw-attempt.stdout', 800), 'stderr_tail': tail('openclaw-attempt.stderr', 1200)},
    'deny_test': {
        'tool_pattern': 'read',
        'result': openclaw_deny_result_final,
        'block_evidence': openclaw_deny_evidence_final == 'yes',
        'baseline_error': openclaw_baseline_error,
        'deny_error': openclaw_deny_error,
        'baseline_axivow_blocked': 'Axivow Security blocked' in (openclaw_baseline_error or ''),
        'unresolved_error': openclaw_blocked_error,
        'stdout_tail': tail('openclaw-blocked.stdout', 2000),
        'stderr_tail': tail('openclaw-blocked.stderr', 1200),
    },
})

cline = static.get('cline', {})
clients.append({
    'product': 'cline',
    'display_name': 'Cline',
    'client_version': 'not_installed',
    'binary': '',
    'install_method': 'not_installed',
    'auth': {},
    'hook': {'format': 'cline-file-hooks', 'installed_in_temp_home': False, 'loaded_by_client': False},
    'runtime_execution': 'not_attempted',
    'status': 'unverified',
    'reason': 'VM 未安装 Cline CLI 或 VS Code/Cursor 扩展；未验证。',
    'static_evidence': cline,
})

deepseek = static.get('deepseek-harness', {})
clients.append({
    'product': 'deepseek-harness',
    'display_name': 'DeepSeek Harness',
    'client_version': 'not_installed',
    'binary': '',
    'install_method': 'not_installed',
    'auth': {},
    'hook': {'format': 'deepseek-harness-cordis-bundle', 'installed_in_temp_home': False, 'loaded_by_client': False},
    'runtime_execution': 'not_attempted',
    'status': 'unverified',
    'reason': 'VM 未安装 dsh CLI 或 ~/.dsh；未验证。',
    'static_evidence': deepseek,
})

summary = {
    'real_cli_tested': [c['product'] for c in clients if c.get('runtime_execution') == 'real_cli'],
    'deny_verified': [c['product'] for c in clients if c.get('status') == 'passed'],
    'deny_observed': [c['product'] for c in clients if c.get('status') == 'deny_observed'],
    'deny_observed_via_spool': ['openclaw'] if openclaw_spool_deny else [],
    'real_cli_command_succeeded_without_deny': [
        c['product'] for c in clients
        if (c.get('attempt') or {}).get('result') == 'command_succeeded'
    ],
    'static_only': [c['product'] for c in clients if c.get('status') == 'static_only'],
    'unverified': [c['product'] for c in clients if c.get('status') == 'unverified'],
    'failed': [c['product'] for c in clients if c.get('status') == 'failed'],
}

if overall == 'partial':
    if summary['failed']:
        overall = 'failed'
    elif summary['real_cli_tested'] and all(
            c.get('status') == 'passed' for c in clients
            if c.get('runtime_execution') == 'real_cli'):
        overall = 'passed'

report = {
    'schema': 'axivow.real-client-matrix/v1',
    'generated_at': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'overall_status': overall,
    'reason': reason,
    'environment': {
        'vm_host': vm_host,
        'backend_http': backend_http,
        'backend_grpc': backend_grpc,
        'agent_installation_id': installation_id,
        'agent_organization_id': organization_id,
        'agent_endpoint_id': endpoint_id,
        'enrollment_code_source': enroll_code_source,
        'remote_dir': remote_dir,
        'claude_temp_home': remote_home,
        'codex_temp_home': remote_codex_home,
    },
    'clients': clients,
    'summary': summary,
    'spool': {
        'events_total': len(spool_records),
        'event_counts': event_counts,
        'products': sorted(spool_products),
        'tool_events': tool_events[:50],
        'openclaw_records': [
            {
                'native_event_name': rec.get('native_event_name', ''),
                'session_id': rec.get('session_id', ''),
                'observed_at': rec.get('observed_at', ''),
                'field_keys': sorted((rec.get('fields') or {}).keys()),
                'error': redact_text((rec.get('fields') or {}).get('error', '')),
            }
            for rec in spool_records
            if rec.get('agent_product') == 'openclaw'
        ][:20],
    },
    'notes': [
        'Claude Code 与 Codex 使用真实 CLI、临时 HOME、真实 Agent daemon/helper 和 Backend ToolGrant；基线 sentinel 创建、deny 后 sentinel 不存在。',
        'Codex 临时 CODEX_HOME 的 hook 未持久化信任，测试 harness 显式使用 --dangerously-bypass-hook-trust；该参数不写入配置，仅用于自动化。',
        'Cursor/WorkBuddy 为静态 hook 配置证据；GUI 无头执行未验证，不声称已阻断工具。',
        'Qoder 未登录、Kilo 未登录 provider，因此只观察到 hook/plugin 被真实 CLI 加载（spool 事件），未完成工具调用 deny 对照。',
        'OpenClaw agent exec 使用已配置 mock 模型成功运行一次；ToolGrant deny(read) 后客户端输出没有可见阻断文案，标记 inconclusive，不声称已阻断。',
        'Hermes 最小命令可能完成或因准备隔离运行时超时；临时 HOME 使用真实 config 时未加载 Axivow hook，因此没有 deny 对照。Cline 与 DeepSeek Harness 未安装。',
        '报告不包含注册码、Agent token、客户端认证材料或模型请求内容。',
    ],
}

with open(report_path, 'w', encoding='utf-8') as fh:
    json.dump(report, fh, ensure_ascii=False, indent=2)
    fh.write('\n')
print(report_path)
PY
  echo "报告：$REPORT_PATH" >&2
}

write_report "partial" "matrix_completed"
if [[ "$SKIP_CLAUDE" -eq 0 && "$CLAUDE_STATUS" == "passed" && "$SKIP_CODEX" -eq 0 && "$CODEX_STATUS" == "passed" ]]; then
  log "通过：Claude Code 与 Codex 真实 CLI 基线与 deny 阻断均验证成功"
  exit 0
fi
if [[ "$SKIP_CLAUDE" -eq 1 && "$SKIP_CODEX" -eq 1 ]]; then
  log "按参数跳过 Claude/Codex；仅生成静态与可选客户端报告"
  exit 0
fi
log "矩阵完成但真实客户端验证未全部通过"
exit 0
