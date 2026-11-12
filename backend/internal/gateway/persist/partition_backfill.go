package persist

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DefaultPartitionPendingError reports a day whose rows could not be fully
// moved out of the default partition in this run. Remaining is the row count
// observed after the attempt (0 when it could not be refreshed). Errors.Is
// matches it against ErrDefaultPartitionRows and, when Cause is set, against
// the underlying failure too.
type DefaultPartitionPendingError struct {
	Day       time.Time
	Remaining int64
	Cause     error
}

func (e *DefaultPartitionPendingError) Error() string {
	msg := fmt.Sprintf("%s（%s 默认分区仍剩 %d 行）", ErrDefaultPartitionRows, e.Day.Format("2006-01-02"), e.Remaining)
	if e.Cause != nil {
		return msg + ": " + e.Cause.Error()
	}
	return msg
}

// Unwrap exposes both the stable sentinel and the underlying failure.
func (e *DefaultPartitionPendingError) Unwrap() []error {
	if e.Cause != nil {
		return []error{ErrDefaultPartitionRows, e.Cause}
	}
	return []error{ErrDefaultPartitionRows}
}

// BackfillResult reports how far one BackfillDefaultPartition call got. When
// Complete is false the remaining rows stay in the default partition and the
// next scheduled run continues from there.
type BackfillResult struct {
	Day       time.Time
	Moved     int64
	Remaining int64
	Complete  bool
}

const (
	traceParentTable      = "gateway_traces"
	traceDefaultTable     = "gateway_traces_default"
	backfillStagingPrefix = "gateway_traces_backfill_"
)

// Backfill tuning. These are variables rather than constants so tests can
// exercise the budget with small tables. Production keeps the defaults: one
// transaction per 2000 rows and at most 50 batches (100k rows) per day per run.
var (
	backfillBatchSize  = 2000
	backfillMaxBatches = 50
)

// BackfillDefaultPartition moves the rows of one day out of
// gateway_traces_default and into that day's daily partition.
//
// PostgreSQL cannot move rows between partitions with UPDATE, and it refuses
// to create the day's partition while the default partition still holds rows
// for that day. The rows therefore travel through a per-day staging table:
//
//  1. rows are deleted from the default partition and inserted into
//     gateway_traces_backfill_YYYYMMDD in the same statement/transaction, so a
//     failure can never remove a row without also staging it;
//  2. batches are limited to backfillBatchSize rows and at most
//     backfillMaxBatches per call; earlier committed batches stay in the
//     staging table, making the call idempotent, resumable and crash-safe;
//  3. once no row of the day is left in the default partition, a final
//     transaction takes an ACCESS EXCLUSIVE lock on the partitioned table
//     (blocking concurrent writers), moves any last rows, creates the
//     partition with gateway_create_trace_partition, copies the staged rows
//     into the partitioned table and drops the staging table.
//
// Only rows whose started_at falls in [day, day+1) are touched; other days,
// other partitions and the organization_id column are unaffected. While rows
// are staged they are temporarily invisible through gateway_traces until the
// final transaction attaches them.
func (p *Traces) BackfillDefaultPartition(ctx context.Context, day time.Time) (BackfillResult, error) {
	d, err := backfillDay(day)
	if err != nil {
		return BackfillResult{}, err
	}
	res := BackfillResult{Day: d}
	schema, err := p.traceSchema(ctx)
	if err != nil {
		return res, err
	}
	targetName := traceParentTable + "_" + d.Format("20060102")
	stagingName := backfillStagingPrefix + d.Format("20060102")
	parent := pgx.Identifier{schema, traceParentTable}.Sanitize()
	defaultPart := pgx.Identifier{schema, traceDefaultTable}.Sanitize()
	staging := pgx.Identifier{schema, stagingName}.Sanitize()

	exists, attached, err := traceRelationState(ctx, p.pool, schema, targetName)
	if err != nil {
		return res, err
	}
	if attached {
		res.Complete = true
		return res, nil
	}
	if exists {
		return res, fmt.Errorf("gateway persist: %s 已存在但不是 %s 的分区，拒绝覆盖", targetName, traceParentTable)
	}
	hasDefault, _, err := traceRelationState(ctx, p.pool, schema, traceDefaultTable)
	if err != nil {
		return res, err
	}
	if !hasDefault {
		// Without a default partition no row can be parked for this day.
		if err := p.createTracePartition(ctx, d); err != nil {
			return res, err
		}
		res.Complete = true
		return res, nil
	}
	if err := p.ensureBackfillStaging(ctx, schema, stagingName); err != nil {
		return res, err
	}

	for i := 0; i < backfillMaxBatches; i++ {
		moved, err := p.moveBackfillBatch(ctx, d, schema, stagingName, defaultPart, staging)
		if err != nil {
			return res, err
		}
		res.Moved += moved
		if moved >= int64(backfillBatchSize) {
			continue
		}
		extra, complete, err := p.finalizeBackfill(ctx, d, schema, parent, defaultPart, staging, targetName, stagingName)
		if err != nil {
			return res, err
		}
		res.Moved += extra
		if complete {
			res.Complete = true
			return res, nil
		}
	}
	remaining, err := countDefaultDayRows(ctx, p.pool, d, defaultPart)
	if err != nil {
		return res, err
	}
	res.Remaining = remaining
	return res, nil
}

// ensureBackfillStaging creates the per-day staging table if needed and
// verifies a pre-existing one (from an interrupted run) still matches the
// partitioned table's columns. A mismatching table is never reused or dropped.
func (p *Traces) ensureBackfillStaging(ctx context.Context, schema, stagingName string) error {
	var exists bool
	if err := p.pool.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = $1 AND c.relname = $2)`, schema, stagingName).Scan(&exists); err != nil {
		return fmt.Errorf("检查回填暂存表: %w", err)
	}
	if !exists {
		parent := pgx.Identifier{schema, traceParentTable}.Sanitize()
		staging := pgx.Identifier{schema, stagingName}.Sanitize()
		if _, err := p.pool.Exec(ctx, `CREATE TABLE `+staging+` (LIKE `+parent+` INCLUDING DEFAULTS)`); err != nil {
			var pgErr *pgconn.PgError
			// 42P07 duplicate_table: a concurrent replica created it first.
			if !(errors.As(err, &pgErr) && pgErr.Code == "42P07") {
				return fmt.Errorf("创建回填暂存表: %w", err)
			}
		}
	}
	return verifyBackfillStaging(ctx, p.pool, schema, stagingName)
}

// moveBackfillBatch moves at most one batch of the day's rows from the default
// partition into the staging table, in one transaction and one statement.
// Without a staging table the day was already finished elsewhere; the caller
// then only has to confirm the partition exists.
func (p *Traces) moveBackfillBatch(ctx context.Context, day time.Time, schema, stagingName, defaultPart, staging string) (int64, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if err := lockBackfillDay(ctx, tx, day); err != nil {
		return 0, err
	}
	exists, _, err := traceRelationState(ctx, tx, schema, stagingName)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	moved, err := moveBackfillRows(ctx, tx, day, defaultPart, staging)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return moved, nil
}

// finalizeBackfill runs the last transaction of a backfill: it blocks
// concurrent writers, confirms the default partition no longer holds rows for
// the day, creates the partition, copies the staged rows into it and drops the
// staging table. Everything is committed together, so a failure leaves both
// the default partition and the staging table untouched.
func (p *Traces) finalizeBackfill(ctx context.Context, day time.Time, schema, parent, defaultPart, staging, targetName, stagingName string) (int64, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx)
	if err := setTraceSearchPath(ctx, tx); err != nil {
		return 0, false, err
	}
	if err := lockBackfillDay(ctx, tx, day); err != nil {
		return 0, false, err
	}

	exists, attached, err := traceRelationState(ctx, tx, schema, targetName)
	if err != nil {
		return 0, false, err
	}
	if exists && attached {
		// Another replica already created the partition; fold stray staged
		// rows into the parent (idempotent) and remove the staging table.
		if err := foldStaging(ctx, tx, schema, stagingName, parent, staging); err != nil {
			return 0, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, false, err
		}
		return 0, true, nil
	}
	if exists {
		return 0, false, fmt.Errorf("gateway persist: %s 已存在但不是 %s 的分区，拒绝覆盖", targetName, traceParentTable)
	}

	// ACCESS EXCLUSIVE recurses into every partition, so no writer can park a
	// late row for this day in the default partition after the final delete.
	if _, err := tx.Exec(ctx, `LOCK TABLE `+parent+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		return 0, false, fmt.Errorf("锁定 trace 分区表: %w", err)
	}
	moved, err := moveBackfillRows(ctx, tx, day, defaultPart, staging)
	if err != nil {
		return 0, false, err
	}
	remaining, err := countDefaultDayRows(ctx, tx, day, defaultPart)
	if err != nil {
		return moved, false, err
	}
	if remaining > 0 {
		// A concurrent burst outran the batch; commit the moved rows and let
		// the next round continue instead of holding the exclusive lock.
		if err := tx.Commit(ctx); err != nil {
			return moved, false, err
		}
		return moved, false, nil
	}
	if _, err := tx.Exec(ctx, `SELECT gateway_create_trace_partition($1)`, day); err != nil {
		var pgErr *pgconn.PgError
		if !(errors.As(err, &pgErr) && pgErr.Code == "42P07") {
			return moved, false, fmt.Errorf("创建分区: %w", err)
		}
	}
	_, attached, err = traceRelationState(ctx, tx, schema, targetName)
	if err != nil {
		return moved, false, err
	}
	if !attached {
		return moved, false, fmt.Errorf("gateway persist: %s 未能附加为 %s 的分区", targetName, traceParentTable)
	}
	if err := foldStaging(ctx, tx, schema, stagingName, parent, staging); err != nil {
		return moved, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return moved, false, err
	}
	return moved, true, nil
}

// foldStaging copies staged rows into the partitioned table (duplicates from a
// retried delivery are ignored) and drops the staging table. Callers must hold
// the day's advisory lock and may only call this once the day's partition
// exists, otherwise rows would fall back into the default partition.
func foldStaging(ctx context.Context, q backfillQuerier, schema, stagingName, parent, staging string) error {
	exists, _, err := traceRelationState(ctx, q, schema, stagingName)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := q.Exec(ctx, `INSERT INTO `+parent+` SELECT * FROM `+staging+` ON CONFLICT (id, started_at) DO NOTHING`); err != nil {
		return fmt.Errorf("回填暂存行: %w", err)
	}
	if _, err := q.Exec(ctx, `DROP TABLE `+staging); err != nil {
		return fmt.Errorf("删除回填暂存表: %w", err)
	}
	return nil
}

// moveBackfillRows deletes up to backfillBatchSize rows of day from the
// default partition and copies them into the staging table in one statement,
// so a crash can never remove a row without staging it. The returned count is
// the number of rows deleted (and therefore staged).
func moveBackfillRows(ctx context.Context, q backfillQuerier, day time.Time, defaultPart, staging string) (int64, error) {
	sql := `
WITH moved AS (
    DELETE FROM ` + defaultPart + `
    WHERE (id, started_at) IN (
        SELECT id, started_at FROM ` + defaultPart + `
        WHERE started_at >= $1 AND started_at < $1 + interval '1 day'
        ORDER BY started_at
        LIMIT $2)
    RETURNING *)
, staged AS (
    INSERT INTO ` + staging + ` SELECT * FROM moved)
SELECT count(*) FROM moved`
	var n int64
	if err := q.QueryRow(ctx, sql, day, backfillBatchSize).Scan(&n); err != nil {
		return 0, fmt.Errorf("迁移默认分区行: %w", err)
	}
	return n, nil
}

// lockBackfillDay serializes backfill work for one day across API replicas.
// The advisory lock is transaction-scoped and released on commit/rollback.
func lockBackfillDay(ctx context.Context, q backfillQuerier, day time.Time) error {
	key := backfillStagingPrefix + day.Format("20060102")
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, key); err != nil {
		return fmt.Errorf("获取回填互斥锁: %w", err)
	}
	return nil
}

// defaultDayRows counts the rows a day currently has in the default partition.
// It returns 0 when the default partition does not exist.
func (p *Traces) defaultDayRows(ctx context.Context, day time.Time) (int64, error) {
	d, err := backfillDay(day)
	if err != nil {
		return 0, err
	}
	schema, err := p.traceSchema(ctx)
	if err != nil {
		return 0, err
	}
	exists, _, err := traceRelationState(ctx, p.pool, schema, traceDefaultTable)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	defaultPart := pgx.Identifier{schema, traceDefaultTable}.Sanitize()
	return countDefaultDayRows(ctx, p.pool, d, defaultPart)
}

// countDefaultDayRows counts rows of one UTC day in the default partition.
func countDefaultDayRows(ctx context.Context, q backfillQuerier, day time.Time, defaultPart string) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
SELECT count(*) FROM `+defaultPart+`
WHERE started_at >= $1 AND started_at < $1 + interval '1 day'`, day).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("统计默认分区行数: %w", err)
	}
	return n, nil
}

// traceSchema returns the schema that actually holds the gateway_traces
// partitioned table.
func (p *Traces) traceSchema(ctx context.Context) (string, error) {
	var schema string
	err := p.pool.QueryRow(ctx, `
SELECT n.nspname
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.oid = to_regclass($1) AND c.relkind = 'p'`, traceParentTable).Scan(&schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("gateway persist: gateway_traces 不是分区表")
	}
	if err != nil {
		return "", err
	}
	return schema, nil
}

// traceRelationState reports whether name exists in schema as a plain table
// and whether it is currently attached as a partition of gateway_traces.
func traceRelationState(ctx context.Context, q backfillQuerier, schema, name string) (exists, attached bool, err error) {
	err = q.QueryRow(ctx, `
SELECT
    c.relkind = 'r',
    EXISTS (
        SELECT 1 FROM pg_inherits i
        JOIN pg_class p ON p.oid = i.inhparent
        JOIN pg_namespace pn ON pn.oid = p.relnamespace
        WHERE i.inhrelid = c.oid AND pn.nspname = $1 AND p.relname = $2)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $3`, schema, traceParentTable, name).Scan(&exists, &attached)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return exists, attached, nil
}

// verifyBackfillStaging proves a staging table is a plain, unattached table
// whose columns match gateway_traces exactly, so rows can be copied back with
// SELECT * and no column would be lost or misrouted.
func verifyBackfillStaging(ctx context.Context, q backfillQuerier, schema, stagingName string) error {
	var kind string
	var attached bool
	err := q.QueryRow(ctx, `
SELECT c.relkind::text,
       EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhrelid = c.oid)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2`, schema, stagingName).Scan(&kind, &attached)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("gateway persist: 回填暂存表 %s 不存在", stagingName)
	}
	if err != nil {
		return fmt.Errorf("检查回填暂存表: %w", err)
	}
	if kind != "r" || attached {
		return fmt.Errorf("gateway persist: %s 不是可复用的回填暂存普通表", stagingName)
	}
	want, err := tableColumns(ctx, q, schema, traceParentTable)
	if err != nil {
		return err
	}
	got, err := tableColumns(ctx, q, schema, stagingName)
	if err != nil {
		return err
	}
	if len(want) != len(got) {
		return fmt.Errorf("gateway persist: 回填暂存表 %s 列数为 %d，期望 %d", stagingName, len(got), len(want))
	}
	for i := range want {
		if want[i] != got[i] {
			return fmt.Errorf("gateway persist: 回填暂存表 %s 第 %d 列不匹配（%s，期望 %s）", stagingName, i+1, got[i][0], want[i][0])
		}
	}
	return nil
}

// tableColumns returns name/type pairs in column order.
func tableColumns(ctx context.Context, q backfillQuerier, schema, name string) ([][2]string, error) {
	rows, err := q.Query(ctx, `
SELECT a.attname, format_type(a.atttypid, a.atttypmod)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_attribute a ON a.attrelid = c.oid
WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`, schema, name)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 列定义: %w", name, err)
	}
	defer rows.Close()
	var cols [][2]string
	for rows.Next() {
		var col, typ string
		if err := rows.Scan(&col, &typ); err != nil {
			return nil, err
		}
		cols = append(cols, [2]string{col, typ})
	}
	return cols, rows.Err()
}

// backfillDay validates and normalizes a backfill target day. The year bound
// keeps a typo from creating partitions far outside the retention window.
func backfillDay(day time.Time) (time.Time, error) {
	if day.IsZero() {
		return time.Time{}, errors.New("gateway persist: 回填日期不能为空")
	}
	d := traceDay(day)
	if d.Year() < 2000 || d.Year() > 2100 {
		return time.Time{}, fmt.Errorf("gateway persist: 回填日期 %s 超出支持范围（2000–2100）", d.Format("2006-01-02"))
	}
	return d, nil
}

// backfillQuerier is satisfied by both *pgxpool.Pool and pgx.Tx.
type backfillQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}
