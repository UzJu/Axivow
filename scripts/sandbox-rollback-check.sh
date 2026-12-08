#!/usr/bin/env bash
# 只读检查当前节点是否满足 Sandbox Runtime 回滚条件。
# 不执行回滚、不修改数据库。输出 JSON，退出码 0=safe_to_rollback，3=blocked/inconsistent。
set -euo pipefail

dsn=""
previous=""
ca_file=""
cert_file=""
key_file=""
manager_url="https://127.0.0.1:9445/healthz"
worker_url="https://127.0.0.1:9446/healthz"
require_gateway=false

usage() {
  cat <<'EOF'
用法: sandbox-rollback-check.sh --previous-release DIR [选项]

必填:
  --previous-release DIR   上一发布版本二进制目录

可选:
  --psql-dsn DSN           PostgreSQL 连接串；未提供时无法确认队列已排空
  --ca-file FILE           mTLS CA 证书
  --cert-file FILE         mTLS 客户端证书
  --key-file FILE          mTLS 客户端私钥
  --manager-url URL        Manager 健康检查地址，默认 https://127.0.0.1:9445/healthz
  --worker-url URL         Worker 健康检查地址，默认 https://127.0.0.1:9446/healthz
  --require-gateway        同时要求上一版本归档包含 axivow-egress-gateway
  -h, --help               显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --previous-release) previous="${2:-}"; shift 2 ;;
    --psql-dsn) dsn="${2:-}"; shift 2 ;;
    --ca-file) ca_file="${2:-}"; shift 2 ;;
    --cert-file) cert_file="${2:-}"; shift 2 ;;
    --key-file) key_file="${2:-}"; shift 2 ;;
    --manager-url) manager_url="${2:-}"; shift 2 ;;
    --worker-url) worker_url="${2:-}"; shift 2 ;;
    --require-gateway) require_gateway=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [[ -z "$previous" || ! -d "$previous" ]]; then
  printf '{"conclusion":"inconsistent","error":"previous release missing"}\n'
  exit 3
fi

queue_drained=false
boxes_drained=false
queue_check="not_configured"
boxes_check="not_configured"

if [[ -n "$dsn" ]]; then
  if command -v psql >/dev/null 2>&1; then
    pending=$(psql "$dsn" -tAc \
      "SELECT count(*) FROM sandbox_tasks WHERE state NOT IN ('completed','failed','cancelled')" \
      2>/dev/null || echo "error")
    if [[ "$pending" == "0" ]]; then
      queue_drained=true
      queue_check="ok"
    else
      queue_check="pending:${pending}"
    fi
    active=$(psql "$dsn" -tAc \
      "SELECT count(*) FROM sandbox.sandboxes WHERE state NOT IN ('completed','failed','timed_out','cancelled','destroyed')" \
      2>/dev/null || echo "error")
    if [[ "$active" == "0" ]]; then
      boxes_drained=true
      boxes_check="ok"
    else
      boxes_check="active:${active}"
    fi
  else
    queue_check="psql_missing"
    boxes_check="psql_missing"
  fi
fi

has_proc() { pgrep -f "$1" >/dev/null 2>&1 && echo true || echo false; }

curl_opts=(--silent --show-error --fail --max-time 2)
if [[ -n "$ca_file" && -n "$cert_file" && -n "$key_file" ]]; then
  curl_opts+=(--cacert "$ca_file" --cert "$cert_file" --key "$key_file")
fi
manager_health=$(curl "${curl_opts[@]}" "$manager_url" >/dev/null 2>&1 && echo true || echo false)
worker_health=$(curl "${curl_opts[@]}" "$worker_url" >/dev/null 2>&1 && echo true || echo false)

manager_proc=$(has_proc 'axivow-sandbox-manager')
worker_proc=$(has_proc 'axivow-sandbox-worker')
gateway_proc=$(has_proc 'axivow-egress-gateway')

previous_ok=false
if [[ -x "$previous/axivow-sandbox-manager" && -x "$previous/axivow-sandbox-worker" ]]; then
  if [[ "$require_gateway" == true ]]; then
    [[ -x "$previous/axivow-egress-gateway" ]] && previous_ok=true
  else
    previous_ok=true
  fi
fi

conclusion="blocked"
if [[ "$manager_proc" == true && "$worker_proc" == true \
      && "$manager_health" == true && "$worker_health" == true \
      && "$queue_drained" == true && "$boxes_drained" == true \
      && "$previous_ok" == true ]]; then
  conclusion="safe_to_rollback"
elif [[ "$manager_proc" == false && "$worker_proc" == false ]]; then
  conclusion="inconsistent"
fi

printf '{"manager_process":%s,"worker_process":%s,"gateway_process":%s,"manager_health":%s,"worker_health":%s,"queue_drained":%s,"queue_check":"%s","sandboxes_drained":%s,"sandboxes_check":"%s","previous_release":%s,"require_gateway":%s,"conclusion":"%s"}\n' \
  "$manager_proc" "$worker_proc" "$gateway_proc" "$manager_health" "$worker_health" \
  "$queue_drained" "$queue_check" "$boxes_drained" "$boxes_check" "$previous_ok" \
  "$require_gateway" "$conclusion"

[[ "$conclusion" == "safe_to_rollback" ]] || exit 3
