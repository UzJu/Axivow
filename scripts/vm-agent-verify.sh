#!/usr/bin/env bash
# Axivow Agent 端点验证器（L2，只读检查 + 可选 purge 恢复验证）。
#
# 依次检查：
#   1. SSH 连通性与远端 OS；
#   2. axivow-agent version（可选 --expect-version 断言升级/回滚后的版本）；
#   3. 守护进程/服务运行；
#   4. Hook 健康路径（真实执行 hook 子命令并校验 JSON）；
#   5. helper 进程；
#   6. kill -9 后是否在限定时间内自动重启；
#   7. 健康快照文件存在且 schema 为 axivow.agent_health/v1；
#   8. --purge 时：purge 后服务/单元移除、默认路由与 DNS 恢复。
#
# 本脚本只做检查，不安装、不写 Axivow 配置。密码只从 AXIVOW_VM_PASSWORD
# 环境变量（配合 sshpass）或 ssh-agent/密钥读取，脚本内不得出现明文。
# 凭据与主机信息维护在 CLAUDE.local.md，不写入仓库。
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

HOST="${AXIVOW_VM_HOST:-}"
USER_NAME="${AXIVOW_VM_USER:-}"
PORT="${AXIVOW_VM_PORT:-}"
CONFIG_FILE=""
OUT_DIR="${AXIVOW_VM_OUT_DIR:-}"
AGENT_CONFIG="${AXIVOW_VM_AGENT_CONFIG:-}"
BINARY="${AXIVOW_VM_BINARY:-}"
HEALTH_FILE="${AXIVOW_VM_HEALTH_FILE:-}"
SERVICE_LABEL="${AXIVOW_VM_SERVICE_LABEL:-}"
SERVICE_UNIT="${AXIVOW_VM_SERVICE_UNIT:-}"
HELPER_PATTERN="${AXIVOW_VM_HELPER_PATTERN:-}"
RESTART_TIMEOUT="${AXIVOW_VM_RESTART_TIMEOUT:-}"
NETWORK_PROBE_URL="${AXIVOW_VM_NETWORK_PROBE_URL:-}"
EXPECT_VERSION="${AXIVOW_VM_EXPECT_VERSION:-}"
RUN_PURGE=0
EXTRA_SSH_OPTS=()

usage() {
	cat <<'EOF'
用法: scripts/vm-agent-verify.sh --host HOST --user USER [选项]

只检查已安装的 Axivow Agent，不执行安装。主机/用户名也可由
AXIVOW_VM_HOST / AXIVOW_VM_USER 提供；密码只允许放在 AXIVOW_VM_PASSWORD
（需要 sshpass）或 ssh-agent/密钥中。

  --host HOST                 远端主机（或 AXIVOW_VM_HOST）
  --user USER                 SSH 用户（或 AXIVOW_VM_USER）
  --port PORT                 SSH 端口，默认 22
  --config FILE               可选 YAML（host/user/port/agent_config/binary/
                              health_file/service_label/service_unit/
                              helper_pattern/restart_timeout_seconds/
                              expect_version）
  --agent-config PATH         远端 /etc/axivow/agent.yaml 路径
  --binary PATH               远端 axivow-agent 路径（默认自动探测）
  --health-file PATH          覆盖健康快照路径
  --service-label LABEL       macOS LaunchDaemon 标签
  --service-unit UNIT         Linux systemd 单元
  --helper-pattern PATTERN    helper 进程匹配串
  --restart-timeout SECONDS   kill -9 后等待重启的秒数，默认 60
  --network-probe-url URL     purge 后额外 curl 探测的 URL（可选）
  --expect-version VERSION    断言 axivow-agent version 等于该版本（升级/回滚后核对）
  --purge                     执行真实 purge 并检查服务/单元/网络恢复
  --ssh-opt OPT               追加 ssh 选项（可重复）
  --output-dir DIR            JSON 报告目录，默认 /tmp/axivow-vm-verify-<time>
  -h, --help                  显示帮助

退出码: 0 全部通过；1 存在 fail；2 无 fail 但存在 unknown；3 参数/环境错误。
EOF
}

fail_usage() {
	echo "$1" >&2
	usage >&2
	exit 3
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--host)
		[ "$#" -ge 2 ] || fail_usage "--host 需要参数"
		HOST="$2"
		shift 2
		;;
	--host=*)
		HOST="${1#*=}"
		shift
		;;
	--user)
		[ "$#" -ge 2 ] || fail_usage "--user 需要参数"
		USER_NAME="$2"
		shift 2
		;;
	--user=*)
		USER_NAME="${1#*=}"
		shift
		;;
	--port)
		[ "$#" -ge 2 ] || fail_usage "--port 需要参数"
		PORT="$2"
		shift 2
		;;
	--port=*)
		PORT="${1#*=}"
		shift
		;;
	--config)
		[ "$#" -ge 2 ] || fail_usage "--config 需要参数"
		CONFIG_FILE="$2"
		shift 2
		;;
	--config=*)
		CONFIG_FILE="${1#*=}"
		shift
		;;
	--agent-config)
		[ "$#" -ge 2 ] || fail_usage "--agent-config 需要参数"
		AGENT_CONFIG="$2"
		shift 2
		;;
	--agent-config=*)
		AGENT_CONFIG="${1#*=}"
		shift
		;;
	--binary)
		[ "$#" -ge 2 ] || fail_usage "--binary 需要参数"
		BINARY="$2"
		shift 2
		;;
	--binary=*)
		BINARY="${1#*=}"
		shift
		;;
	--health-file)
		[ "$#" -ge 2 ] || fail_usage "--health-file 需要参数"
		HEALTH_FILE="$2"
		shift 2
		;;
	--health-file=*)
		HEALTH_FILE="${1#*=}"
		shift
		;;
	--service-label)
		[ "$#" -ge 2 ] || fail_usage "--service-label 需要参数"
		SERVICE_LABEL="$2"
		shift 2
		;;
	--service-unit)
		[ "$#" -ge 2 ] || fail_usage "--service-unit 需要参数"
		SERVICE_UNIT="$2"
		shift 2
		;;
	--helper-pattern)
		[ "$#" -ge 2 ] || fail_usage "--helper-pattern 需要参数"
		HELPER_PATTERN="$2"
		shift 2
		;;
	--restart-timeout)
		[ "$#" -ge 2 ] || fail_usage "--restart-timeout 需要参数"
		RESTART_TIMEOUT="$2"
		shift 2
		;;
	--network-probe-url)
		[ "$#" -ge 2 ] || fail_usage "--network-probe-url 需要参数"
		NETWORK_PROBE_URL="$2"
		shift 2
		;;
	--expect-version)
		[ "$#" -ge 2 ] || fail_usage "--expect-version 需要参数"
		EXPECT_VERSION="$2"
		[ -n "$EXPECT_VERSION" ] || fail_usage "--expect-version 不能为空"
		shift 2
		;;
	--expect-version=*)
		EXPECT_VERSION="${1#*=}"
		[ -n "$EXPECT_VERSION" ] || fail_usage "--expect-version 不能为空"
		shift
		;;
	--purge)
		RUN_PURGE=1
		shift
		;;
	--ssh-opt)
		[ "$#" -ge 2 ] || fail_usage "--ssh-opt 需要参数"
		EXTRA_SSH_OPTS+=("$2")
		shift 2
		;;
	--ssh-opt=*)
		EXTRA_SSH_OPTS+=("${1#*=}")
		shift
		;;
	--output-dir)
		[ "$#" -ge 2 ] || fail_usage "--output-dir 需要参数"
		OUT_DIR="$2"
		shift 2
		;;
	--output-dir=*)
		OUT_DIR="${1#*=}"
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		fail_usage "未知参数: $1"
		;;
	esac
done

# YAML 子集读取：只接受顶层/缩进的 key: value，不修改文件。
config_get() {
	[ -n "$CONFIG_FILE" ] && [ -f "$CONFIG_FILE" ] || return 0
	awk -v key="$1" '
		$0 ~ "^[[:space:]]*" key "[[:space:]]*:" {
			sub("^[[:space:]]*" key "[[:space:]]*:[[:space:]]*", "")
			sub("[[:space:]]+#.*$", "")
			gsub(/^["\047]|["\047][[:space:]]*$/, "")
			print; exit
		}' "$CONFIG_FILE"
}

if [ -n "$CONFIG_FILE" ] && [ ! -f "$CONFIG_FILE" ]; then
	echo "提示: 配置文件 $CONFIG_FILE 不存在，改用环境变量/CLI 参数" >&2
fi
[ -n "$HOST" ] || HOST="$(config_get host)"
[ -n "$USER_NAME" ] || USER_NAME="$(config_get user)"
[ -n "$PORT" ] || PORT="$(config_get port)"
[ -n "$PORT" ] || PORT="$(config_get ssh_port)"
[ -n "$AGENT_CONFIG" ] || AGENT_CONFIG="$(config_get agent_config)"
[ -n "$BINARY" ] || BINARY="$(config_get binary)"
[ -n "$HEALTH_FILE" ] || HEALTH_FILE="$(config_get health_file)"
[ -n "$SERVICE_LABEL" ] || SERVICE_LABEL="$(config_get service_label)"
[ -n "$SERVICE_UNIT" ] || SERVICE_UNIT="$(config_get service_unit)"
[ -n "$HELPER_PATTERN" ] || HELPER_PATTERN="$(config_get helper_pattern)"
	[ -n "$RESTART_TIMEOUT" ] || RESTART_TIMEOUT="$(config_get restart_timeout_seconds)"
	[ -n "$NETWORK_PROBE_URL" ] || NETWORK_PROBE_URL="$(config_get network_probe_url)"
	[ -n "$EXPECT_VERSION" ] || EXPECT_VERSION="$(config_get expect_version)"

PORT="${PORT:-22}"
AGENT_CONFIG="${AGENT_CONFIG:-/etc/axivow/agent.yaml}"
SERVICE_LABEL="${SERVICE_LABEL:-com.axivow.agent}"
SERVICE_UNIT="${SERVICE_UNIT:-axivow-agent.service}"
HELPER_PATTERN="${HELPER_PATTERN:-axivow-agent helper}"
RESTART_TIMEOUT="${RESTART_TIMEOUT:-60}"

[ -n "$HOST" ] || fail_usage "缺少 --host 或 AXIVOW_VM_HOST"
[ -n "$USER_NAME" ] || fail_usage "缺少 --user 或 AXIVOW_VM_USER"
case "$RESTART_TIMEOUT" in
'' | *[!0-9]*) fail_usage "--restart-timeout 必须是整数秒" ;;
esac
[ "$RESTART_TIMEOUT" -gt 0 ] || fail_usage "--restart-timeout 必须 > 0"

STAMP="$(date -u +%Y%m%dT%H%M%SZ)-$$"
OUT_DIR="${OUT_DIR:-/tmp/axivow-vm-verify-$STAMP}"
mkdir -p "$OUT_DIR" || exit 3
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
STEPS_FILE="$OUT_DIR/steps.jsonl"
REPORT_FILE="$OUT_DIR/report.json"
: >"$STEPS_FILE"

json_escape() {
	local s="$1"
	s="${s//\\/\\\\}"
	s="${s//\"/\\\"}"
	s="${s//$'\n'/ }"
	s="${s//$'\r'/ }"
	s="${s//$'\t'/ }"
	printf '%s' "$s"
}

FAILS=0
UNKNOWNS=0
record() { # status name detail
	local status="$1" name="$2" detail="${3:-}"
	printf '{"check":"%s","status":"%s","detail":"%s"}\n' \
		"$(json_escape "$name")" "$status" "$(json_escape "$detail")" >>"$STEPS_FILE"
	printf '[%-7s] %-26s %s\n' "$status" "$name" "$detail"
	case "$status" in
	fail) FAILS=$((FAILS + 1)) ;;
	unknown) UNKNOWNS=$((UNKNOWNS + 1)) ;;
	esac
}

SSH_BASE=(ssh -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10 -o ServerAliveInterval=15)
if [ -z "${AXIVOW_VM_PASSWORD:-}" ]; then
	SSH_BASE+=(-o BatchMode=yes)
fi
SSH_BASE+=(-p "$PORT")
if [ -n "${AXIVOW_VM_SSH_OPTS:-}" ]; then
	# shellcheck disable=SC2206
	read -r -a EXTRA_ENV_OPTS <<<"$AXIVOW_VM_SSH_OPTS"
	SSH_BASE+=("${EXTRA_ENV_OPTS[@]}")
fi
if [ "${#EXTRA_SSH_OPTS[@]}" -gt 0 ]; then
	SSH_BASE+=("${EXTRA_SSH_OPTS[@]}")
fi
if [ -n "${AXIVOW_VM_PASSWORD:-}" ]; then
	if ! command -v sshpass >/dev/null 2>&1; then
		fail_usage "AXIVOW_VM_PASSWORD 已设置，但本机没有 sshpass"
	fi
	export SSHPASS="$AXIVOW_VM_PASSWORD"
	SSH_CMD=(sshpass -e "${SSH_BASE[@]}")
else
	SSH_CMD=("${SSH_BASE[@]}")
fi
TARGET="$USER_NAME@$HOST"

run_remote() {
	"${SSH_CMD[@]}" "$TARGET" "$1" 2>&1
}

OS_NAME="$(run_remote "uname -s 2>/dev/null")"
SSH_RC=$?
if [ $SSH_RC -ne 0 ]; then
	record fail ssh-connect "无法连接 $TARGET: $(printf '%s' "$OS_NAME" | head -c 240)"
	OS_NAME=""
else
	record pass ssh-connect "$TARGET ($(printf '%s' "$OS_NAME" | tr -d '\r'))"
fi

SUDO=""
if [ -n "$OS_NAME" ] && run_remote "sudo -n true" >/dev/null 2>&1; then
	SUDO="sudo -n"
fi

check_version() {
	if [ -z "$BINARY" ]; then
		BINARY="$(run_remote 'for p in "$(command -v axivow-agent 2>/dev/null)" /usr/local/bin/axivow-agent /opt/axivow/bin/axivow-agent; do [ -n "$p" ] && [ -x "$p" ] && { echo "$p"; exit 0; }; done; exit 1')"
	fi
	if [ -z "$BINARY" ]; then
		record fail version "未找到 axivow-agent 可执行文件"
		return
	fi
	local out line ver
	out="$("${SSH_CMD[@]}" "$TARGET" "'$BINARY' version" 2>&1)"
	rc=$?
	if [ $rc -ne 0 ]; then
		record fail version "$BINARY version 退出 $rc: $(printf '%s' "$out" | head -c 240)"
		return
	fi
	line="$(printf '%s' "$out" | tr -d '\r' | head -n 1)"
	case "$line" in
	"Axivow Agent "*)
		if [ -z "$EXPECT_VERSION" ]; then
			record pass version "$line"
			return
		fi
		ver="$(printf '%s' "${line#Axivow Agent }" | tr -d '[:space:]')"
		if [ "$ver" = "$EXPECT_VERSION" ]; then
			record pass version "$line（匹配期望 $EXPECT_VERSION）"
		else
			record fail version "$line ≠ 期望版本 $EXPECT_VERSION"
		fi
		;;
	*) record fail version "版本输出不含 Axivow Agent: $(printf '%s' "$out" | head -c 240)" ;;
	esac
}

check_service() {
	local rc detail
	case "$OS_NAME" in
	Darwin)
		run_remote "$SUDO launchctl print system/$SERVICE_LABEL >/dev/null 2>&1"
		rc=$?
		if [ $rc -eq 0 ]; then
			record pass service "$SERVICE_LABEL 已加载"
		else
			record fail service "$SERVICE_LABEL 未加载（launchctl print 退出 $rc）"
		fi
		;;
	Linux)
		run_remote "systemctl is-active --quiet '$SERVICE_UNIT'"
		rc=$?
		if [ $rc -eq 0 ]; then
			record pass service "$SERVICE_UNIT active"
		else
			record fail service "$SERVICE_UNIT 非 active（退出 $rc）"
		fi
		;;
	*)
		record unknown service "不支持的远端 OS: $OS_NAME"
		return
		;;
	esac
	run_remote "pgrep -f 'axivow-agent' >/dev/null 2>&1"
	if [ $? -ne 0 ]; then
		record fail service-process "未发现 axivow-agent 进程"
	else
		record pass service-process "axivow-agent 进程存在"
	fi
}

check_hook_health() {
	local payload out rc
	payload='{"hook_event_name":"PreToolUse","session_id":"vm-verify","tool_name":"Read","tool_input":{}}'
	out="$("${SSH_CMD[@]}" "$TARGET" "printf '%s' '$payload' | '$BINARY' hook --agent claude-code --event PreToolUse --config '$AGENT_CONFIG'" 2>/dev/null)"
	rc=$?
	if [ $rc -ne 0 ]; then
		record fail hook-health "hook 子命令退出 $rc: $(printf '%s' "$out" | head -c 240)"
		return
	fi
	case "$out" in
	*"{"*"}"*) ;;
	*)
		record fail hook-health "hook 输出不是 JSON 对象: $(printf '%s' "$out" | head -c 240)"
		return
		;;
	esac
	if command -v python3 >/dev/null 2>&1; then
		if ! printf '%s' "$out" | python3 -c 'import json,sys; json.load(sys.stdin)' >/dev/null 2>&1; then
			record fail hook-health "hook 输出 JSON 解析失败: $(printf '%s' "$out" | head -c 240)"
			return
		fi
	fi
	record pass hook-health "PreToolUse hook 返回合法 JSON（退出 0）"
}

check_helper() {
	run_remote "pgrep -f '$HELPER_PATTERN' >/dev/null 2>&1"
	if [ $? -eq 0 ]; then
		record pass helper "匹配到 '$HELPER_PATTERN'"
	else
		record unknown helper "未发现 helper 进程（可能按需启动/已空闲退出；hook 路径已单独验证）"
	fi
}

daemon_pid() {
	case "$OS_NAME" in
	Darwin)
		run_remote "$SUDO launchctl print system/$SERVICE_LABEL 2>/dev/null | awk '/pid = /{print \$3; exit}'" | tr -d '\r'
		;;
	Linux)
		run_remote "systemctl show -p MainPID --value '$SERVICE_UNIT' 2>/dev/null" | tr -d '\r '
		;;
	esac
}

check_kill9_restart() {
	local pid new deadline
	pid="$(daemon_pid)"
	if [ -z "$pid" ] || [ "$pid" = "0" ]; then
		record fail kill9-restart "无法获取守护进程 PID"
		return
	fi
	run_remote "$SUDO kill -9 '$pid'"
	if [ $? -ne 0 ]; then
		record fail kill9-restart "kill -9 $pid 失败（需要权限）"
		return
	fi
	deadline=$(($(date +%s) + RESTART_TIMEOUT))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		sleep 2
		new="$(daemon_pid)"
		if [ -n "$new" ] && [ "$new" != "0" ] && [ "$new" != "$pid" ]; then
			record pass kill9-restart "PID $pid → $new（$((deadline - $(date +%s)))s 内）"
			return
		fi
	done
	record fail kill9-restart "kill -9 $pid 后 ${RESTART_TIMEOUT}s 内未恢复"
}

check_health_snapshot() {
	local path="$HEALTH_FILE" json
	if [ -z "$path" ]; then
		path="$(run_remote "$SUDO awk -F: '/^[[:space:]]*health_file:/{gsub(/[[:space:]\"\047]/,\"\",\$2); print \$2; exit}' '$AGENT_CONFIG' 2>/dev/null" | tr -d '\r')"
	fi
	path="${path:-/var/lib/axivow/health.json}"
	json="$(run_remote "$SUDO cat '$path' 2>/dev/null")"
	if [ -z "$json" ]; then
		record fail health-snapshot "健康快照不存在或不可读: $path"
		return
	fi
	if command -v python3 >/dev/null 2>&1; then
		if ! printf '%s' "$json" | python3 -c '
import json, sys
d = json.load(sys.stdin)
assert d.get("schema") == "axivow.agent_health/v1", "schema 不匹配"
assert isinstance(d.get("pid"), int) and d["pid"] > 0, "pid 非法"
assert d.get("collected_at"), "collected_at 为空"
assert isinstance(d.get("counters"), dict), "counters 缺失"
' >/dev/null 2>&1; then
			record fail health-snapshot "$path schema 校验失败"
			return
		fi
	else
		case "$json" in
		*'"schema"'*'"axivow.agent_health/v1"'*) ;;
		*)
			record fail health-snapshot "$path schema 不匹配（本机无 python3，改用文本检查）"
			return
			;;
		esac
		case "$json" in
		*'"pid"'*'"counters"'*) ;;
		*)
			record fail health-snapshot "$path 缺少 pid/counters"
			return
			;;
		esac
	fi
	record pass health-snapshot "$path schema=axivow.agent_health/v1"
}

check_purge_recovery() {
	if [ "$RUN_PURGE" -ne 1 ]; then
		record skip purge "未执行（--purge 会移除 Agent；需要时显式开启）"
		return
	fi
	local rc detail
	run_remote "$SUDO '$BINARY' purge --config '$AGENT_CONFIG'" >"$OUT_DIR/purge.log" 2>&1
	rc=$?
	if [ $rc -ne 0 ]; then
		record fail purge "purge 退出 $rc，详见 $OUT_DIR/purge.log"
		return
	fi
	record pass purge "purge 完成"

	case "$OS_NAME" in
	Darwin)
		run_remote "$SUDO launchctl print system/$SERVICE_LABEL >/dev/null 2>&1"
		rc=$?
		detail="launchctl print 退出 $rc"
		;;
	Linux)
		run_remote "systemctl is-active --quiet '$SERVICE_UNIT'"
		rc=$?
		detail="systemctl is-active 退出 $rc"
		;;
	esac
	if [ "$rc" -eq 0 ]; then
		record fail purge-service "purge 后服务仍存在（$detail）"
	else
		record pass purge-service "purge 后服务已停止/移除"
	fi

	local remaining
	remaining="$(run_remote "for p in /Library/LaunchDaemons/$SERVICE_LABEL.plist /etc/systemd/system/$SERVICE_UNIT /etc/axivow/agent.yaml; do [ -e \"\$p\" ] && echo \"\$p\"; done" | tr -d '\r')"
	if [ -n "$remaining" ]; then
		record fail purge-unit "purge 后仍有文件: $(printf '%s' "$remaining" | tr '\n' ' ')"
	else
		record pass purge-unit "服务单元与配置文件已移除"
	fi

	local route_ok=0 dns_ok=0
	case "$OS_NAME" in
	Darwin)
		run_remote "route -n get default >/dev/null 2>&1" && route_ok=1
		run_remote "dscacheutil -q host -a name localhost >/dev/null 2>&1" && dns_ok=1
		;;
	Linux)
		run_remote "ip route show default | grep -q default" && route_ok=1
		run_remote "getent hosts localhost >/dev/null 2>&1" && dns_ok=1
		;;
	esac
	detail="default_route=$route_ok dns=$dns_ok"
	if [ "$route_ok" -eq 1 ] && [ "$dns_ok" -eq 1 ]; then
		if [ -n "$NETWORK_PROBE_URL" ]; then
			if run_remote "curl -fsS --max-time 5 '$NETWORK_PROBE_URL' >/dev/null 2>&1"; then
				detail="$detail probe=ok"
			else
				detail="$detail probe=fail"
				record fail purge-network "网络探测失败: $detail"
				return
			fi
		fi
		record pass purge-network "$detail"
	else
		record fail purge-network "网络未恢复: $detail"
	fi
}

if [ -n "$OS_NAME" ]; then
	check_version
	check_service
	check_hook_health
	check_helper
	check_kill9_restart
	check_health_snapshot
	check_purge_recovery
fi

GENERATED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
CHECKS_JSON="$(awk 'BEGIN{ORS=""} NR>1{print ",\n"} {print}' "$STEPS_FILE")"
cat >"$REPORT_FILE" <<EOF
{
  "schema": "axivow.vm_agent_verify/v1",
  "generated_at": "$GENERATED_AT",
  "host": "$(json_escape "$HOST")",
  "user": "$(json_escape "$USER_NAME")",
  "os": "$(json_escape "$OS_NAME")",
  "failures": $FAILS,
  "unknowns": $UNKNOWNS,
  "checks": [
$CHECKS_JSON
  ]
}
EOF
printf '报告: %s\n' "$REPORT_FILE"
printf '结果: failures=%d unknowns=%d\n' "$FAILS" "$UNKNOWNS"

if [ "$FAILS" -gt 0 ]; then
	exit 1
fi
if [ "$UNKNOWNS" -gt 0 ]; then
	exit 2
fi
exit 0
