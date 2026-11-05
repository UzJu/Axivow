#!/usr/bin/env bash
#
# 运行时检测灰度 S1–S4 可执行演练脚本。
#
# 仅用于 e2e 测试后端与测试数据库（默认 axivow_e2e / axivow-postgres）。
# 脚本不修改 Go 代码、migrations、Agent 或前端；不打印用户名密码、Cookie、CSRF 或会话 token。
#
# 默认流程：
#   1. 登录并读取 /auth/me（组织、权限、轮换后的 CSRF）
#   2. 用不重叠 bucket 创建 control(0-24)/shadow(25-49)/canary(50-74,100%)/primary(75-99)
#   3. 插入合成 findings/alerts（seed.sql），含第二组织隔离数据
#   4. 校验 detection-quality、rollout gate、空实验 insufficient_data
#   5. 通过同 arm upsert 把 canary 降级为 percentage=0/count_only，验证配置回滚
#   6. 校验 /audit/verify 与 rollout 变更在 audit_records / audit_events 的落点
#   7. 输出 /tmp/rollout-drill-<ts>.json
#
# 退出码：0 = 演练执行完成；1 = 基础设施/意外断言失败；2 = 用法或依赖缺失。

set -uo pipefail

BACKEND="http://127.0.0.1:28080"
DB_CONTAINER="axivow-postgres"
DB_NAME="axivow_e2e"
USER_FILE="/tmp/axivow-e2e/e2e-user.txt"
KEEP=0

usage() {
    cat <<'EOF'
用法: scripts/rollout-drill.sh --backend <url> [选项]

必需参数形式（没有任何参数时只打印本用法并退出 2）：
  --backend <url>        Backend 地址，默认 http://127.0.0.1:28080
  --db-container <name>  PostgreSQL 容器名，默认 axivow-postgres
  --db-name <name>       测试数据库名，默认 axivow_e2e
  --user-file <path>     测试用户文件（第一行用户名，第二行密码）
                         默认 /tmp/axivow-e2e/e2e-user.txt
  --keep                 保留本次 drill 的 findings/alerts/rollouts 行，不清理
  -h, --help             显示本用法并退出 0

依赖: curl、jq、docker、uuidgen、awk；容器内 psql；seed.sql。
安全: 拒绝在 axivow / axivow_test 数据库上运行；只操作 e2e 测试库。
EOF
}

if [ "$#" -eq 0 ]; then
    usage
    exit 2
fi

while [ "$#" -gt 0 ]; do
    case "$1" in
        --backend)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            BACKEND="$2"; shift 2 ;;
        --db-container)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            DB_CONTAINER="$2"; shift 2 ;;
        --db-name)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            DB_NAME="$2"; shift 2 ;;
        --user-file)
            [ "$#" -ge 2 ] || { usage; exit 2; }
            USER_FILE="$2"; shift 2 ;;
        --keep)
            KEEP=1; shift ;;
        -h|--help)
            usage; exit 0 ;;
        *)
            echo "未知参数: $1" >&2
            usage
            exit 2 ;;
    esac
done

for dep in curl jq docker uuidgen awk; do
    command -v "$dep" >/dev/null 2>&1 || { echo "缺少依赖: $dep" >&2; usage; exit 2; }
done

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SEED_SQL="$SCRIPT_DIR/../test/rollout-drill/seed.sql"
[ -f "$SEED_SQL" ] || { echo "缺少 seed.sql: $SEED_SQL" >&2; usage; exit 2; }
[ -r "$USER_FILE" ] || { echo "无法读取 user-file: $USER_FILE" >&2; usage; exit 2; }

case "$DB_NAME" in
    axivow|axivow_test)
        echo "拒绝在非 e2e 数据库上运行: $DB_NAME" >&2
        usage
        exit 2 ;;
esac

docker inspect "$DB_CONTAINER" >/dev/null 2>&1 || {
    echo "PostgreSQL 容器不存在或不可访问: $DB_CONTAINER" >&2
    usage
    exit 2
}
DB_USER=$(docker inspect "$DB_CONTAINER" --format '{{range .Config.Env}}{{println .}}{{end}}' 2>/dev/null |
    awk -F= '$1=="POSTGRES_USER"{print $2; exit}')
[ -n "$DB_USER" ] || DB_USER="axivow"
docker exec -i "$DB_CONTAINER" psql -U "$DB_USER" -d "$DB_NAME" -Atc "select 1" >/dev/null 2>&1 || {
    echo "无法连接测试数据库 $DB_NAME（容器 $DB_CONTAINER，用户 $DB_USER）" >&2
    usage
    exit 2
}

TS=$(date +%Y%m%d-%H%M%S)
RUN_ID="$$"
EXP="drill-exp-$TS-$RUN_ID"
EXP_EMPTY="drill-exp-empty-$TS-$RUN_ID"
REPORT_PATH="/tmp/rollout-drill-$TS.json"
TMP=$(mktemp -d "/tmp/rollout-drill-work.XXXXXX") || { echo "无法创建临时目录" >&2; exit 2; }
COOKIE_JAR="$TMP/cookies.txt"
RESP_FILE="$TMP/response.json"
STEPS_FILE="$TMP/steps.jsonl"
ASSERT_FILE="$TMP/assertions.jsonl"
FINDINGS_FILE="$TMP/findings.jsonl"
ROLLOUTS_TSV="$TMP/rollouts.tsv"
: >"$STEPS_FILE"; : >"$ASSERT_FILE"; : >"$FINDINGS_FILE"; : >"$ROLLOUTS_TSV"

STARTED_AT=$(date -u +%Y-%m-%dT%H:%M:%SZ)
PASS=0
FAIL=0
BLOCKING_FAIL=0
ERRORS=0
CREATE_FAILED=0
MUTATIONS=0
CLEANUP_DONE=0
CLEANUP_JSON='{"performed":false,"reason":"cleanup_not_run"}'
HTTP_CODE=""
API_OK=false
CSRF=""
ORG_ID=""

uuid_lower() { uuidgen | tr 'A-Z' 'a-z'; }

ENDPOINT_ID=$(uuid_lower)
SESSION_ID=$(uuid_lower)
FOREIGN_ORG_ID=$(uuid_lower)
FOREIGN_ENDPOINT_ID=$(uuid_lower)
FOREIGN_SESSION_ID=$(uuid_lower)
ENDPOINT_HOSTNAME="drill-endpoint-$EXP"
FOREIGN_ORG_NAME="drill-org-$EXP"
FOREIGN_ENDPOINT_HOSTNAME="drill-endpoint-foreign-$EXP"
NATIVE_SESSION_ID="drill-native-$EXP"
FOREIGN_NATIVE_SESSION_ID="drill-native-foreign-$EXP"
AGENT_INSTANCE_ID="drill-agent-$EXP"
FOREIGN_AGENT_INSTANCE_ID="drill-agent-foreign-$EXP"

log() { printf '[drill] %s\n' "$*" >&2; }
record_error() { ERRORS=$((ERRORS + 1)); printf '[drill][error] %s\n' "$1" >&2; }

record_assert() {
    local step="$1" name="$2" ok="$3" detail="${4-}" blocking="${5:-true}"
    if [ "$ok" = "true" ]; then
        PASS=$((PASS + 1))
    else
        FAIL=$((FAIL + 1))
        if [ "$blocking" = "true" ]; then
            BLOCKING_FAIL=$((BLOCKING_FAIL + 1))
        fi
    fi
    jq -nc --arg step "$step" --arg name "$name" --argjson ok "$ok" --arg detail "$detail" \
        --argjson blocking "$blocking" \
        '{step:$step,name:$name,ok:$ok,detail:$detail,blocking:$blocking}' >>"$ASSERT_FILE"
    if [ "$ok" != "true" ]; then
        printf '[drill][assert-fail] %s / %s: %s\n' "$step" "$name" "$detail" >&2
    fi
}

record_step() {
    local name="$1" method="$2" path="$3" status="$4" ok="$5" summary="${6-}" st
    [ -n "$summary" ] || summary='{}'
    st="$status"
    case "$st" in ''|*[!0-9]*) st=0 ;; esac
    jq -nc --arg step "$name" --arg method "$method" --arg path "$path" \
        --argjson status "$st" --argjson ok "$ok" --argjson response "$summary" \
        '{step:$step,method:$method,path:$path,http_status:$status,ok:$ok,response:$response}' \
        >>"$STEPS_FILE"
}

record_finding() {
    local code="$1" severity="$2" detail="$3"
    jq -nc --arg code "$code" --arg severity "$severity" --arg detail "$detail" \
        --arg experiment "$EXP" \
        '{code:$code,severity:$severity,experiment_id:$experiment,detail:$detail}' \
        >>"$FINDINGS_FILE"
}

resp_summary() {
    local filter="$1"
    jq -c "$filter" "$RESP_FILE" 2>/dev/null || printf '{}'
}

api_request() {
    local method="$1" path="$2" body="${3-}"
    local args=(-sS -b "$COOKIE_JAR" -c "$COOKIE_JAR" -o "$RESP_FILE" -w '%{http_code}' -X "$method")
    if [ -n "$CSRF" ] && [ "$method" != "GET" ]; then
        args+=(-H "X-CSRF-Token: $CSRF")
    fi
    if [ -n "$body" ]; then
        args+=(-H 'Content-Type: application/json' --data "$body")
    fi
    HTTP_CODE=$(curl "${args[@]}" "$BACKEND$path" 2>"$TMP/curl.err")
    [ -n "$HTTP_CODE" ] || HTTP_CODE="000"
    API_OK=false
    case "$HTTP_CODE" in 2??) API_OK=true ;; esac
}

psql_at() {
    # 通过 stdin 执行，psql 变量才会被替换。
    docker exec -i "$DB_CONTAINER" psql -U "$DB_USER" -d "$DB_NAME" -v ON_ERROR_STOP=1 -At \
        -v experiment_id="$EXP" \
        -v empty_experiment_id="$EXP_EMPTY" \
        -v org_id="$ORG_ID" \
        -v foreign_org_id="$FOREIGN_ORG_ID" \
        -v endpoint_id="$ENDPOINT_ID" \
        -v foreign_endpoint_id="$FOREIGN_ENDPOINT_ID" \
        -v session_id="$SESSION_ID" \
        -v foreign_session_id="$FOREIGN_SESSION_ID" \
        -v foreign_org_name="$FOREIGN_ORG_NAME"
}

do_cleanup() {
    [ "$CLEANUP_DONE" -eq 1 ] && return 0
    CLEANUP_DONE=1
    if [ "$KEEP" -eq 1 ]; then
        CLEANUP_JSON=$(jq -nc --arg exp "$EXP" --arg org "$ORG_ID" \
            '{performed:false,kept:true,experiment_id:$exp,organization_id:$org,
              note:"--keep 保留 drill 行；可用同一 experiment_id 手工核对"}')
        return 0
    fi
    case "$EXP" in
        drill-exp-*) ;;
        *)
            CLEANUP_JSON='{"performed":false,"ok":false,"error":"experiment_id 不是 drill-exp- 前缀，拒绝清理"}'
            record_error "cleanup guard rejected experiment_id"
            return 1 ;;
    esac
    case "$ORG_ID" in
        ????????-????-????-????-????????????) ;;
        *)
            CLEANUP_JSON='{"performed":false,"ok":false,"error":"organization_id 无效，拒绝清理"}'
            record_error "cleanup guard rejected organization_id"
            return 1 ;;
    esac

    local out="$TMP/cleanup.out" err="$TMP/cleanup.err"
    if psql_at >"$out" 2>"$err" <<'SQL'
\set ON_ERROR_STOP on
BEGIN;
WITH d AS (
    DELETE FROM runtime_alerts
    WHERE experiment_id = :'experiment_id'
      AND experiment_id LIKE 'drill-exp-%'
      AND organization_id IN (:'org_id', :'foreign_org_id')
    RETURNING 1
) SELECT 'alerts', count(*) FROM d;
WITH d AS (
    DELETE FROM runtime_detection_findings
    WHERE experiment_id = :'experiment_id'
      AND experiment_id LIKE 'drill-exp-%'
      AND organization_id IN (:'org_id', :'foreign_org_id')
    RETURNING 1
) SELECT 'findings', count(*) FROM d;
WITH d AS (
    DELETE FROM runtime_detection_rollouts
    WHERE experiment_id IN (:'experiment_id', :'empty_experiment_id')
      AND experiment_id LIKE 'drill-exp-%'
      AND organization_id = :'org_id'
    RETURNING 1
) SELECT 'rollouts', count(*) FROM d;
WITH d AS (
    DELETE FROM agent_sessions
    WHERE id IN (:'session_id', :'foreign_session_id')
    RETURNING 1
) SELECT 'sessions', count(*) FROM d;
WITH d AS (
    DELETE FROM endpoints
    WHERE id IN (:'endpoint_id', :'foreign_endpoint_id')
    RETURNING 1
) SELECT 'endpoints', count(*) FROM d;
WITH d AS (
    DELETE FROM organizations
    WHERE id = :'foreign_org_id' AND name = :'foreign_org_name'
    RETURNING 1
) SELECT 'foreign_organizations', count(*) FROM d;
COMMIT;
SQL
    then
        CLEANUP_JSON=$(jq -nc --arg exp "$EXP" \
            --arg alerts "$(awk -F'|' '$1=="alerts"{print $2}' "$out" | tail -n1)" \
            --arg findings "$(awk -F'|' '$1=="findings"{print $2}' "$out" | tail -n1)" \
            --arg rollouts "$(awk -F'|' '$1=="rollouts"{print $2}' "$out" | tail -n1)" \
            --arg sessions "$(awk -F'|' '$1=="sessions"{print $2}' "$out" | tail -n1)" \
            --arg endpoints "$(awk -F'|' '$1=="endpoints"{print $2}' "$out" | tail -n1)" \
            --arg orgs "$(awk -F'|' '$1=="foreign_organizations"{print $2}' "$out" | tail -n1)" \
            '{performed:true,ok:true,experiment_id:$exp,
              deleted:{alerts:($alerts|tonumber? // 0),findings:($findings|tonumber? // 0),
                       rollouts:($rollouts|tonumber? // 0),sessions:($sessions|tonumber? // 0),
                       endpoints:($endpoints|tonumber? // 0),foreign_organizations:($orgs|tonumber? // 0)},
              note:"审计记录/审计账本为 append-only，未删除；它们不是 drill 业务数据"}')
        local audit_left audit_records_left
        audit_left=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM audit_events
WHERE action IN ('runtime.rollout.upsert', 'runtime.detection_rollout.upsert');
SQL
        )
        audit_records_left=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM audit_records
WHERE action IN ('runtime.rollout.upsert', 'runtime.detection_rollout.upsert');
SQL
        )
        CLEANUP_JSON=$(printf '%s' "$CLEANUP_JSON" | jq -c \
            --arg events "${audit_left:-0}" --arg records "${audit_records_left:-0}" \
            '.audit_events_rows_retained = ($events|tonumber? // 0) |
             .audit_records_rows_retained = ($records|tonumber? // 0)')
    else
        CLEANUP_JSON='{"performed":true,"ok":false,"error":"psql cleanup failed"}'
        cp "$err" /tmp/rollout-drill-cleanup.err 2>/dev/null || true
        cp "$out" /tmp/rollout-drill-cleanup.out 2>/dev/null || true
        record_error "cleanup psql failed (stderr: /tmp/rollout-drill-cleanup.err, stdout: /tmp/rollout-drill-cleanup.out)"
    fi
}

write_report() {
    local finished result
    finished=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    if [ "$BLOCKING_FAIL" -gt 0 ] || [ "$ERRORS" -gt 0 ]; then
        result="failed"
    else
        result="passed"
    fi
    jq -n \
        --arg schema "rollout-drill/1" \
        --arg started "$STARTED_AT" \
        --arg finished "$finished" \
        --arg backend "$BACKEND" \
        --arg db_container "$DB_CONTAINER" \
        --arg db_name "$DB_NAME" \
        --arg experiment "$EXP" \
        --arg empty_experiment "$EXP_EMPTY" \
        --arg org "$ORG_ID" \
        --arg result "$result" \
        --argjson passed "$PASS" \
        --argjson failed "$FAIL" \
        --argjson blocking_failed "$BLOCKING_FAIL" \
        --argjson errors "$ERRORS" \
        --argjson mutations "$MUTATIONS" \
        --argjson keep "$([ "$KEEP" -eq 1 ] && echo true || echo false)" \
        --slurpfile steps "$STEPS_FILE" \
        --slurpfile assertions "$ASSERT_FILE" \
        --slurpfile findings "$FINDINGS_FILE" \
        --argjson cleanup "$CLEANUP_JSON" \
        '{
            schema_version:$schema,
            started_at:$started,
            finished_at:$finished,
            backend:$backend,
            database:{container:$db_container,name:$db_name},
            experiment_id:$experiment,
            empty_experiment_id:$empty_experiment,
            organization_id:$org,
            requested_rollout_scopes:[
                {arm:"control_no_alert",scope_kind:"organization",scope_value:"",bucket_start:0,bucket_end:24},
                {arm:"shadow",scope_kind:"organization",scope_value:"",bucket_start:25,bucket_end:49},
                {arm:"canary",scope_kind:"organization",scope_value:"",bucket_start:50,bucket_end:74,percentage:100},
                {arm:"primary",scope_kind:"organization",scope_value:"",bucket_start:75,bucket_end:99}
            ],
            steps:$steps,
            assertions:$assertions,
            findings:$findings,
            cleanup:$cleanup,
            summary:{
                result:$result,
                passed:$passed,
                failed:$failed,
                blocking_failed:$blocking_failed,
                errors:$errors,
                rollout_mutations:$mutations,
                kept:$keep
            }
        }' >"$REPORT_PATH"
}

on_exit() {
    local code=$?
    if [ "$CLEANUP_DONE" -eq 0 ]; then
        do_cleanup || true
    fi
    write_report
    rm -rf "$TMP"
    printf '[drill] 报告: %s\n' "$REPORT_PATH" >&2
    printf '[drill] 结果: %s（passed=%d failed=%d blocking_failed=%d errors=%d）\n' \
        "$(jq -r '.summary.result' "$REPORT_PATH" 2>/dev/null || echo unknown)" \
        "$PASS" "$FAIL" "$BLOCKING_FAIL" "$ERRORS" >&2
    exit "$code"
}
trap on_exit EXIT

log "experiment=$EXP backend=$BACKEND db=$DB_NAME"
log "不会输出密码、Cookie、CSRF 或会话 token"

# ---------------------------------------------------------------- 登录
{ IFS= read -r DRILL_USER || true; IFS= read -r DRILL_PASS || true; } <"$USER_FILE"
if [ -z "${DRILL_USER:-}" ] || [ -z "${DRILL_PASS:-}" ]; then
    record_error "user-file 缺少用户名或密码行"
    exit 1
fi
LOGIN_BODY=$(jq -nc --arg u "$DRILL_USER" --arg p "$DRILL_PASS" '{username:$u,password:$p}')
HTTP_CODE=$(curl -sS -c "$COOKIE_JAR" -o "$RESP_FILE" -w '%{http_code}' \
    -H 'Content-Type: application/json' --data "$LOGIN_BODY" \
    "$BACKEND/api/v1/auth/login" 2>"$TMP/curl.err")
[ -n "$HTTP_CODE" ] || HTTP_CODE="000"
record_step "login" "POST" "/api/v1/auth/login" "$HTTP_CODE" \
    "$([ "$HTTP_CODE" = "200" ] && echo true || echo false)" \
    "$(resp_summary '{user:.user.username,must_change_password,csrf_token:"<redacted>"}')"
record_assert "login" "http_200" "$([ "$HTTP_CODE" = "200" ] && echo true || echo false)" "实际 HTTP $HTTP_CODE"
if [ "$HTTP_CODE" != "200" ]; then
    record_error "登录失败（不修改密码、不重试绕过）"
    exit 1
fi
CSRF=$(jq -r '.csrf_token // empty' "$RESP_FILE" 2>/dev/null)
[ -n "$CSRF" ] || { record_assert "login" "csrf_present" false "响应缺少 csrf_token"; exit 1; }

# /auth/me 会轮换 CSRF；后续变更必须使用这里返回的新 token。
api_request GET "/api/v1/auth/me"
ME_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "auth_me" "GET" "/api/v1/auth/me" "$HTTP_CODE" "$ME_OK" \
    "$(resp_summary '{organization_id:.organization.id,roles,permission_count:(.permissions|length),csrf_token:"<redacted>"}')"
record_assert "auth_me" "http_200" "$ME_OK" "实际 HTTP $HTTP_CODE"
if [ "$ME_OK" != "true" ]; then
    record_error "读取 /auth/me 失败"
    exit 1
fi
ORG_ID=$(jq -r '.organization.id // empty' "$RESP_FILE")
CSRF=$(jq -r '.csrf_token // empty' "$RESP_FILE")
[ -n "$ORG_ID" ] && [ -n "$CSRF" ] || { record_error "缺少 organization_id 或轮换后的 csrf_token"; exit 1; }

has_perm() {
    jq -e --arg p "$1" '(.permissions // []) | index($p) != null' "$RESP_FILE" >/dev/null 2>&1
}
for perm in policies:read policies:draft runtime:judgment_read runtime:read audit:verify; do
    if has_perm "$perm"; then ok=true; else ok=false; fi
    record_assert "auth_me" "permission_$perm" "$ok" "用户权限列表"
done

# ---------------------------------------------------------------- DB 版本
GOOSE_VERSION=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied;
SQL
)
GOOSE_VERSION=${GOOSE_VERSION:-0}
record_assert "db_preflight" "migration_version_at_least_78" \
    "$([ "$GOOSE_VERSION" -ge 78 ] 2>/dev/null && echo true || echo false)" \
    "goose version=$GOOSE_VERSION"

# ---------------------------------------------------------------- 创建四个 arm（显式分桶）
create_rollout() {
    local step="$1" arm="$2" scope_kind="$3" scope_value="$4" bstart="$5" bend="$6" pct="$7" projection="$8"
    local experiment="${9:-$EXP}"
    local body
    body=$(jq -nc --arg e "$experiment" --arg sk "$scope_kind" --arg sv "$scope_value" \
        --arg a "$arm" --arg p "$projection" \
        --argjson bs "$bstart" --argjson be "$bend" --argjson n "$pct" \
        '{experiment_id:$e,scope_kind:$sk,scope_value:$sv,arm:$a,
          bucket_start:$bs,bucket_end:$be,percentage:$n,
          alert_projection:$p,enabled:true}')
    api_request POST "/api/v1/runtime/detection-rollouts" "$body"
    CREATED_STATUS="$HTTP_CODE"
    CREATED_ID=$(jq -r '.id // empty' "$RESP_FILE" 2>/dev/null)
    record_step "$step" "POST" "/api/v1/runtime/detection-rollouts" "$HTTP_CODE" "$API_OK" \
        "$(resp_summary '{id,experiment_id,arm,scope_kind,scope_value,bucket_start,bucket_end,percentage,alert_projection,enabled}')"
    record_assert "$step" "http_201" "$([ "$HTTP_CODE" = "201" ] && echo true || echo false)" "实际 HTTP $HTTP_CODE"
    if [ "$HTTP_CODE" = "201" ]; then
        MUTATIONS=$((MUTATIONS + 1))
        printf '%s\t%s\t%s\t%s\t%s\t%s\n' \
            "$arm" "$CREATED_ID" "$scope_kind" "$scope_value" "$bstart" "$bend" >>"$ROLLOUTS_TSV"
    else
        CREATE_FAILED=$((CREATE_FAILED + 1))
    fi
}

log "阶段 1: 用不重叠 bucket 创建 organization scope 的四个 arm"
create_rollout "create_control_org" "control_no_alert" "organization" "" 0 24 0 "off"
create_rollout "create_shadow_org" "shadow" "organization" "" 25 49 0 "count_only"
# percentage 是全局 bucket 阈值，不是相对 arm 范围的百分比。canary 范围从 50 开始，
# 使用 percentage=25 将永不执行；演练使用 100 以覆盖该范围。
create_rollout "create_canary_org" "canary" "organization" "" 50 74 100 "on"
create_rollout "create_primary_org" "primary" "organization" "" 75 99 0 "on"

record_finding "canary_percentage_is_global_bucket_threshold" "medium" \
    "canary 的 percentage 使用全局 0-99 bucket 阈值（ResolveArm: bucket < percentage），不是相对 arm bucket 范围的百分比。canary 范围 50-74 配 percentage=25 会永不执行，API 不校验也不警告。本演练使用 percentage=100 以确保该范围内会话可执行。"

PHASE_A_IDS=$(cut -f2 "$ROLLOUTS_TSV" | grep -v '^$' || true)
PHASE_A_DISTINCT=$(printf '%s\n' "$PHASE_A_IDS" | grep -v '^$' | sort -u | wc -l | tr -d ' ')
record_assert "create_org_arms" "four_org_scope_arms_return_distinct_rollouts" \
    "$([ "$PHASE_A_DISTINCT" = "4" ] && echo true || echo false)" \
    "请求 4 次，返回的不同 rollout ID 数=$PHASE_A_DISTINCT"
if [ "$PHASE_A_DISTINCT" != "4" ]; then
    record_finding "arm_rows_not_created_per_bucket" "high" \
        "同一 experiment/scope 的四个 arm 未按预期创建为 4 行；请检查 00078 唯一键与 bucket 范围是否生效。"
fi

api_request GET "/api/v1/runtime/detection-rollouts?experiment_id=$EXP"
PHASE_A_LIST_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
PHASE_A_ROWS=$(jq -r '.items | length' "$RESP_FILE" 2>/dev/null || echo 0)
record_step "list_org_arms" "GET" "/api/v1/runtime/detection-rollouts?experiment_id=$EXP" "$HTTP_CODE" "$PHASE_A_LIST_OK" \
    "$(resp_summary '{count:(.items|length),rows:[.items[]|{id,arm,scope_kind,scope_value,bucket_start,bucket_end,percentage,alert_projection}]}')"
record_assert "list_org_arms" "http_200" "$PHASE_A_LIST_OK" "实际 HTTP $HTTP_CODE"
record_assert "list_org_arms" "four_arm_rows_present" \
    "$([ "$PHASE_A_ROWS" = "4" ] && echo true || echo false)" "实际行数=$PHASE_A_ROWS"

BUCKETS_OK=$(jq -r '
    ([.items[] | select(.arm == "control_no_alert" and .bucket_start == 0 and .bucket_end == 24)] | length) == 1 and
    ([.items[] | select(.arm == "shadow" and .bucket_start == 25 and .bucket_end == 49)] | length) == 1 and
    ([.items[] | select(.arm == "canary" and .bucket_start == 50 and .bucket_end == 74 and .percentage == 100)] | length) == 1 and
    ([.items[] | select(.arm == "primary" and .bucket_start == 75 and .bucket_end == 99)] | length) == 1
' "$RESP_FILE" 2>/dev/null || echo false)
record_assert "list_org_arms" "expected_bucket_ranges" "$BUCKETS_OK" \
    "control 0-24 / shadow 25-49 / canary 50-74(100%) / primary 75-99"

if [ "$CREATE_FAILED" -gt 0 ]; then
    record_finding "rollout_upsert_api_failed" "high" \
        "rollout 创建/更新 API 返回 500，后续 gate/回滚无法验证。证据：POST /api/v1/runtime/detection-rollouts 返回 internal_error；PostgreSQL 日志为 invalid byte sequence for encoding UTF8: 0x00，语句 SELECT pg_advisory_xact_lock(hashtextextended(\$1, 0))；根因是 lockDetectionRolloutScope 用 \\x00 拼接 advisory lock key。"
    record_error "rollout upsert API failed; skip gate/rollback dependent steps"
    exit 1
fi

# 空实验需要至少一条 rollout 才能通过 gate 的 experiment 存在性检查；
# 该实验没有 findings，gate 应返回 200 + insufficient_data。
create_rollout "create_empty_experiment_arm" "control_no_alert" "organization" "" 0 99 0 "off" "$EXP_EMPTY"

# 重叠范围必须返回 409；使用 shadow arm 改到 40-60，与 canary 50-74 重叠。
OVERLAP_BODY=$(jq -nc --arg e "$EXP" \
    '{experiment_id:$e,scope_kind:"organization",scope_value:"",arm:"shadow",
      bucket_start:40,bucket_end:60,percentage:0,alert_projection:"count_only",enabled:true}')
api_request POST "/api/v1/runtime/detection-rollouts" "$OVERLAP_BODY"
OVERLAP_CODE=$(jq -r '.code // empty' "$RESP_FILE" 2>/dev/null)
OVERLAP_STATUS="$HTTP_CODE"
record_step "overlap_probe" "POST" "/api/v1/runtime/detection-rollouts" "$OVERLAP_STATUS" \
    "$([ "$OVERLAP_STATUS" = "409" ] && echo true || echo false)" \
    "$(resp_summary '{code,message,request_id}')"
record_assert "overlap_probe" "http_409" \
    "$([ "$OVERLAP_STATUS" = "409" ] && echo true || echo false)" "实际 HTTP $OVERLAP_STATUS"
record_assert "overlap_probe" "rollout_bucket_overlap_code" \
    "$([ "$OVERLAP_CODE" = "rollout_bucket_overlap" ] && echo true || echo false)" "code=$OVERLAP_CODE"
api_request GET "/api/v1/runtime/detection-rollouts?experiment_id=$EXP"
SHADOW_BUCKET_UNCHANGED=$(jq -r '[.items[] | select(.arm == "shadow")][0] | (.bucket_start == 25 and .bucket_end == 49)' "$RESP_FILE" 2>/dev/null || echo false)
record_assert "overlap_probe" "existing_arm_unchanged" "$SHADOW_BUCKET_UNCHANGED" \
    "重叠请求失败后 shadow 仍应为 25-49"

# ---------------------------------------------------------------- 合成 findings/alerts
log "阶段 3: 插入合成 findings/alerts（含第二组织隔离数据）"
if ! docker exec -i "$DB_CONTAINER" psql -U "$DB_USER" -d "$DB_NAME" -v ON_ERROR_STOP=1 \
    -v org_id="$ORG_ID" -v experiment_id="$EXP" \
    -v endpoint_id="$ENDPOINT_ID" -v endpoint_hostname="$ENDPOINT_HOSTNAME" \
    -v session_id="$SESSION_ID" -v native_session_id="$NATIVE_SESSION_ID" \
    -v agent_instance_id="$AGENT_INSTANCE_ID" \
    -v foreign_org_id="$FOREIGN_ORG_ID" -v foreign_org_name="$FOREIGN_ORG_NAME" \
    -v foreign_endpoint_id="$FOREIGN_ENDPOINT_ID" -v foreign_endpoint_hostname="$FOREIGN_ENDPOINT_HOSTNAME" \
    -v foreign_session_id="$FOREIGN_SESSION_ID" -v foreign_native_session_id="$FOREIGN_NATIVE_SESSION_ID" \
    -v foreign_agent_instance_id="$FOREIGN_AGENT_INSTANCE_ID" \
    <"$SEED_SQL" >"$TMP/seed.out" 2>"$TMP/seed.err"; then
    record_error "seed.sql 执行失败"
    record_step "seed_data" "SQL" "seed.sql" "000" false '{"executed":false}'
    exit 1
fi
SEED_MAIN_FINDINGS=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM runtime_detection_findings
WHERE organization_id = :'org_id' AND experiment_id = :'experiment_id';
SQL
)
SEED_MAIN_ALERTS=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM runtime_alerts
WHERE organization_id = :'org_id' AND experiment_id = :'experiment_id';
SQL
)
SEED_FOREIGN_FINDINGS=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM runtime_detection_findings
WHERE organization_id = :'foreign_org_id' AND experiment_id = :'experiment_id';
SQL
)
SEED_FOREIGN_ALERTS=$(psql_at <<'SQL' 2>/dev/null | tail -n1
SELECT count(*) FROM runtime_alerts
WHERE organization_id = :'foreign_org_id' AND experiment_id = :'experiment_id';
SQL
)
record_step "seed_data" "SQL" "seed.sql" "200" true \
    "$(jq -nc --arg mf "${SEED_MAIN_FINDINGS:-0}" --arg ma "${SEED_MAIN_ALERTS:-0}" \
        --arg ff "${SEED_FOREIGN_FINDINGS:-0}" --arg fa "${SEED_FOREIGN_ALERTS:-0}" \
        '{main_findings:($mf|tonumber),main_alerts:($ma|tonumber),
          foreign_findings:($ff|tonumber),foreign_alerts:($fa|tonumber)}')"
record_assert "seed_data" "main_findings_8" \
    "$([ "${SEED_MAIN_FINDINGS:-0}" = "8" ] && echo true || echo false)" "实际=${SEED_MAIN_FINDINGS:-0}"
record_assert "seed_data" "main_alerts_3" \
    "$([ "${SEED_MAIN_ALERTS:-0}" = "3" ] && echo true || echo false)" "实际=${SEED_MAIN_ALERTS:-0}"
record_assert "seed_data" "foreign_findings_2" \
    "$([ "${SEED_FOREIGN_FINDINGS:-0}" = "2" ] && echo true || echo false)" "实际=${SEED_FOREIGN_FINDINGS:-0}"
record_assert "seed_data" "foreign_alerts_1" \
    "$([ "${SEED_FOREIGN_ALERTS:-0}" = "1" ] && echo true || echo false)" "实际=${SEED_FOREIGN_ALERTS:-0}"

# ---------------------------------------------------------------- detection-quality
log "阶段 4: 校验 detection-quality"
check_quality_arm() {
    local arm="$1" want_alerts="$2" step="quality_$1"
    api_request GET "/api/v1/runtime/detection-quality?experiment=$EXP&arm=$arm"
    local ok="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
    record_step "$step" "GET" "/api/v1/runtime/detection-quality?experiment=$EXP&arm=$arm" \
        "$HTTP_CODE" "$ok" \
        "$(resp_summary '{experiment:(.filters.experiment_id),filter_arm:(.filters.arm),groups,alerts,total,confirmed,false_positive,precision:(.groups[0].precision)}')"
    record_assert "$step" "http_200" "$ok" "实际 HTTP $HTTP_CODE"
    local groups
    groups=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)] | length' "$RESP_FILE" 2>/dev/null || echo 0)
    record_assert "$step" "single_group" "$([ "$groups" = "1" ] && echo true || echo false)" "arm group 数=$groups"
    local findings confirmed fp alerts precision
    findings=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)][0].findings // -1' "$RESP_FILE" 2>/dev/null || echo -1)
    confirmed=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)][0].confirmed // -1' "$RESP_FILE" 2>/dev/null || echo -1)
    fp=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)][0].false_positive // -1' "$RESP_FILE" 2>/dev/null || echo -1)
    alerts=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)][0].alerts // -1' "$RESP_FILE" 2>/dev/null || echo -1)
    precision=$(jq -r --arg a "$arm" '[.groups[] | select(.arm == $a)][0].precision // "null"' "$RESP_FILE" 2>/dev/null || echo null)
    record_assert "$step" "findings_2" "$([ "$findings" = "2" ] && echo true || echo false)" "findings=$findings"
    record_assert "$step" "confirmed_1" "$([ "$confirmed" = "1" ] && echo true || echo false)" "confirmed=$confirmed"
    record_assert "$step" "false_positive_1" "$([ "$fp" = "1" ] && echo true || echo false)" "false_positive=$fp"
    record_assert "$step" "alerts_$want_alerts" \
        "$([ "$alerts" = "$want_alerts" ] && echo true || echo false)" "alerts=$alerts 期望=$want_alerts"
    record_assert "$step" "precision_0_5" \
        "$([ "$precision" = "0.5" ] && echo true || echo false)" "precision=$precision"
}

check_quality_arm "control_no_alert" 0
check_quality_arm "shadow" 1
check_quality_arm "canary" 1
check_quality_arm "primary" 1

# ---------------------------------------------------------------- shadow alert 标记
log "阶段 5: 通过告警列表验证 shadow=true 标记与跨组织隔离"
SHADOW_KEY="$EXP-shadow-alert"
api_request GET "/api/v1/runtime/alerts?experiment_id=$EXP&arm=shadow&limit=100"
SHADOW_FILTER_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "shadow_alert" "GET" "/api/v1/runtime/alerts?experiment_id=$EXP&arm=shadow" \
    "$HTTP_CODE" "$SHADOW_FILTER_OK" \
    "$(resp_summary '{total,items:[.items[]|{dedup_key,experiment_id,arm,shadow,status,severity,scope}]}')"
record_assert "shadow_alert" "http_200" "$SHADOW_FILTER_OK" "实际 HTTP $HTTP_CODE"
SHADOW_TOTAL=$(jq -r '.total // -1' "$RESP_FILE" 2>/dev/null || echo -1)
record_assert "shadow_alert" "experiment_arm_filter_total_1" \
    "$([ "$SHADOW_TOTAL" = "1" ] && echo true || echo false)" "total=$SHADOW_TOTAL"
SHADOW_ITEM=$(jq -c '.items[0] // {}' "$RESP_FILE" 2>/dev/null || echo '{}')
record_assert "shadow_alert" "dedup_key_match" \
    "$(printf '%s' "$SHADOW_ITEM" | jq -r --arg k "$SHADOW_KEY" '.dedup_key == $k')" "dedup_key"
record_assert "shadow_alert" "shadow_true" \
    "$(printf '%s' "$SHADOW_ITEM" | jq -r '.shadow == true')" "alert.shadow 必须为 true"
record_assert "shadow_alert" "arm_shadow" \
    "$(printf '%s' "$SHADOW_ITEM" | jq -r '.arm == "shadow"')" "alert.arm 必须为 shadow"
record_assert "shadow_alert" "experiment_match" \
    "$(printf '%s' "$SHADOW_ITEM" | jq -r --arg e "$EXP" '.experiment_id == $e')" "alert.experiment_id"

FOREIGN_KEY="$EXP-foreign-alert"
api_request GET "/api/v1/runtime/alerts?experiment_id=$EXP&arm=canary&limit=100"
FOREIGN_FILTER_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "cross_org_alerts" "GET" "/api/v1/runtime/alerts?experiment_id=$EXP&arm=canary" \
    "$HTTP_CODE" "$FOREIGN_FILTER_OK" \
    "$(resp_summary '{total,dedup_keys:[.items[].dedup_key]}')"
record_assert "cross_org_isolation" "http_200" "$FOREIGN_FILTER_OK" "实际 HTTP $HTTP_CODE"
FOREIGN_VISIBLE=$(jq -r --arg k "$FOREIGN_KEY" '[.items[] | select(.dedup_key == $k)] | length' "$RESP_FILE" 2>/dev/null || echo -1)
record_assert "cross_org_isolation" "foreign_alert_not_visible" \
    "$([ "$FOREIGN_VISIBLE" = "0" ] && echo true || echo false)" "第二组织告警命中数=$FOREIGN_VISIBLE"
CANARY_FILTER_TOTAL=$(jq -r '.total // -1' "$RESP_FILE" 2>/dev/null || echo -1)
record_assert "cross_org_isolation" "public_canary_alert_only" \
    "$([ "$CANARY_FILTER_TOTAL" = "1" ] && echo true || echo false)" "total=$CANARY_FILTER_TOTAL 期望 1"
# 质量聚合已按组织过滤：主组织 canary 若混入第二组织数据会变成 4 条 findings / 2 条 alerts。
api_request GET "/api/v1/runtime/detection-quality?experiment=$EXP&arm=canary"
CANARY_TOTAL=$(jq -r '.total // -1' "$RESP_FILE" 2>/dev/null || echo -1)
CANARY_ALERTS=$(jq -r '.alerts // -1' "$RESP_FILE" 2>/dev/null || echo -1)
record_assert "cross_org_isolation" "canary_findings_not_doubled" \
    "$([ "$CANARY_TOTAL" = "2" ] && echo true || echo false)" "total=$CANARY_TOTAL 期望 2"
record_assert "cross_org_isolation" "canary_alerts_not_doubled" \
    "$([ "$CANARY_ALERTS" = "1" ] && echo true || echo false)" "alerts=$CANARY_ALERTS 期望 1"

# ---------------------------------------------------------------- rollout gate
log "阶段 6: 校验 rollout gate"
api_request GET "/api/v1/runtime/detection-rollouts/$EXP/gate"
GATE_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "gate" "GET" "/api/v1/runtime/detection-rollouts/$EXP/gate" "$HTTP_CODE" "$GATE_OK" \
    "$(resp_summary '{experiment_id,can_promote_any,insufficient_data,reasons,arms:[.arms[]|{arm,can_promote,reasons,precision,findings,confirmed,false_positive,alerts,insufficient_data}]}')"
record_assert "gate" "http_200" "$GATE_OK" "实际 HTTP $HTTP_CODE"

gate_arm() { jq -c --arg a "$1" '(.arms // [])[] | select(.arm == $a)' "$RESP_FILE" 2>/dev/null | head -n1; }
CONTROL_ARM=$(gate_arm "control_no_alert")
SHADOW_ARM=$(gate_arm "shadow")
CANARY_ARM=$(gate_arm "canary")
PRIMARY_ARM=$(gate_arm "primary")

record_assert "gate" "control_present" "$([ -n "$CONTROL_ARM" ] && echo true || echo false)" "control arm"
record_assert "gate" "control_not_promotable" \
    "$(printf '%s' "$CONTROL_ARM" | jq -r '.can_promote == false')" "control 不可提升"
record_assert "gate" "control_reason_baseline" \
    "$(printf '%s' "$CONTROL_ARM" | jq -r '.reasons | index("control_arm_is_baseline") != null')" "control 基线原因"
for arm_name in shadow canary; do
    case "$arm_name" in
        shadow) ARM_JSON="$SHADOW_ARM" ;;
        canary) ARM_JSON="$CANARY_ARM" ;;
    esac
    record_assert "gate" "${arm_name}_present" "$([ -n "$ARM_JSON" ] && echo true || echo false)" "$arm_name arm"
    record_assert "gate" "${arm_name}_precision_0_5" \
        "$(printf '%s' "$ARM_JSON" | jq -r '.precision == 0.5')" "$arm_name precision"
    record_assert "gate" "${arm_name}_not_promotable" \
        "$(printf '%s' "$ARM_JSON" | jq -r '.can_promote == false')" "$arm_name can_promote"
    record_assert "gate" "${arm_name}_precision_below_threshold" \
        "$(printf '%s' "$ARM_JSON" | jq -r '.reasons | index("precision_below_threshold") != null')" \
        "$arm_name 原因"
done
record_assert "gate" "primary_present" "$([ -n "$PRIMARY_ARM" ] && echo true || echo false)" "primary arm"
record_assert "gate" "primary_already_primary" \
    "$(printf '%s' "$PRIMARY_ARM" | jq -r '.reasons | index("already_primary") != null')" "primary 原因"
record_assert "gate" "primary_not_promotable" \
    "$(printf '%s' "$PRIMARY_ARM" | jq -r '.can_promote == false')" "primary 不可提升"
record_assert "gate" "can_promote_any_false" \
    "$(jq -r '.can_promote_any == false' "$RESP_FILE")" "任何 arm 都不得通过门禁"
record_assert "gate" "insufficient_data_false" \
    "$(jq -r '.insufficient_data == false' "$RESP_FILE")" "有 precision 数据"

if [ "$(printf '%s' "$CONTROL_ARM" | jq -r '.insufficient_data == true and .findings > 0')" = "true" ]; then
    record_finding "control_arm_insufficient_data_flag_misleading" "low" \
        "gate 响应中 control_no_alert 已有 findings，但 arm 级 insufficient_data 仍为 true；这是 rolloutGateArm 对 control/primary 提前返回的默认值。顶层 insufficient_data 与 can_promote 判断不受影响，但展示层可能误读。"
fi

# 空实验：gate 应按 experiment 查询，返回 insufficient_data。
api_request GET "/api/v1/runtime/detection-rollouts/$EXP_EMPTY/gate"
EMPTY_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "gate_empty_experiment" "GET" "/api/v1/runtime/detection-rollouts/$EXP_EMPTY/gate" \
    "$HTTP_CODE" "$EMPTY_OK" \
    "$(resp_summary '{experiment_id,insufficient_data,can_promote_any,reasons,arms}')"
record_assert "gate_empty_experiment" "http_200" "$EMPTY_OK" "实际 HTTP $HTTP_CODE"
record_assert "gate_empty_experiment" "insufficient_data_true" \
    "$(jq -r '.insufficient_data == true' "$RESP_FILE")" "无数据必须 insufficient_data"
record_assert "gate_empty_experiment" "no_quality_data_reason" \
    "$(jq -r '.reasons | index("no_quality_data") != null' "$RESP_FILE")" "原因"
record_assert "gate_empty_experiment" "no_arms" \
    "$(jq -r '(.arms // []) | length == 0' "$RESP_FILE")" "无 arm 数据"

# gate 路径按 experiment_id 而非 rollout UUID；00078 后不存在的实验应返回 404。
FIRST_ROLLOUT_ID=$(cut -f2 "$ROLLOUTS_TSV" | grep -v '^$' | head -n1 || true)
if [ -n "$FIRST_ROLLOUT_ID" ]; then
    api_request GET "/api/v1/runtime/detection-rollouts/$FIRST_ROLLOUT_ID/gate"
    GATE_UUID_OK="$([ "$HTTP_CODE" = "404" ] && echo true || echo false)"
    record_step "gate_with_rollout_uuid" "GET" "/api/v1/runtime/detection-rollouts/$FIRST_ROLLOUT_ID/gate" \
        "$HTTP_CODE" "$GATE_UUID_OK" \
        "$(resp_summary '{code,message,insufficient_data,arms:(.arms|length)}')"
    record_assert "gate_with_rollout_uuid" "http_404" "$GATE_UUID_OK" "实际 HTTP $HTTP_CODE"
    record_assert "gate_with_rollout_uuid" "experiment_not_found_code" \
        "$([ "$(jq -r '.code // empty' "$RESP_FILE")" = "experiment_not_found" ] && echo true || echo false)" \
        "不存在的 experiment 不应返回 200 insufficient_data"
    if [ "$HTTP_CODE" = "200" ]; then
        record_finding "gate_path_takes_experiment_not_rollout_id" "medium" \
            "GET /api/v1/runtime/detection-rollouts/{experiment}/gate 的路径参数是 experiment_id；传入 rollout UUID 时返回 200 + insufficient_data，而不是 404。"
    fi
fi

# ---------------------------------------------------------------- 回滚演练
log "阶段 7: 回滚演练（同一 canary arm 行降级）"
api_request GET "/api/v1/runtime/detection-rollouts?experiment_id=$EXP"
CANARY_ID=$(jq -r '.items[] | select(.arm == "canary") | .id' "$RESP_FILE" 2>/dev/null | head -n1)
CANARY_SCOPE_KIND=$(jq -r '.items[] | select(.arm == "canary") | .scope_kind' "$RESP_FILE" 2>/dev/null | head -n1)
CANARY_SCOPE_VALUE=$(jq -r '.items[] | select(.arm == "canary") | .scope_value // ""' "$RESP_FILE" 2>/dev/null | head -n1)
CANARY_BUCKET_START=$(jq -r '.items[] | select(.arm == "canary") | .bucket_start' "$RESP_FILE" 2>/dev/null | head -n1)
CANARY_BUCKET_END=$(jq -r '.items[] | select(.arm == "canary") | .bucket_end' "$RESP_FILE" 2>/dev/null | head -n1)
if [ -n "$CANARY_ID" ] && [ -n "$CANARY_BUCKET_START" ] && [ -n "$CANARY_BUCKET_END" ]; then
    # 回滚同一个 canary arm 行：保持 arm/scope/bucket 不变，percentage=0 让
    # canary 的 WouldBlock 恒为 false；projection=count_only 不再产生真实告警。
    ROLLBACK_BODY=$(jq -nc --arg e "$EXP" --arg sk "$CANARY_SCOPE_KIND" --arg sv "$CANARY_SCOPE_VALUE" \
        --argjson bs "$CANARY_BUCKET_START" --argjson be "$CANARY_BUCKET_END" \
        '{experiment_id:$e,scope_kind:$sk,scope_value:$sv,arm:"canary",
          bucket_start:$bs,bucket_end:$be,percentage:0,
          alert_projection:"count_only",enabled:true}')
    api_request POST "/api/v1/runtime/detection-rollouts" "$ROLLBACK_BODY"
    ROLLBACK_OK="$([ "$HTTP_CODE" = "201" ] && echo true || echo false)"
    record_step "rollback_canary_downgrade" "POST" "/api/v1/runtime/detection-rollouts" \
        "$HTTP_CODE" "$ROLLBACK_OK" \
        "$(resp_summary '{id,experiment_id,arm,scope_kind,scope_value,bucket_start,bucket_end,percentage,alert_projection,enabled}')"
    record_assert "rollback_canary_downgrade" "http_201" "$ROLLBACK_OK" "实际 HTTP $HTTP_CODE"
    if [ "$HTTP_CODE" = "201" ]; then MUTATIONS=$((MUTATIONS + 1)); fi
    record_assert "rollback_canary_downgrade" "same_row_id" \
        "$([ "$(jq -r '.id // empty' "$RESP_FILE")" = "$CANARY_ID" ] && echo true || echo false)" \
        "同 arm upsert 应更新原 canary 行"
    record_assert "rollback_canary_downgrade" "arm_stays_canary" \
        "$(jq -r '.arm == "canary"' "$RESP_FILE")" "响应 arm"
    record_assert "rollback_canary_downgrade" "percentage_zero" \
        "$(jq -r '.percentage == 0' "$RESP_FILE")" "percentage"
    record_assert "rollback_canary_downgrade" "projection_count_only" \
        "$(jq -r '.alert_projection == "count_only"' "$RESP_FILE")" "alert_projection"
    record_assert "rollback_canary_downgrade" "bucket_range_unchanged" \
        "$(jq -r --argjson bs "$CANARY_BUCKET_START" --argjson be "$CANARY_BUCKET_END" \
            '.bucket_start == $bs and .bucket_end == $be' "$RESP_FILE")" "bucket 范围不变"

    api_request GET "/api/v1/runtime/detection-rollouts?experiment_id=$EXP&arm=canary"
    CANARY_REMAIN=$(jq -r '.items | length' "$RESP_FILE" 2>/dev/null || echo -1)
    record_step "list_after_rollback_canary" "GET" \
        "/api/v1/runtime/detection-rollouts?experiment_id=$EXP&arm=canary" \
        "$HTTP_CODE" "$API_OK" "$(resp_summary '{count:(.items|length),items}')"
    record_assert "rollback_canary_downgrade" "single_canary_row_remains" \
        "$([ "$CANARY_REMAIN" = "1" ] && echo true || echo false)" "canary 行数=$CANARY_REMAIN（同 arm upsert）"

    api_request GET "/api/v1/runtime/detection-rollouts?experiment_id=$EXP"
    ROLLBACK_ROW=$(jq -c --arg id "$CANARY_ID" '.items[] | select(.id == $id)' "$RESP_FILE" 2>/dev/null | head -n1)
    record_step "list_after_rollback" "GET" "/api/v1/runtime/detection-rollouts?experiment_id=$EXP" \
        "$HTTP_CODE" "$API_OK" "$(resp_summary '{rows:[.items[]|{id,arm,bucket_start,bucket_end,percentage,alert_projection,enabled}]}')"
    record_assert "rollback_canary_downgrade" "row_disabled_for_execution" \
        "$(printf '%s' "$ROLLBACK_ROW" | jq -r '.arm == "canary" and .percentage == 0 and .alert_projection == "count_only"')" \
        "回滚后同一 canary 行应为 percentage=0/count_only"
    record_finding "rollback_is_config_level_only" "medium" \
        "回滚通过同 arm upsert 把 canary 改为 percentage=0、alert_projection=count_only；按 ResolveArm 语义 WouldBlock=false 且不产生真实告警，但 API 不暴露会话级执行状态。已落库 findings/alerts 仍保留 arm=canary，gate 继续显示历史 canary 质量，因此“不再执行”只能验证到配置层。"
else
    record_error "未找到 canary rollout 或 bucket 范围，无法执行回滚演练"
fi

# ---------------------------------------------------------------- 审计
log "阶段 8: 审计链与 rollout 变更审计"
api_request GET "/api/v1/audit/verify"
VERIFY_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
record_step "audit_verify" "GET" "/api/v1/audit/verify" "$HTTP_CODE" "$VERIFY_OK" \
    "$(resp_summary '{ok,valid,checked,reason,head_seq}')"
record_assert "audit_verify" "http_200" "$VERIFY_OK" "实际 HTTP $HTTP_CODE"
record_assert "audit_verify" "chain_ok" \
    "$(jq -r '.ok == true and .valid == true' "$RESP_FILE")" "链校验通过"

IDS_JSON=$(cut -f2 "$ROLLOUTS_TSV" | grep -v '^$' | jq -R . | jq -s 'unique' 2>/dev/null)
[ -n "$IDS_JSON" ] || IDS_JSON='[]'
api_request GET "/api/v1/audit?action=runtime.detection_rollout.upsert&limit=200"
AUDIT_LIST_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
AUDIT_MATCHED=$(jq -r --argjson ids "$IDS_JSON" \
    '[.items[] | select(.target_id as $t | ($ids | index($t)) != null)] | length' \
    "$RESP_FILE" 2>/dev/null || echo 0)
record_step "audit_records" "GET" "/api/v1/audit?action=runtime.detection_rollout.upsert&limit=200" \
    "$HTTP_CODE" "$AUDIT_LIST_OK" \
    "$(jq -nc --argjson matched "$AUDIT_MATCHED" --argjson mutations "$MUTATIONS" \
        '{matched_rollout_records:$matched,rollout_mutations:$mutations}')"
record_assert "audit_records" "http_200" "$AUDIT_LIST_OK" "实际 HTTP $HTTP_CODE"
record_assert "audit_records" "rollout_changes_recorded" \
    "$([ "$AUDIT_MATCHED" -ge "$MUTATIONS" ] 2>/dev/null && echo true || echo false)" \
    "audit_records 匹配=$AUDIT_MATCHED，rollout 变更=$MUTATIONS"

api_request GET "/api/v1/audit/events?action=runtime.rollout.upsert&limit=200"
LEDGER_OK="$([ "$HTTP_CODE" = "200" ] && echo true || echo false)"
LEDGER_MATCHED=$(jq -r --argjson ids "$IDS_JSON" \
    '[.items[] | select(.target_id as $t | ($ids | index($t)) != null)] | length' \
    "$RESP_FILE" 2>/dev/null || echo 0)
record_step "audit_ledger" "GET" "/api/v1/audit/events?action=runtime.rollout.upsert&limit=200" \
    "$HTTP_CODE" "$LEDGER_OK" \
    "$(jq -nc --argjson matched "$LEDGER_MATCHED" --argjson mutations "$MUTATIONS" \
        '{matched_rollout_ledger_events:$matched,rollout_mutations:$mutations}')"
record_assert "audit_ledger" "http_200" "$LEDGER_OK" "实际 HTTP $HTTP_CODE"
record_assert "audit_ledger" "rollout_changes_in_hash_chain" \
    "$([ "$LEDGER_MATCHED" -ge "$MUTATIONS" ] 2>/dev/null && echo true || echo false)" \
    "哈希链匹配=$LEDGER_MATCHED，rollout 变更=$MUTATIONS"
if [ "$LEDGER_MATCHED" = "0" ]; then
    record_finding "rollout_changes_not_in_hash_chain" "medium" \
        "rollout 变更写入 legacy audit_records，但未在 audit_events 哈希链中找到对应事件；/audit/verify 不覆盖 rollout 配置变更。"
fi

# 清理在 EXIT trap 中执行（默认清理，--keep 保留），随后写报告。
if [ "$BLOCKING_FAIL" -gt 0 ] || [ "$ERRORS" -gt 0 ]; then
    exit 1
fi
exit 0
