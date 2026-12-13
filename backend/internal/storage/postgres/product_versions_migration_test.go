package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/pressly/goose/v3"
)

func TestProductVersionIndexesConcurrentUpgradeAndRetry(t *testing.T) {
	const dir = "../../../migrations"
	// 00129 是并发索引迁移。先迁移到 128 再开启写事务：00129 之前 mainline
	// 迁移会对 endpoints 做 ALTER TABLE，而 writer 里 runtime_events 的外键会
	// 持有 endpoints 行的 KEY SHARE，把整条迁移链堵在中途。
	const beforeConcurrentIndex = 128
	store, ctx, org, ep, now := reviewVersionFixture(t)
	seed := reviewVersionEvent(ep.ID, now)
	seed.EventID, seed.Sequence = "migration-seed", 1
	if _, err := store.IngestEvents(ctx, org, []runtime.Event{seed}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	resetToBeforeConcurrentIndex := func() {
		t.Helper()
		if err := goose.DownTo(db, dir, 88); err != nil {
			t.Fatal(err)
		}
		if err := goose.UpTo(db, dir, beforeConcurrentIndex); err != nil {
			t.Fatal(err)
		}
	}
	resetToBeforeConcurrentIndex()
	const insert = `INSERT INTO runtime_events
		SELECT (jsonb_populate_record(NULL::runtime_events, to_jsonb(r) || jsonb_build_object('id',gen_random_uuid(),'event_id',gen_random_uuid()::text))).*
		FROM (SELECT * FROM runtime_events LIMIT 1) r CROSS JOIN generate_series(1,$1::int)`
	if _, err := db.Exec(insert, 6000); err != nil {
		t.Fatal(err)
	}
	startWriter := func() *sql.Tx {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		if _, err := tx.Exec(insert, 1); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	startMigration := func() <-chan error {
		done := make(chan error, 1)
		go func() { done <- Migrate(testConfig(), dir) }()
		return done
	}
	waitForIndex := func() (int, error) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			var pid int
			err := db.QueryRow(`SELECT pid FROM pg_stat_progress_create_index
				WHERE relid = 'runtime_events'::regclass AND phase = 'waiting for writers before build' LIMIT 1`).Scan(&pid)
			if err == nil {
				return pid, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return 0, err
			}
			time.Sleep(20 * time.Millisecond)
		}
		return 0, errors.New("migration did not enter concurrent index wait")
	}
	// stopMigration 不能让失败的迁移 goroutine 存活到后续用例：它会在
	// DROP SCHEMA 时与其他测试争用对象锁，表现为 deadlock（40P01）。
	stopMigration := func(done <-chan error) {
		select {
		case <-done:
			return
		case <-time.After(30 * time.Second):
		}
		rows, queryErr := db.Query(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid()`)
		if queryErr == nil {
			rows.Close()
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Log("migration backend did not terminate after pg_terminate_backend")
		}
	}
	finish := func(done <-chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(15 * time.Second):
			stopMigration(done)
			t.Fatal("migration did not terminate")
			return nil
		}
	}

	writer := startWriter()
	interrupted := startMigration()
	pid, err := waitForIndex()
	if err != nil {
		_ = writer.Rollback()
		stopMigration(interrupted)
		t.Fatal(err)
	}
	var canceled bool
	if err := db.QueryRow(`SELECT pg_cancel_backend($1)`, pid).Scan(&canceled); err != nil || !canceled {
		t.Fatalf("cancel pid=%d: %t %v", pid, canceled, err)
	}
	if err := finish(interrupted); err == nil || !strings.Contains(err.Error(), "57014") {
		t.Fatalf("interrupted migrator result: %v", err)
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	version, versionErr := goose.GetDBVersion(db)
	var invalid bool
	err = db.QueryRow(`SELECT NOT indisvalid FROM pg_index WHERE indexrelid = 'runtime_events_endpoint_product_versions_idx'::regclass`).Scan(&invalid)
	if versionErr != nil || version != beforeConcurrentIndex || err != nil || !invalid {
		t.Fatalf("after cancel: goose=%d invalid=%t errors=%v,%v", version, invalid, versionErr, err)
	}
	t.Logf("canceled migration backend %d returned SQLSTATE 57014 with Goose %d and an invalid index", pid, version)

	if err := Migrate(testConfig(), dir); err != nil {
		t.Fatalf("retry after invalid index: %v", err)
	}
	resetToBeforeConcurrentIndex()

	writer = startWriter()
	first := startMigration()
	pid, err = waitForIndex()
	if err != nil {
		_ = writer.Rollback()
		stopMigration(first)
		t.Fatal(err)
	}
	second := startMigration()
	// Wait until the competing backend has attempted the same advisory lock.
	deadline := time.Now().Add(5 * time.Second)
	var contender int
	for contender == 0 && time.Now().Before(deadline) {
		if err := db.QueryRow(`SELECT coalesce(min(pid), 0) FROM pg_stat_activity
			WHERE pid <> pg_backend_pid() AND query LIKE 'SELECT pg_try_advisory_lock(hashtext(%'`).Scan(&contender); err != nil {
			t.Fatal(err)
		}
		if contender == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if contender == 0 {
		t.Fatal("second migrator did not contend for the first migrator's lock")
	}
	insertCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	start := time.Now()
	_, err = db.ExecContext(insertCtx, insert, 1)
	cancel()
	if err != nil {
		t.Fatalf("business write while both migrators run: %v", err)
	}
	t.Logf("business insert while index backend %d and lock contender %d were active: %v", pid, contender, time.Since(start))
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := finish(first); err != nil {
		t.Fatal(err)
	}
	if err := finish(second); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(testConfig(), dir); err != nil {
		t.Fatal(err)
	}
	version, versionErr = goose.GetDBVersion(db)
	var valid, eventCount int
	err = db.QueryRow(`SELECT (SELECT count(*) FROM pg_index WHERE indisvalid AND indisready AND indexrelid IN
		('runtime_events_endpoint_product_versions_idx'::regclass, 'runtime_events_endpoint_agent_activity_idx'::regclass)),
		(SELECT count(*) FROM runtime_events)`).Scan(&valid, &eventCount)
	if versionErr != nil || version < beforeConcurrentIndex || err != nil || valid != 2 || eventCount != 6003 {
		t.Fatalf("final: goose=%d valid=%d events=%d errors=%v,%v", version, valid, eventCount, versionErr, err)
	}
	t.Logf("both migrators and idempotent rerun returned nil; Goose %d, %d valid indexes, %d retained events", version, valid, eventCount)
}
