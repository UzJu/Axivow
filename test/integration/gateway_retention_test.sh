#!/usr/bin/env bash
# Gateway trace 保留期与分区验证（T33）。
#
# 在独立 schema 中按 backend/migrations/00046_gateway_trace.sql（并叠加 00053 的
# findings 列）重建 gateway_traces / gateway_trace_content 分区表，验证：
#   1) gateway_create_trace_partition(day) 重复调用幂等；
#   2) 跨天数据按 started_at 落到正确的日分区（tableoid）；
#   3) 未建分区的日期与 trace 内容表由 DEFAULT 分区兜底；
#   4) DROP 过期分区后，当日数据仍在、过期数据消失。
#
# 依赖本机 Docker 中的 PostgreSQL 容器，使用容器内 psql，不要求宿主机安装 psql。
# 每次运行重建独立 schema，可重复执行。
#
# 用法：
#   test/integration/gateway_retention_test.sh
#   GW_RETENTION_PG_CONTAINER=axivow-postgres \
#   GW_RETENTION_PG_DB=axivow_test \
#   GW_RETENTION_PG_USER=axivow \
#     test/integration/gateway_retention_test.sh
#
# 可选环境变量：
#   GW_RETENTION_SCHEMA   测试 schema 名（默认 gw_retention_test）
#   GW_RETENTION_DAY1     “过期”日期 YYYY-MM-DD（默认容器 UTC 昨天）
#   GW_RETENTION_DAY2     “当日”日期 YYYY-MM-DD（默认容器 UTC 今天）
#   GW_RETENTION_KEEP=1   结束后保留 schema 便于排查（默认清理）
set -euo pipefail

CONTAINER="${GW_RETENTION_PG_CONTAINER:-axivow-postgres}"
DB="${GW_RETENTION_PG_DB:-axivow_test}"
DBUSER="${GW_RETENTION_PG_USER:-axivow}"
SCHEMA="${GW_RETENTION_SCHEMA:-gw_retention_test}"
KEEP="${GW_RETENTION_KEEP:-0}"

PSQL=(docker exec -i "$CONTAINER" psql -X -q -v ON_ERROR_STOP=1 -U "$DBUSER" -d "$DB")

db_query() {
  "${PSQL[@]}" -tA -v schema="$SCHEMA" -c "$1" | tr -d '[:space:]'
}

if ! docker inspect -f '{{.State.Running}}' "$CONTAINER" >/dev/null 2>&1; then
  echo "FAIL  找不到运行中的 PostgreSQL 容器: $CONTAINER" >&2
  exit 1
fi

DAY2="${GW_RETENTION_DAY2:-$(db_query "SELECT to_char((now() AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD')")}"
DAY1="${GW_RETENTION_DAY1:-$(db_query "SELECT to_char((now() AT TIME ZONE 'UTC')::date - 1, 'YYYY-MM-DD')")}"
DAY3="$(db_query "SELECT to_char(DATE '$DAY2' + 10, 'YYYY-MM-DD')")"
P1="gateway_traces_${DAY1//-/}"
P2="gateway_traces_${DAY2//-/}"

echo "容器: $CONTAINER  数据库: $DB  schema: $SCHEMA"
echo "过期日: $DAY1 ($P1)  当日: $DAY2 ($P2)  默认分区探测日: $DAY3"

# 每条语句在新的 psql 会话中执行，先固定 search_path 与时区，
# 保证 psql 端与函数内 EXECUTE format 建表落在同一 schema。
run_sql() {
  printf 'SET search_path TO :"schema";\nSET TIME ZONE '"'"'UTC'"'"';\n%s\n' "$1" \
    | "${PSQL[@]}" -tA -v schema="$SCHEMA"
}

failures=0

cleanup() {
  if [[ "$KEEP" == "1" ]]; then
    echo "保留 schema $SCHEMA（GW_RETENTION_KEEP=1），请手动清理。"
    return
  fi
  printf 'DROP SCHEMA IF EXISTS :"schema" CASCADE;\n' \
    | "${PSQL[@]}" -v schema="$SCHEMA" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# check <名称> <单条查询 SQL> <期望值>
check() {
  local name="$1" sql="$2" want="$3" got
  if ! got=$(run_sql "$sql" 2>&1); then
    printf 'FAIL  %s\n      SQL 错误: %s\n' "$name" "$got"
    failures=$((failures + 1))
    return
  fi
  got=$(printf '%s' "$got" | tr -d '[:space:]')
  if [[ "$got" == "$want" ]]; then
    printf 'PASS  %s\n' "$name"
  else
    printf 'FAIL  %s（期望 %s，实际 %s）\n' "$name" "$want" "$got"
    failures=$((failures + 1))
  fi
}

# 1. 按迁移定义重建分区表；函数定义逐字复制自 00046_gateway_trace.sql。
if ! setup_out=$(run_sql "$(cat <<'SQL'
DROP SCHEMA IF EXISTS :"schema" CASCADE;
CREATE SCHEMA :"schema";
SET search_path TO :"schema";
SET TIME ZONE 'UTC';

CREATE TABLE gateway_traces (
    id            text NOT NULL,
    session_id    text NOT NULL DEFAULT '',
    app_id        text NOT NULL DEFAULT '',
    model         text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT '',
    started_at    timestamptz NOT NULL,
    latency_ms    integer NOT NULL DEFAULT 0,
    ttft_ms       integer NOT NULL DEFAULT 0,
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    spans         jsonb NOT NULL DEFAULT '[]',
    findings      jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (id, started_at)
) PARTITION BY RANGE (started_at);

CREATE TABLE gateway_traces_default PARTITION OF gateway_traces DEFAULT;
CREATE INDEX gateway_traces_time_idx ON gateway_traces (started_at DESC);
CREATE INDEX gateway_traces_app_idx ON gateway_traces (app_id, started_at DESC);

CREATE TABLE gateway_trace_content (
    trace_id   text NOT NULL,
    created_at timestamptz NOT NULL,
    content    bytea NOT NULL,
    PRIMARY KEY (trace_id, created_at)
) PARTITION BY RANGE (created_at);
CREATE TABLE gateway_trace_content_default PARTITION OF gateway_trace_content DEFAULT;

CREATE OR REPLACE FUNCTION gateway_create_trace_partition(day date) RETURNS void AS $$
BEGIN
    EXECUTE format('CREATE TABLE IF NOT EXISTS gateway_traces_%s PARTITION OF gateway_traces FOR VALUES FROM (%L) TO (%L)',
        to_char(day, 'YYYYMMDD'), day, day + 1);
END;
$$ LANGUAGE plpgsql;
SQL
)" 2>&1); then
  echo "FAIL  初始化 schema 与分区表失败: $setup_out" >&2
  exit 1
fi
echo "PASS  初始化 schema 与分区表"

# 2. 创建两天分区，第二次重复调用验证幂等。
if ! part_out=$(run_sql "SELECT gateway_create_trace_partition(DATE '$DAY1'); SELECT gateway_create_trace_partition(DATE '$DAY2');" 2>&1); then
  echo "FAIL  首次创建日分区失败: $part_out" >&2
  exit 1
fi
if ! part_out=$(run_sql "SELECT gateway_create_trace_partition(DATE '$DAY1'); SELECT gateway_create_trace_partition(DATE '$DAY2');" 2>&1); then
  echo "FAIL  重复调用 gateway_create_trace_partition 报错（不幂等）: $part_out" >&2
  exit 1
fi
echo "PASS  两次调用 gateway_create_trace_partition($DAY1/$DAY2) 均未报错"

check "重复调用后 $P1 分区仍只有 1 个" \
  "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = :'schema' AND c.relname = '$P1'" 1
check "重复调用后 $P2 分区仍只有 1 个" \
  "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = :'schema' AND c.relname = '$P2'" 1

# 3. 跨两天写入，验证 tableoid 落到正确分区；默认分区兜底未分区日期。
if ! ins_out=$(run_sql "$(cat <<SQL
INSERT INTO gateway_traces (id, started_at) VALUES
  ('expired-$DAY1', '$DAY1 12:00:00+00'),
  ('current-$DAY2', '$DAY2 12:00:00+00'),
  ('unpartitioned-$DAY3', '$DAY3 12:00:00+00');
INSERT INTO gateway_trace_content (trace_id, created_at, content)
  VALUES ('content-1', '$DAY2 12:00:00+00', 'redacted'::bytea);
SQL
)" 2>&1); then
  echo "FAIL  插入跨天数据失败: $ins_out" >&2
  exit 1
fi
echo "PASS  跨天数据写入"

check "过期日数据落在 $P1" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'expired-$DAY1' AND tableoid::regclass = to_regclass('$P1')" 1
check "当日数据落在 $P2" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'current-$DAY2' AND tableoid::regclass = to_regclass('$P2')" 1
check "未建分区日期落入 gateway_traces_default" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'unpartitioned-$DAY3' AND tableoid::regclass = to_regclass('gateway_traces_default')" 1
check "trace 内容落入 gateway_trace_content_default（无日分区兜底）" \
  "SELECT count(*) FROM gateway_trace_content WHERE trace_id = 'content-1' AND tableoid::regclass = to_regclass('gateway_trace_content_default')" 1

# 4. DROP 过期分区：过期数据消失，当日数据仍在。
if ! drop_out=$(run_sql "DROP TABLE $P1;" 2>&1); then
  echo "FAIL  DROP 过期分区 $P1 失败: $drop_out" >&2
  exit 1
fi
echo "PASS  DROP 过期分区 $P1"

check "$P1 分区已删除" \
  "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = :'schema' AND c.relname = '$P1'" 0
check "过期数据已消失" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'expired-$DAY1'" 0
check "当日数据仍保留" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'current-$DAY2' AND tableoid::regclass = to_regclass('$P2')" 1
check "默认分区数据不受影响" \
  "SELECT count(*) FROM gateway_traces WHERE id = 'unpartitioned-$DAY3'" 1

if (( failures > 0 )); then
  echo "RESULT: FAIL（$failures 项失败）"
  exit 1
fi
echo "RESULT: PASS"
