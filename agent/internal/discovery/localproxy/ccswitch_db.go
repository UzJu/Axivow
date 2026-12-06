package localproxy

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// 只读访问 cc-switch.db。SQL 全部为常量；JSON 只通过 json_valid + json_extract
// 读取固定字段，绝不 SELECT 整行、settings 表、profiles、备份或请求日志。
const (
	ccSQLTables          = "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('providers', 'proxy_config')"
	ccSQLProviderColumns = "SELECT name FROM pragma_table_info('providers')"
	ccSQLProxyConfig     = "SELECT COALESCE(proxy_enabled, 0), COALESCE(listen_address, ''), COALESCE(listen_port, 0), COALESCE(auto_failover_enabled, 0) FROM proxy_config WHERE app_type = 'claude' LIMIT 1"
	ccSQLProviderExists  = "SELECT 1 FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1"
	ccSQLProviderMeta    = "SELECT id, COALESCE(name, ''), COALESCE(category, '') FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1"
	ccSQLCurrentProvider = "SELECT id FROM providers WHERE app_type = 'claude' AND is_current = 1 LIMIT 1"
	ccSQLFailoverIDs     = "SELECT id FROM providers WHERE app_type = 'claude' AND in_failover_queue = 1"
)

// ccSQLUpstream 依次尝试供应商 settings_config 中的上游字段，取第一个非空值。
var ccSQLUpstream = []string{
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_BASE_URL') END FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.base_url') END FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.baseURL') END FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.apiEndpoint') END FROM providers WHERE app_type = 'claude' AND id = ? LIMIT 1",
}

type ccProxyRow struct {
	proxyEnabled  bool
	listenAddress string
	listenPort    int
	autoFailover  bool
}

// ccProvider 只保留路由展示需要的元数据与真实上游，不含任何凭证。
type ccProvider struct {
	id       string
	name     string
	category string
	upstream string
}

func (p ccProvider) official() bool {
	return strings.EqualFold(strings.TrimSpace(p.category), "official") || p.id == "claude-official"
}

type ccDBQuery struct {
	proxyRoute      string
	currentProvider string
	stackEnabled    bool
	stackMembers    []string
}

type ccDBState struct {
	schemaOK       bool
	proxyMissing   bool
	proxy          ccProxyRow
	candidateFound bool
	candidate      ccProvider
	members        []ccProvider
	memberMissing  bool
	failover       []ccProvider
}

// readCCDB 读取代理数据库。首次打开失败时把 db、-wal、-shm 复制到私有临时
// 目录后重试一次（WAL 模式下只读打开可能因缺少 shm 失败）；仍失败返回错误，
// 调用方上报 db_unreadable。
func readCCDB(ctx context.Context, path string, query ccDBQuery) (ccDBState, error) {
	state, err := ccRunDBQuery(ctx, path, query)
	if err == nil {
		return state, nil
	}
	snapshot, snapErr := ccSnapshotDB(path)
	if snapErr != nil {
		return ccDBState{}, err
	}
	defer os.RemoveAll(snapshot)
	state, retryErr := ccRunDBQuery(ctx, filepath.Join(snapshot, filepath.Base(path)), query)
	if retryErr != nil {
		return ccDBState{}, retryErr
	}
	return state, nil
}

func ccRunDBQuery(ctx context.Context, path string, query ccDBQuery) (ccDBState, error) {
	db, err := ccOpenReadOnly(ctx, path)
	if err != nil {
		return ccDBState{}, err
	}
	defer db.Close()
	return ccCollect(ctx, db, query)
}

func ccOpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", ccReadOnlyDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, "PRAGMA query_only=1"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// ccReadOnlyDSN 构造 SQLite 只读 URI。用 url.URL 转义路径，避免空格、特殊
// 字符破坏 DSN；Windows 盘符路径补前导斜杠，确保盘符不会被当作 URI host。
func ccReadOnlyDSN(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{
		Scheme:   "file",
		Path:     p,
		RawQuery: "mode=ro&_pragma=busy_timeout(5000)",
	}
	return u.String()
}

func ccCollect(ctx context.Context, db *sql.DB, query ccDBQuery) (ccDBState, error) {
	var state ccDBState

	tables, err := ccQueryNames(ctx, db, ccSQLTables)
	if err != nil {
		return state, err
	}
	if !tables["providers"] || !tables["proxy_config"] {
		return state, nil
	}

	columns, err := ccQueryNames(ctx, db, ccSQLProviderColumns)
	if err != nil {
		return state, err
	}
	hasFailoverColumn := columns["in_failover_queue"]

	var proxyEnabled, listenPort, autoFailover int
	var listenAddress string
	err = db.QueryRowContext(ctx, ccSQLProxyConfig).Scan(&proxyEnabled, &listenAddress, &listenPort, &autoFailover)
	if errors.Is(err, sql.ErrNoRows) {
		state.schemaOK = true
		state.proxyMissing = true
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.schemaOK = true
	state.proxy = ccProxyRow{
		proxyEnabled:  proxyEnabled == 1,
		listenAddress: listenAddress,
		listenPort:    listenPort,
		autoFailover:  autoFailover == 1,
	}

	candidateID, err := ccCandidateID(ctx, db, query)
	if err != nil {
		return state, err
	}
	if candidateID == "" {
		return state, nil
	}
	candidate, err := ccLoadProvider(ctx, db, candidateID)
	if err != nil {
		return state, err
	}
	if candidate == nil {
		return state, nil
	}
	state.candidateFound = true
	state.candidate = *candidate

	if query.stackEnabled {
		seen := map[string]bool{candidateID: true}
		for _, memberID := range query.stackMembers {
			if seen[memberID] {
				continue
			}
			member, err := ccLoadProvider(ctx, db, memberID)
			if err != nil {
				return state, err
			}
			if member == nil || normalizeBase(member.upstream) == "" {
				state.memberMissing = true
				continue
			}
			seen[memberID] = true
			state.members = append(state.members, *member)
		}
	}

	if state.proxy.autoFailover && hasFailoverColumn {
		seen := map[string]bool{candidateID: true}
		for _, member := range state.members {
			seen[member.id] = true
		}
		ids, err := ccQueryIDs(ctx, db, ccSQLFailoverIDs)
		if err != nil {
			return state, err
		}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			extra, err := ccLoadProvider(ctx, db, id)
			if err != nil {
				return state, err
			}
			if extra == nil || normalizeBase(extra.upstream) == "" {
				continue
			}
			seen[id] = true
			state.failover = append(state.failover, *extra)
		}
	}

	return state, nil
}

// ccCandidateID 按 live-state 主路由 → settings 直连供应商 → is_current
// 的顺序确定当前供应商，只返回库中真实存在的 id。
func ccCandidateID(ctx context.Context, db *sql.DB, query ccDBQuery) (string, error) {
	for _, id := range []string{query.proxyRoute, query.currentProvider} {
		if id == "" {
			continue
		}
		exists, err := ccProviderExists(ctx, db, id)
		if err != nil {
			return "", err
		}
		if exists {
			return id, nil
		}
	}
	var id string
	err := db.QueryRowContext(ctx, ccSQLCurrentProvider).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

func ccProviderExists(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, ccSQLProviderExists, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ccLoadProvider 读取供应商元数据并按固定顺序提取第一个非空上游字段。
// 行不存在返回 (nil, nil)。
func ccLoadProvider(ctx context.Context, db *sql.DB, id string) (*ccProvider, error) {
	var provider ccProvider
	err := db.QueryRowContext(ctx, ccSQLProviderMeta, id).Scan(&provider.id, &provider.name, &provider.category)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, query := range ccSQLUpstream {
		var value any
		err := db.QueryRowContext(ctx, query, id).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if text, ok := ccStringValue(value); ok && strings.TrimSpace(text) != "" {
			provider.upstream = text
			break
		}
	}
	return &provider, nil
}

// ccStringValue 只接受文本型 JSON 提取结果；数字等非地址类型视为空。
func ccStringValue(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	default:
		return "", false
	}
}

func ccQueryNames(ctx context.Context, db *sql.DB, query string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return names, nil
}

func ccQueryIDs(ctx context.Context, db *sql.DB, query string) ([]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ccSnapshotDB 把 db、-wal、-shm（存在才复制）复制到权限私有的临时目录。
func ccSnapshotDB(dbPath string) (string, error) {
	dir, err := os.MkdirTemp("", "axivow-ccswitch-")
	if err != nil {
		return "", err
	}
	base := filepath.Base(dbPath)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := ccCopyFile(dbPath+suffix, filepath.Join(dir, base+suffix))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			continue
		}
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func ccCopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrNotExist
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
