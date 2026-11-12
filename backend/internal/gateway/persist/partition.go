package persist

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrDefaultPartitionRows reports that gateway_traces_default already holds
// rows for a day whose partition was requested. PostgreSQL rejects creating
// that partition until the rows are moved, and the retention job refuses to
// hide the condition: the caller must migrate the rows (in batches) and let
// the next run create the partition.
var ErrDefaultPartitionRows = errors.New("gateway persist: default trace partition holds rows for the requested day")

// tracePartitionName is the only partition name shape the retention job acts
// on. Anything else in the inheritance tree is left untouched; the strict
// date suffix also keeps catalog-derived names safe to interpolate after
// identifier quoting.
var tracePartitionName = regexp.MustCompile(`^gateway_traces_(\d{8})$`)

// EnsurePartitions creates the daily gateway_traces partitions for today and
// the next daysAhead days. It is idempotent; concurrent API replicas may race
// on CREATE TABLE and treat the losing duplicate-table error as success.
//
// The migration function gateway_create_trace_partition executes unqualified
// table names, so the call is made in a transaction whose search_path points
// at the schema that actually holds gateway_traces (see the runbook). A day
// whose rows already sit in the default partition cannot get a partition
// (PostgreSQL would reject it); that day is skipped and reported through
// ErrDefaultPartitionRows instead of failing silently.
func (p *Traces) EnsurePartitions(ctx context.Context, today time.Time, daysAhead int) error {
	if daysAhead < 0 {
		daysAhead = 0
	}
	day := traceDay(today)
	var errs []error
	for i := 0; i <= daysAhead; i++ {
		if err := p.ensurePartition(ctx, day.AddDate(0, 0, i)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", day.AddDate(0, 0, i).Format("2006-01-02"), err))
		}
	}
	return errors.Join(errs...)
}

func (p *Traces) ensurePartition(ctx context.Context, day time.Time) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := setTraceSearchPath(ctx, tx); err != nil {
		return err
	}

	var hasDefault bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('gateway_traces_default') IS NOT NULL`).Scan(&hasDefault); err != nil {
		return fmt.Errorf("检查默认分区: %w", err)
	}
	if hasDefault {
		var pending int64
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM gateway_traces_default
WHERE started_at >= $1::date AND started_at < $1::date + 1`, day).Scan(&pending); err != nil {
			return fmt.Errorf("统计默认分区行数: %w", err)
		}
		if pending > 0 {
			return fmt.Errorf("%w（%d 行）", ErrDefaultPartitionRows, pending)
		}
	}

	if _, err := tx.Exec(ctx, `SELECT gateway_create_trace_partition($1)`, day); err != nil {
		var pgErr *pgconn.PgError
		// 42P07 duplicate_table: another replica created the same partition
		// between our default-partition check and the CREATE.
		if errors.As(err, &pgErr) && pgErr.Code == "42P07" {
			return nil
		}
		return fmt.Errorf("创建分区: %w", err)
	}
	return tx.Commit(ctx)
}

// DropExpiredPartitions drops gateway_traces_YYYYMMDD partitions whose day is
// strictly before the day of before. Only names matching that exact date
// shape are considered; the default partition and any other child tables are
// never dropped. DROP runs per partition, so a failure leaves the remaining
// partitions intact for the next daily run. Returns dropped partition names.
func (p *Traces) DropExpiredPartitions(ctx context.Context, before time.Time) ([]string, error) {
	schema, names, err := p.listTracePartitions(ctx)
	if err != nil {
		return nil, err
	}
	cutoff := traceDay(before)
	var dropped []string
	for _, name := range names {
		m := tracePartitionName.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		day, err := time.ParseInLocation("20060102", m[1], time.UTC)
		if err != nil {
			continue
		}
		if !day.Before(cutoff) {
			continue
		}
		table := pgx.Identifier{schema, name}.Sanitize()
		if _, err := p.pool.Exec(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
			return dropped, fmt.Errorf("删除分区 %s: %w", name, err)
		}
		dropped = append(dropped, name)
	}
	return dropped, nil
}

// listTracePartitions returns the schema holding gateway_traces and the names
// of its current child partitions.
func (p *Traces) listTracePartitions(ctx context.Context) (string, []string, error) {
	var exists bool
	if err := p.pool.QueryRow(ctx, `SELECT to_regclass('gateway_traces') IS NOT NULL`).Scan(&exists); err != nil {
		return "", nil, err
	}
	if !exists {
		return "", nil, errors.New("gateway persist: gateway_traces 不存在")
	}
	rows, err := p.pool.Query(ctx, `
SELECT n.nspname, c.relname
FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class p ON p.oid = i.inhparent
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE p.oid = to_regclass('gateway_traces') AND c.relkind = 'r'
ORDER BY c.relname`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var schema string
	var names []string
	for rows.Next() {
		var s, name string
		if err := rows.Scan(&s, &name); err != nil {
			return "", nil, err
		}
		schema = s
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	return schema, names, nil
}

// setTraceSearchPath resolves the schema that holds gateway_traces and sets it
// as the transaction-local search_path. The migration function creates tables
// with unqualified names, so the schema must be on the path (the app usually
// runs with public, tests with a dedicated schema).
func setTraceSearchPath(ctx context.Context, tx pgx.Tx) error {
	var schema string
	err := tx.QueryRow(ctx, `
SELECT quote_ident(n.nspname)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.oid = to_regclass('gateway_traces') AND c.relkind = 'p'`).Scan(&schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("gateway persist: gateway_traces 不是分区表")
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('search_path', $1, true)`, schema); err != nil {
		return fmt.Errorf("设置 search_path: %w", err)
	}
	return nil
}

// traceDay truncates a timestamp to its UTC calendar day.
func traceDay(t time.Time) time.Time {
	return t.UTC().Truncate(24 * time.Hour)
}
