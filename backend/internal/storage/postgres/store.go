// Package postgres 负责 PostgreSQL 持久化适配；领域包不直接依赖此实现。
package postgres

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/audit"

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
	// Deployment defaults are used only when an organization has not saved its
	// own runtime settings. Console saves create the organization row and make
	// the deployment values irrelevant for that organization.
	sessionMemoryEnabled    bool
	sessionMemoryDataPolicy string
	sessionSummaryEnabled   bool
	judgmentProfileID       string
	judgmentDataPolicy      string
	judgmentMaxEvents       int
	judgmentMaxInputTokens  int
	summaryProfileID        string
	summarySegmentEvents    int
	summarySegmentBytes     int
	summaryMaxCalls         int
	summaryMaxInputTokens   int
	summaryIdleTimeout      int

	// skillAssessmentDefaults 是组织未保存评估设置时的部署默认值。
	skillAssessmentDefaults assessment.SkillAssessmentSettings
	// assessmentLease 是快速阶段 run 的领取窗口，必须不小于 Worker 的单次
	// 执行超时，否则长 AI 任务会被重复领取。由 ConfigureAssessmentLease 设置。
	assessmentLease time.Duration

	// 审计账本签名器与固定验签公钥。未配置签名器时审计事件保持未签名状态，
	// 不伪造 signature/key_id；checkpoint 校验需要固定公钥，拒绝调用方自带密钥。
	auditSigner    audit.Signer
	auditVerifyKey ed25519.PublicKey
}

// SetAuditSigner installs the deployment audit signer. When the signer also
// exposes its public key, the same key is pinned for checkpoint verification.
// It must run before serving requests and before starting the audit workers.
func (s *Store) SetAuditSigner(signer audit.Signer) {
	s.auditSigner = signer
	s.auditVerifyKey = nil
	if pub, ok := signer.(audit.PublicKeySigner); ok {
		s.auditVerifyKey = pub.PublicKey()
	}
}

// ConfigureJudgmentDefaults sets the deployment fallback for organizations
// without a saved runtime settings row. It must run before serving requests.
func (s *Store) ConfigureJudgmentDefaults(profileID, dataPolicy string, maxEvents, maxInputTokens int) {
	s.judgmentProfileID = profileID
	s.judgmentDataPolicy = dataPolicy
	s.judgmentMaxEvents = maxEvents
	s.judgmentMaxInputTokens = maxInputTokens
}

// ConfigureSessionMemory applies the deployment-level memory switch and data
// policy. It must run before event ingestion starts.
func (s *Store) ConfigureSessionMemory(enabled bool, dataPolicy string) {
	s.sessionMemoryEnabled = enabled
	s.sessionMemoryDataPolicy = dataPolicy
}

// SessionMemoryEnabled reports the deployment fallback, not an enabled
// organization. Callers that need effective behavior read organization settings.
func (s *Store) SessionMemoryEnabled() bool { return s.sessionMemoryEnabled }

// ConfigureSessionMemorySummary configures the deployment fallback for summary
// enqueueing. The summary Worker itself is a separate process component.
func (s *Store) ConfigureSessionMemorySummary(enabled bool) {
	s.sessionSummaryEnabled = enabled
}

// ConfigureSessionMemorySummaryDefaults sets the deployment fallback summary
// budget used when an organization has no saved settings row.
func (s *Store) ConfigureSessionMemorySummaryDefaults(profileID string, segmentEvents, segmentBytes, maxCalls, maxInputTokens, idleTimeoutSeconds int) {
	s.summaryProfileID = profileID
	s.summarySegmentEvents = segmentEvents
	s.summarySegmentBytes = segmentBytes
	s.summaryMaxCalls = maxCalls
	s.summaryMaxInputTokens = maxInputTokens
	s.summaryIdleTimeout = idleTimeoutSeconds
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
	return &Store{
		pool:                    pool,
		skillAssessmentDefaults: assessment.DefaultSkillAssessmentSettings(),
	}, nil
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
	// A blocking advisory lock statement holds a snapshot while waiting. That
	// snapshot can block CREATE INDEX CONCURRENTLY in the current migrator.
	const lockSQL = "SELECT pg_try_advisory_lock(hashtext('axivow_schema_migrations')::bigint)"
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var locked bool
		if err := lockConn.QueryRowContext(ctx, lockSQL).Scan(&locked); err != nil {
			return fmt.Errorf("acquire schema migration lock: %w", err)
		}
		if locked {
			break
		}
		<-ticker.C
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
