#!/usr/bin/env bash
# Axivow Gateway 冒烟检查：/livez、/readyz，可选最小 chat 请求。
#
# 用法:
#   BASE_URL=https://127.0.0.1:8443 scripts/gateway/smoke.sh
#   BASE_URL=https://gateway.local:8443 API_KEY_FILE=/run/secrets/gateway-key \
#     scripts/gateway/smoke.sh
#
# 环境变量:
#   BASE_URL      网关地址，默认 https://127.0.0.1:8443
#   API_KEY       虚拟 Key（可选；不要写进脚本、仓库或命令行历史）
#   API_KEY_FILE  从文件读取虚拟 Key（优先于 API_KEY，建议用 0600 文件）
#   MODEL         冒烟请求使用的模型名，默认 smoke-model
#   INSECURE=1    跳过 TLS 证书校验（仅用于自签证书的本地环境）
#   CURL_BIN      curl 可执行文件，默认 curl
#
# 退出码: 0 表示存活/就绪检查通过且（提供 Key 时）chat 请求非 5xx；
# 任一检查失败返回非零。脚本不写死任何密钥。
set -euo pipefail

BASE_URL=${BASE_URL:-https://127.0.0.1:8443}
BASE_URL=${BASE_URL%/}
CURL=${CURL_BIN:-curl}
MODEL=${MODEL:-smoke-model}

if ! command -v "$CURL" >/dev/null 2>&1; then
  echo "FAIL 找不到 curl: $CURL" >&2
  exit 1
fi

curl_flags=(-sS --max-time 10)
if [[ "${INSECURE:-0}" == "1" ]]; then
  curl_flags+=(-k)
fi

if [[ -n "${API_KEY_FILE:-}" ]]; then
  if [[ ! -r "$API_KEY_FILE" ]]; then
    echo "FAIL 无法读取 API_KEY_FILE: $API_KEY_FILE" >&2
    exit 1
  fi
  API_KEY=$(tr -d '\r\n' < "$API_KEY_FILE")
fi

check_endpoint() {
  local path=$1 hint=${2:-}
  local code
  if ! code=$("$CURL" "${curl_flags[@]}" -o /dev/null -w '%{http_code}' "$BASE_URL$path"); then
    echo "FAIL $path：无法连接 $BASE_URL" >&2
    return 1
  fi
  if [[ "$code" != "200" ]]; then
    echo "FAIL $path：HTTP $code" >&2
    if [[ -n "$hint" ]]; then
      echo "      提示：$hint" >&2
    fi
    return 1
  fi
  echo "OK   $path：HTTP $code"
}

echo "检查网关: $BASE_URL"
check_endpoint /livez "进程未监听或地址/证书配置有误。"
check_endpoint /readyz "Bundle 未加载或已过期；检查控制面连通性与 /var/lib/axivow/gateway/bundle.lkg。"

if [[ -z "${API_KEY:-}" ]]; then
  echo "SKIP /v1/chat/completions：未提供 API_KEY 或 API_KEY_FILE"
  echo "冒烟检查完成（未验证模型转发）。"
  exit 0
fi

body='{"model":"'"$MODEL"'","max_tokens":8,"messages":[{"role":"user","content":"ping"}]}'
resp_file=$(mktemp "${TMPDIR:-/tmp}/axivow-gateway-smoke.XXXXXX")
trap 'rm -f "$resp_file"' EXIT

if ! code=$("$CURL" "${curl_flags[@]}" -o "$resp_file" -w '%{http_code}' \
  -H "Authorization: Bearer $API_KEY" \
  -H "Content-Type: application/json" \
  -d "$body" \
  "$BASE_URL/v1/chat/completions"); then
  echo "FAIL /v1/chat/completions：请求失败（连接、TLS 或超时）" >&2
  exit 1
fi

if [[ "$code" -ge 500 ]]; then
  echo "FAIL /v1/chat/completions：HTTP $code（上游或网关内部错误）" >&2
  head -c 400 "$resp_file" >&2 || true
  echo >&2
  exit 1
fi

if [[ "$code" -ge 400 ]]; then
  echo "WARN /v1/chat/completions：HTTP $code（非 5xx，可能是路由/鉴权/上游参数问题，请核对）"
else
  echo "OK   /v1/chat/completions：HTTP $code"
fi
echo "冒烟检查完成。"
