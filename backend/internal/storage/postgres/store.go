// Package postgres 负责 PostgreSQL 持久化适配；领域包不直接依赖此实现。
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	_ "github.com/jackc/pgx/v5/stdlib" // 注册 database/sql 驱动供 goose 迁移使用
)

// Config is the PostgreSQL connection configuration. The password is supplied
// by the caller (loaded from a permission-restricted secret file referenced by
// the service YAML), never from an environment variable.
type Config struct {
	Host     string
	Port     int
	Database string
	User     string
	Password string
	SSLMode  string
}

// DSN builds a URL-escaped connection string.
func (c Config) DSN() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   "/" + c.Database,
	}
	q := u.Query()
	if c.SSLMode != "" {
		q.Set("sslmode", c.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Store implements identity.Store and inventory.Store over pgx.
type Store struct {
	pool *pgxpool.Pool
	// Session memory settings are applied once at process startup before
	// serving requests. They gate collection as well as judgment use so a
	// disabled deployment neither writes nor exposes memory content.
	sessionMemoryEnabled    bool
	sessionMemoryDataPolicy string
	sessionSummaryEnabled   bool
}

// ConfigureSessionMemory applies the deployment-level memory switch and data
// policy. It must run before event ingestion starts.
func (s *Store) ConfigureSessionMemory(enabled bool, dataPolicy string) {
	s.sessionMemoryEnabled = enabled
	s.sessionMemoryDataPolicy = dataPolicy
}

// SessionMemoryEnabled reports whether collection is enabled for this store.
func (s *Store) SessionMemoryEnabled() bool { return s.sessionMemoryEnabled }

// ConfigureSessionMemorySummary enables enqueueing P1 summary jobs during
// ingestion. The summary Worker itself is a separate process component.
func (s *Store) ConfigureSessionMemorySummary(enabled bool) {
	s.sessionSummaryEnabled = enabled
}

// New opens a connection pool and verifies connectivity.
func New(ctx context.Context, cfg Config) (*Store, error) {
	pool, err := pgxpool.New(ctx, cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("创建 PostgreSQL 连接池: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("连接 PostgreSQL: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) Close() {
	s.pool.Close()
}

// Migrate applies the SQL migrations in dir using goose. API and Worker run
// this at startup, so a PostgreSQL advisory lock serializes concurrent DDL and
// avoids duplicate-type races on a fresh deployment.
func Migrate(cfg Config, dir string) error {
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		return fmt.Errorf("打开迁移连接: %w", err)
	}
	defer db.Close()
	ctx := context.Background()
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移锁连接: %w", err)
	}
	defer lockConn.Close()
	const lockSQL = "SELECT pg_advisory_lock(hashtext('axivow_schema_migrations')::bigint)"
	if _, err := lockConn.ExecContext(ctx, lockSQL); err != nil {
		return fmt.Errorf("获取迁移锁: %w", err)
	}
	defer func() {
		_, _ = lockConn.ExecContext(ctx, "SELECT pg_advisory_unlock(hashtext('axivow_schema_migrations')::bigint)")
	}()
	goose.SetDialect("postgres")
	if err := goose.Up(db, dir); err != nil {
		return fmt.Errorf("应用迁移: %w", err)
	}
	return nil
}
