#!/usr/bin/env bash
# 在 privileged Linux 容器内验证 Axivow Agent 的 nftables egress 实现。
#
# 验证内容：
#   1. GOOS=linux GOARCH=amd64 构建 Agent 二进制；
#   2. 用 Agent 的 egress.Compile + egress.Apply 真实写入 inet axivow_egress；
#   3. nft list 能看到规则，拒绝规则真实阻断目标 IP:端口，loopback 仍可用；
#   4. default_action=deny 的兜底 drop 生效且保护 loopback；
#   5. 非 root、以及 root 但无 NET_ADMIN 时返回权限错误，不伪报成功；
#   6. egress.Restore 后表消失、连通性恢复；
#   7. 输出 JSON 报告。
#
# 所有 nftables 修改都发生在容器自己的 network namespace，不会触碰宿主防火墙。
# 详细说明见 test/vm/linux-egress/README.md。
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

IMAGE="ubuntu:24.04"
KEEP=0
OUT_DIR=""

usage() {
	cat <<'EOF'
用法: scripts/linux-egress-verify.sh [--image IMAGE] [--output-dir DIR] [--keep]

在 privileged Linux 容器内验证 Axivow Agent 的 nftables egress 实现。
  --image IMAGE     容器镜像，默认 ubuntu:24.04（需能用 apt-get/apk 安装
                    nftables、curl、iproute2；Docker Hub 不可达时可指定镜像源）
  --output-dir DIR  JSON 报告与二进制输出目录，默认 /tmp/axivow-linux-egress-report-<time>
  --keep            保留临时工作目录、容器与临时镜像，便于排查
  -h, --help        显示帮助
EOF
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--image)
		[ "$#" -ge 2 ] || { echo "--image 需要参数" >&2; exit 3; }
		IMAGE="$2"
		shift 2
		;;
	--image=*)
		IMAGE="${1#*=}"
		shift
		;;
	--output-dir)
		[ "$#" -ge 2 ] || { echo "--output-dir 需要参数" >&2; exit 3; }
		OUT_DIR="$2"
		shift 2
		;;
	--output-dir=*)
		OUT_DIR="${1#*=}"
		shift
		;;
	--keep)
		KEEP=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "未知参数: $1" >&2
		usage >&2
		exit 3
		;;
	esac
done

STAMP="$(date +%Y%m%d-%H%M%S)-$$"
OUT_DIR="${OUT_DIR:-/tmp/axivow-linux-egress-report-$STAMP}"
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/axivow-linux-egress-work.XXXXXX")"
STEPS_FILE="$OUT_DIR/steps.jsonl"
REPORT_FILE="$OUT_DIR/report.json"
: >"$STEPS_FILE"

CONTAINER="axivow-egress-verify-$STAMP"
NOADMIN_IMAGE="axivow-egress-verify:$STAMP"
CONTAINER_CREATED=0
NOADMIN_IMAGE_CREATED=0

PASSED=0
FAILED=0
BLOCKED=0
SKIPPED=0

DOCKER_VERSION="unknown"
DOCKER_KERNEL="unknown"
DOCKER_ARCH="unknown"
NFT_VERSION="unknown"
CONTAINER_KERNEL="unknown"
ETH_IP=""
NET_ADMIN=0

VM_COMMANDS_TEXT='# 在真实 Linux VM（root）上执行的等价命令：
# 1) 安装依赖
sudo apt-get update && sudo apt-get install -y nftables curl iproute2
# 2) 部署本脚本构建出的两个二进制
sudo install -m 0755 axivow-agent-linux-amd64 /opt/axivow/axivow-agent
sudo install -m 0755 axivow-egress-probe-linux-amd64 /opt/axivow/axivow-egress-probe
# 3) 准备 plan.json（把 <target-ip> 换成 VM 能访问但应被阻断的地址）
printf "%s" "{\"enabled\":true,\"default_action\":\"allow\",\"rules\":[{\"cidr\":\"<target-ip>\",\"port\":8080,\"protocol\":\"tcp\",\"action\":\"deny\",\"comment\":\"verify\"}]}" > /tmp/plan.json
# 4) 应用并检查
sudo /opt/axivow/axivow-egress-probe apply < /tmp/plan.json
sudo nft list table inet axivow_egress
curl -sS --max-time 3 http://<target-ip>:8080/    # 预期超时/失败
curl -sS --max-time 3 http://127.0.0.1:<port>/    # 预期 loopback 仍可用
# 5) 清理
sudo /opt/axivow/axivow-egress-probe restore
sudo nft list table inet axivow_egress            # 预期 No such file or directory'

log() { printf '==> %s\n' "$*"; }

excerpt() { printf '%s' "$1" | tail -c 1500; }

record_step() {
	local name="$1" status="$2" detail="$3" excerpt_text="${4:-}"
	jq -nc \
		--arg name "$name" \
		--arg status "$status" \
		--arg detail "$detail" \
		--arg excerpt "$excerpt_text" \
		'{name:$name,status:$status,detail:$detail,output_excerpt:$excerpt}' >>"$STEPS_FILE"
	case "$status" in
	pass) PASSED=$((PASSED + 1)) ;;
	fail) FAILED=$((FAILED + 1)) ;;
	blocked) BLOCKED=$((BLOCKED + 1)) ;;
	skip) SKIPPED=$((SKIPPED + 1)) ;;
	esac
	log "[$status] $name: $detail"
}

cleanup() {
	if [ "$CONTAINER_CREATED" -eq 1 ]; then
		docker exec "$CONTAINER" nft delete table inet axivow_egress >/dev/null 2>&1 || true
		docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	fi
	if [ "$NOADMIN_IMAGE_CREATED" -eq 1 ] && [ "$KEEP" -eq 0 ]; then
		docker rmi -f "$NOADMIN_IMAGE" >/dev/null 2>&1 || true
	fi
	if [ "$KEEP" -eq 0 ]; then
		rm -rf "$WORK_DIR"
	else
		log "保留工作目录: $WORK_DIR"
	fi
}
trap cleanup EXIT

finish_report() {
	local overall="pass" net_admin_json="false" vm_commands_json
	if [ "$FAILED" -gt 0 ]; then
		overall="fail"
	elif [ "$BLOCKED" -gt 0 ]; then
		overall="blocked"
	fi
	if [ "$NET_ADMIN" -eq 1 ]; then net_admin_json="true"; fi
	vm_commands_json="$(printf '%s\n' "$VM_COMMANDS_TEXT" | jq -R -s 'split("\n") | map(select(length > 0))')"

	jq -n \
		--arg schema "axivow.linux-egress-verify/v1" \
		--arg generated_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
		--arg overall "$overall" \
		--arg image "$IMAGE" \
		--arg docker_version "$DOCKER_VERSION" \
		--arg docker_kernel "$DOCKER_KERNEL" \
		--arg docker_arch "$DOCKER_ARCH" \
		--arg container_kernel "$CONTAINER_KERNEL" \
		--arg nft_version "$NFT_VERSION" \
		--arg eth_ip "$ETH_IP" \
		--argjson net_admin "$net_admin_json" \
		--argjson vm_commands "$vm_commands_json" \
		--slurpfile steps "$STEPS_FILE" \
		'{
			schema: $schema,
			generated_at: $generated_at,
			scope: {
				verified: "linux nftables（privileged container）",
				windows: "未验证：本脚本只覆盖 Linux nftables 实现，Windows netsh 未测试",
				darwin: "未覆盖：macOS pf 适配器不在本次范围"
			},
			environment: {
				image: $image,
				docker_server: $docker_version,
				docker_kernel: $docker_kernel,
				docker_arch: $docker_arch,
				container_kernel: $container_kernel,
				nft_version: $nft_version,
				net_admin: $net_admin,
				eth_ip: $eth_ip
			},
			summary: {
				passed: ([$steps[] | select(.status == "pass")] | length),
				failed: ([$steps[] | select(.status == "fail")] | length),
				blocked: ([$steps[] | select(.status == "blocked")] | length),
				skipped: ([$steps[] | select(.status == "skip")] | length)
			},
			overall: $overall,
			blockers: [$steps[] | select(.status == "blocked") | .detail],
			vm_fallback_commands: $vm_commands,
			steps: $steps
		}' >"$REPORT_FILE"

	log "JSON 报告: $REPORT_FILE"
	log "结果: $overall (pass=$PASSED fail=$FAILED blocked=$BLOCKED skip=$SKIPPED)"
	if [ "$overall" = "blocked" ]; then
		log "当前环境无法完成 nftables 验证（blocker），真实 Linux VM 上可执行:"
		printf '%s\n' "$VM_COMMANDS_TEXT"
	fi
	case "$overall" in
	pass) exit 0 ;;
	fail) exit 1 ;;
	*) exit 2 ;;
	esac
}

# ---------------------------------------------------------------- Docker 预检
if ! command -v docker >/dev/null 2>&1; then
	record_step docker_preflight blocked "未找到 docker 命令"
	finish_report
fi
if ! docker info >/dev/null 2>&1; then
	record_step docker_preflight blocked "Docker daemon 不可用"
	finish_report
fi
DOCKER_VERSION="$(docker version --format '{{.Server.Version}}' 2>/dev/null || echo unknown)"
DOCKER_KERNEL="$(docker info --format '{{.KernelVersion}}' 2>/dev/null || echo unknown)"
DOCKER_ARCH="$(docker info --format '{{.Architecture}}' 2>/dev/null || echo unknown)"
record_step docker_preflight pass "Docker $DOCKER_VERSION, kernel $DOCKER_KERNEL, arch $DOCKER_ARCH"

# ---------------------------------------------------------------- 构建二进制
log "构建 linux/amd64 Agent（GOOS=linux GOARCH=amd64）"
BUILD_LOG="$OUT_DIR/build-agent.log"
if (
	cd "$REPO_ROOT" &&
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
			-o "$OUT_DIR/axivow-agent-linux-amd64" ./agent/cmd/axivow-agent
) >"$BUILD_LOG" 2>&1; then
	AGENT_SIZE="$(wc -c <"$OUT_DIR/axivow-agent-linux-amd64" | tr -d ' ')"
	record_step build_agent pass "构建成功，$AGENT_SIZE bytes"
else
	record_step build_agent fail "Agent 构建失败" "$(tail -c 1500 "$BUILD_LOG")"
	finish_report
fi

log "构建 egress 探针（直接调用 agent/internal/platform/egress）"
mkdir -p "$WORK_DIR/probe"
cp "$REPO_ROOT/test/vm/linux-egress/egress-probe.go.tmpl" "$WORK_DIR/probe/main.go"
cat >"$WORK_DIR/overlay.json" <<EOF
{"Replace":{"$REPO_ROOT/agent/axivow-egress-probe/main.go":"$WORK_DIR/probe/main.go"}}
EOF
PROBE_LOG="$OUT_DIR/build-probe.log"
if (
	cd "$REPO_ROOT" &&
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -overlay "$WORK_DIR/overlay.json" -trimpath \
			-o "$OUT_DIR/axivow-egress-probe-linux-amd64" ./agent/axivow-egress-probe
) >"$PROBE_LOG" 2>&1; then
	PROBE_SIZE="$(wc -c <"$OUT_DIR/axivow-egress-probe-linux-amd64" | tr -d ' ')"
	record_step build_probe pass "构建成功，$PROBE_SIZE bytes（go build -overlay）"
else
	record_step build_probe fail "探针构建失败" "$(tail -c 1500 "$PROBE_LOG")"
	finish_report
fi

# ---------------------------------------------------------------- 启动容器
log "启动 privileged 容器（$IMAGE）"
START_LOG="$OUT_DIR/container-start.log"
if docker run -d --name "$CONTAINER" --privileged --entrypoint sleep "$IMAGE" infinity >"$START_LOG" 2>&1; then
	CONTAINER_CREATED=1
	record_step container_start pass "已启动容器 $CONTAINER"
else
	record_step container_start blocked "无法启动 privileged 容器（镜像 $IMAGE）" "$(tail -c 1500 "$START_LOG")"
	finish_report
fi

log "安装容器依赖（nftables/curl/iproute2）"
INSTALL_LOG="$OUT_DIR/container-install.log"
if docker exec "$CONTAINER" sh -c 'set -e
	if command -v apt-get >/dev/null 2>&1; then
		apt-get update -qq
		DEBIAN_FRONTEND=noninteractive apt-get install -y -qq nftables curl iproute2
	elif command -v apk >/dev/null 2>&1; then
		apk add --no-cache nftables curl iproute2
	else
		echo "镜像内没有 apt-get 或 apk" >&2
		exit 1
	fi' >"$INSTALL_LOG" 2>&1; then
	record_step container_deps pass "已安装 nftables/curl/iproute2"
else
	record_step container_deps blocked "无法在容器内安装 nftables/curl/iproute2" "$(tail -c 1500 "$INSTALL_LOG")"
	finish_report
fi

if docker cp "$OUT_DIR/axivow-egress-probe-linux-amd64" "$CONTAINER:/opt/axivow-egress-probe" >/dev/null 2>&1 &&
	docker exec "$CONTAINER" chmod 0755 /opt/axivow-egress-probe >/dev/null 2>&1; then
	record_step probe_install pass "探针已复制到容器 /opt/axivow-egress-probe"
else
	record_step probe_install fail "复制探针到容器失败"
	finish_report
fi

# ------------------------------------------------- 确认 nft 与 NET_ADMIN 能力
NFT_VERSION="$(docker exec "$CONTAINER" nft --version 2>&1 | head -n1)"
CONTAINER_KERNEL="$(docker exec "$CONTAINER" uname -r 2>&1 | head -n1)"
CAP_HEX="$(docker exec "$CONTAINER" sh -c "awk '/^CapEff/{print \$2}' /proc/self/status" 2>/dev/null | tr -d '[:space:]')"
NET_ADMIN=0
case "$CAP_HEX" in
"" | *[!0-9a-fA-F]*) : ;; # 无法读取或格式异常，按缺少能力处理
*)
	if [ "$((16#$CAP_HEX & 0x1000))" -ne 0 ]; then NET_ADMIN=1; fi
	;;
esac

SMOKE_LOG="$OUT_DIR/nft-smoke.log"
if docker exec "$CONTAINER" sh -c 'nft add table inet axivow_verify_probe && nft delete table inet axivow_verify_probe' >"$SMOKE_LOG" 2>&1; then
	NFT_USABLE=1
else
	NFT_USABLE=0
fi
if [ "$NET_ADMIN" -eq 1 ] && [ "$NFT_USABLE" -eq 1 ]; then
	record_step nft_preflight pass "$NFT_VERSION；容器具备 NET_ADMIN，nft 可创建/删除表"
else
	record_step nft_preflight blocked \
		"容器内无法使用 nftables（NET_ADMIN=$NET_ADMIN, nft_usable=$NFT_USABLE）" \
		"$(tail -c 1500 "$SMOKE_LOG")"
	finish_report
fi

ETH_IP="$(docker exec "$CONTAINER" sh -c "ip -4 -o addr show dev eth0 2>/dev/null | awk '{print \$4}' | cut -d/ -f1 | head -n1" | tr -d '[:space:]')"
if [ -z "$ETH_IP" ]; then
	record_step container_network blocked "容器内未找到 eth0 IPv4 地址"
	finish_report
fi
record_step container_network pass "容器 eth0=$ETH_IP"

# ---------------------------------------------------------------- mock 服务
docker exec -d "$CONTAINER" /opt/axivow-egress-probe serve -addr 0.0.0.0:8080 >/dev/null 2>&1 || true
MOCK_READY=0
for _ in $(seq 1 40); do
	if docker exec "$CONTAINER" curl -fsS --max-time 1 http://127.0.0.1:8080/ >/dev/null 2>&1; then
		MOCK_READY=1
		break
	fi
	sleep 0.25
done
if [ "$MOCK_READY" -eq 1 ]; then
	record_step mock_server pass "mock HTTP 服务已在容器 0.0.0.0:8080 监听"
else
	record_step mock_server fail "mock HTTP 服务未能启动"
	finish_report
fi

# classify_curl 输出: "allowed <http_code>" | "blocked <rc>" | "refused <rc>" | "error <rc> ..."
classify_curl() {
	local url="$1" output rc err_file="$WORK_DIR/curl.err"
	output="$(docker exec "$CONTAINER" curl -sS -o /dev/null --max-time 3 -w '%{http_code}' "$url" 2>"$err_file")"
	rc=$?
	if [ "$rc" -eq 0 ]; then
		printf 'allowed %s' "$output"
		return 0
	fi
	if [ "$rc" -eq 28 ] || grep -qi 'timed out' "$err_file" 2>/dev/null; then
		printf 'blocked %s' "$rc"
		return 0
	fi
	if [ "$rc" -eq 7 ]; then
		printf 'refused %s' "$rc"
		return 0
	fi
	printf 'error %s %s' "$rc" "$(tr '\n' ' ' <"$err_file" 2>/dev/null | cut -c1-200)"
}

probe_apply() {
	local payload="$1"
	APPLY_OUT="$(printf '%s' "$payload" | docker exec -i "$CONTAINER" /opt/axivow-egress-probe apply 2>&1)"
	APPLY_RC=$?
}

is_ok_json() {
	[ "$(printf '%s' "$1" | jq -r '.ok // false' 2>/dev/null)" = "true" ]
}

is_permission_json() {
	[ "$(printf '%s' "$1" | jq -r '.permission_denied // false' 2>/dev/null)" = "true" ]
}

LOOPBACK_RES="$(classify_curl "http://127.0.0.1:8080/")"
ETH_RES="$(classify_curl "http://$ETH_IP:8080/")"
if [ "$LOOPBACK_RES" = "allowed 200" ] && [ "$ETH_RES" = "allowed 200" ]; then
	record_step baseline_reachability pass "loopback 与 eth0:$ETH_IP 均可访问 mock 服务"
else
	record_step baseline_reachability fail "基线连通性异常：loopback=$LOOPBACK_RES eth0=$ETH_RES"
fi

# ------------------------------------------------- 场景 A：allow 默认 + 拒绝规则
PLAN_A="$(printf '{"enabled":true,"default_action":"allow","rules":[{"cidr":"%s","port":8080,"protocol":"tcp","action":"deny","comment":"verify:deny-eth0-8080"}]}' "$ETH_IP")"

probe_apply "$PLAN_A"
if [ "$APPLY_RC" -eq 0 ] && is_ok_json "$APPLY_OUT"; then
	record_step apply_deny_rule pass \
		"egress.Compile+Apply 成功：$(printf '%s' "$APPLY_OUT" | jq -c '{target,rule_count,default_action,plan}' 2>/dev/null)"
else
	record_step apply_deny_rule fail "apply rc=$APPLY_RC" "$(excerpt "$APPLY_OUT")"
fi

NFT_A="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
NFT_A_RC=$?
printf '%s\n' "$NFT_A" >"$OUT_DIR/nft-plan-a.txt"
if [ "$NFT_A_RC" -eq 0 ] &&
	grep -q "ip daddr $ETH_IP" <<<"$NFT_A" &&
	grep -q 'tcp dport 8080 drop' <<<"$NFT_A" &&
	grep -q 'ip daddr 127.0.0.0/8 accept' <<<"$NFT_A"; then
	record_step nft_table_visible pass "nft list 可见拒绝规则与 loopback 保护规则（$OUT_DIR/nft-plan-a.txt）"
else
	record_step nft_table_visible fail "nft list 未包含预期规则（rc=$NFT_A_RC）" "$(excerpt "$NFT_A")"
fi

LOOPBACK_BLOCKED_RES="$(classify_curl "http://127.0.0.1:8080/")"
ETH_BLOCKED_RES="$(classify_curl "http://$ETH_IP:8080/")"
if [ "$LOOPBACK_BLOCKED_RES" = "allowed 200" ] && [ "${ETH_BLOCKED_RES%% *}" = "blocked" ]; then
	record_step deny_effect pass "eth0:$ETH_IP 被阻断（$ETH_BLOCKED_RES），loopback 仍可用（$LOOPBACK_BLOCKED_RES）"
else
	record_step deny_effect fail "阻断效果不符：loopback=$LOOPBACK_BLOCKED_RES eth0=$ETH_BLOCKED_RES"
fi

probe_apply "$PLAN_A"
NFT_A2="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
CHAIN_COUNT="$(grep -c 'chain output' <<<"$NFT_A2")"
if [ "$APPLY_RC" -eq 0 ] && is_ok_json "$APPLY_OUT" && [ "$CHAIN_COUNT" -eq 1 ]; then
	record_step apply_idempotent pass "重复 apply 成功，表内仍只有 1 个 output 链"
else
	record_step apply_idempotent fail "重复 apply 结果异常（rc=$APPLY_RC, chains=$CHAIN_COUNT）" "$(excerpt "$APPLY_OUT")"
fi

RESTORE_OUT="$(docker exec "$CONTAINER" /opt/axivow-egress-probe restore 2>&1)"
RESTORE_RC=$?
NFT_GONE="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
NFT_GONE_RC=$?
RESTORED_RES="$(classify_curl "http://$ETH_IP:8080/")"
if [ "$RESTORE_RC" -eq 0 ] && is_ok_json "$RESTORE_OUT" &&
	[ "$NFT_GONE_RC" -ne 0 ] && grep -qi 'No such file or directory' <<<"$NFT_GONE" &&
	[ "$RESTORED_RES" = "allowed 200" ]; then
	record_step restore_effect pass "Restore 删除 inet axivow_egress，eth0 连通性恢复"
else
	record_step restore_effect fail \
		"Restore 结果异常（rc=$RESTORE_RC, list_rc=$NFT_GONE_RC, eth=$RESTORED_RES）" \
		"restore=$(excerpt "$RESTORE_OUT") list=$(excerpt "$NFT_GONE")"
fi

# ------------------------------------------------- 场景 B：default_action=deny
PLAN_DENY='{"enabled":true,"default_action":"deny","rules":[]}'
probe_apply "$PLAN_DENY"
NFT_DENY="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
printf '%s\n' "$NFT_DENY" >"$OUT_DIR/nft-default-deny.txt"
LOOPBACK_DENY_RES="$(classify_curl "http://127.0.0.1:8080/")"
ETH_DENY_RES="$(classify_curl "http://$ETH_IP:8080/")"
if [ "$APPLY_RC" -eq 0 ] && is_ok_json "$APPLY_OUT" &&
	grep -q 'ip daddr 127.0.0.0/8 accept' <<<"$NFT_DENY" &&
	grep -Eq $'^\t+drop( |$)' <<<"$NFT_DENY" &&
	[ "$LOOPBACK_DENY_RES" = "allowed 200" ] && [ "${ETH_DENY_RES%% *}" = "blocked" ]; then
	record_step default_deny pass "默认拒绝生效：非 loopback 出站被阻断，loopback 受保护（$OUT_DIR/nft-default-deny.txt）"
else
	record_step default_deny fail \
		"默认拒绝行为不符：loopback=$LOOPBACK_DENY_RES eth0=$ETH_DENY_RES" \
		"$(excerpt "$NFT_DENY")"
fi

RESTORE_OUT="$(docker exec "$CONTAINER" /opt/axivow-egress-probe restore 2>&1)"
RESTORE_RC=$?
if [ "$RESTORE_RC" -eq 0 ] && is_ok_json "$RESTORE_OUT"; then
	record_step default_deny_restore pass "默认拒绝规则已清理"
else
	record_step default_deny_restore fail "清理默认拒绝规则失败（rc=$RESTORE_RC）" "$(excerpt "$RESTORE_OUT")"
fi

# ------------------------------------------------- 非 root 权限错误
NONROOT_OUT="$(printf '%s' "$PLAN_A" | docker exec -i -u 65534 "$CONTAINER" /opt/axivow-egress-probe apply 2>&1)"
NONROOT_RC=$?
NFT_AFTER_NONROOT="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
NFT_AFTER_NONROOT_RC=$?
if [ "$NONROOT_RC" -eq 3 ] && is_permission_json "$NONROOT_OUT" &&
	[ "$NFT_AFTER_NONROOT_RC" -ne 0 ]; then
	record_step nonroot_permission pass "非 root 返回 ErrPermissionDenied（exit 3），未创建任何表" "$(excerpt "$NONROOT_OUT")"
else
	record_step nonroot_permission fail \
		"非 root 未按预期返回权限错误（rc=$NONROOT_RC, list_rc=$NFT_AFTER_NONROOT_RC）" \
		"$(excerpt "$NONROOT_OUT")"
fi

# ------------------------------------------------- root 但无 NET_ADMIN
if docker commit "$CONTAINER" "$NOADMIN_IMAGE" >"$OUT_DIR/docker-commit.log" 2>&1; then
	NOADMIN_IMAGE_CREATED=1
	NOADMIN_OUT="$(printf '%s' "$PLAN_A" | docker run --rm -i --cap-drop=ALL --network=none \
		--entrypoint /opt/axivow-egress-probe "$NOADMIN_IMAGE" apply 2>&1)"
	NOADMIN_RC=$?
	if [ "$NOADMIN_RC" -eq 3 ] && is_permission_json "$NOADMIN_OUT"; then
		record_step no_net_admin_permission pass "root 但无 NET_ADMIN 返回 ErrPermissionDenied（exit 3），未伪报成功" "$(excerpt "$NOADMIN_OUT")"
	else
		record_step no_net_admin_permission fail \
			"root 无 NET_ADMIN 时未返回权限错误（rc=$NOADMIN_RC）" \
			"$(excerpt "$NOADMIN_OUT")"
	fi
else
	record_step no_net_admin_permission skip "docker commit 失败，跳过无 NET_ADMIN 用例" "$(tail -c 800 "$OUT_DIR/docker-commit.log")"
fi

# ---------------------------------------------------------------- 最终清理
FINAL_LIST="$(docker exec "$CONTAINER" nft list table inet axivow_egress 2>&1)"
FINAL_LIST_RC=$?
if [ "$FINAL_LIST_RC" -ne 0 ] && grep -qi 'No such file or directory' <<<"$FINAL_LIST"; then
	record_step final_state pass "容器内无残留 inet axivow_egress 表"
else
	record_step final_state fail "容器内仍有残留 nft 表" "$(excerpt "$FINAL_LIST")"
fi

if [ "$KEEP" -eq 0 ]; then
	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	CONTAINER_CREATED=0
	record_step container_cleanup pass "已删除验证容器"
else
	record_step container_cleanup skip "保留容器 $CONTAINER（--keep）"
fi

# 最终连通性复核（容器删除前已执行）
finish_report
