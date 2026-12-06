package localproxy

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// 测试全部使用临时 home 与合成数据，不读取真实用户目录。

type ccTestEnv struct {
	home string
	dir  string
}

func newCCTestEnv(t *testing.T) *ccTestEnv {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ccSwitchDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir .cc-switch: %v", err)
	}
	return &ccTestEnv{home: home, dir: dir}
}

func (e *ccTestEnv) writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func (e *ccTestEnv) openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(e.dir, "cc-switch.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func ccTestSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	statements := []string{
		`CREATE TABLE providers (id TEXT NOT NULL, app_type TEXT NOT NULL, name TEXT, settings_config TEXT, category TEXT, is_current INTEGER NOT NULL DEFAULT 0, in_failover_queue INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (id, app_type))`,
		`CREATE TABLE proxy_config (app_type TEXT NOT NULL PRIMARY KEY, proxy_enabled INTEGER NOT NULL DEFAULT 0, listen_address TEXT, listen_port INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, auto_failover_enabled INTEGER NOT NULL DEFAULT 0)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
}

func ccTestProvider(t *testing.T, db *sql.DB, id, name, settingsConfig, category string, isCurrent, inFailover int) {
	t.Helper()
	ccTestProviderForApp(t, db, AppClaude, id, name, settingsConfig, category, isCurrent, inFailover)
}

// ccTestProviderForApp 为指定应用（claude / claude-desktop）插入供应商。
func ccTestProviderForApp(t *testing.T, db *sql.DB, app, id, name, settingsConfig, category string, isCurrent, inFailover int) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO providers (id, app_type, name, settings_config, category, is_current, in_failover_queue) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, app, name, settingsConfig, category, isCurrent, inFailover,
	)
	if err != nil {
		t.Fatalf("insert provider %s/%s: %v", app, id, err)
	}
}

func ccTestProxyConfig(t *testing.T, db *sql.DB, appType string, proxyEnabled int, listen string, port, autoFailover int) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO proxy_config (app_type, proxy_enabled, listen_address, listen_port, enabled, auto_failover_enabled) VALUES (?, ?, ?, ?, 1, ?)`,
		appType, proxyEnabled, listen, port, autoFailover,
	)
	if err != nil {
		t.Fatalf("insert proxy_config %s: %v", appType, err)
	}
}

// ccStandardProxyEnv 构造一个开启代理的标准 CC Switch v4 存储。
func ccStandardProxyEnv(t *testing.T) *ccTestEnv {
	t.Helper()
	env := newCCTestEnv(t)
	env.writeFile(t, "live-state.json", `{"version":1,"apps":{"claude":{"mode":"proxy","attached":true,"proxy_route":"upper"},"codex":{"mode":"direct"}},"contract":"must-be-ignored"}`)
	env.writeFile(t, "settings.json", `{"proxyClientHost":"","currentProviderClaude":"upper"}`)
	db := env.openDB(t)
	defer db.Close()
	ccTestSchema(t, db)
	ccTestProvider(t, db, "upper", "Upper Provider", `{"env":{"ANTHROPIC_BASE_URL":"https://upstream.example.com/anthropic","ANTHROPIC_AUTH_TOKEN":"fake-token"}}`, "third_party", 1, 0)
	ccTestProxyConfig(t, db, "claude", 1, "127.0.0.1", 15721, 0)
	return env
}

func requireCoverage(t *testing.T, cov Coverage, installed, complete bool, reason string) {
	t.Helper()
	if cov.Installed != installed || cov.Complete != complete || cov.Reason != reason {
		t.Fatalf("coverage = %+v, want installed=%v complete=%v reason=%q", cov, installed, complete, reason)
	}
}

func requireRoutes(t *testing.T, routes []Route, want int) {
	t.Helper()
	if len(routes) != want {
		t.Fatalf("routes = %d, want %d: %+v", len(routes), want, routes)
	}
}
