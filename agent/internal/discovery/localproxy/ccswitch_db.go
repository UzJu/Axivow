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
// providers 查询全部按 app_type 绑定参数（claude / claude-desktop）；代理监听
// 配置两个应用共用，固定在 app_type='claude' 行。
const (
	ccSQLTables          = "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('providers', 'proxy_config')"
	ccSQLProviderColumns = "SELECT name FROM pragma_table_info('providers')"
	ccSQLProxyConfig     = "SELECT COALESCE(proxy_enabled, 0), COALESCE(listen_address, ''), COALESCE(listen_port, 0), COALESCE(auto_failover_enabled, 0) FROM proxy_config WHERE app_type = 'claude' LIMIT 1"
	ccSQLProviderExists  = "SELECT 1 FROM providers WHERE app_type = ? AND id = ? LIMIT 1"
	ccSQLProviderMeta    = "SELECT id, COALESCE(name, ''), COALESCE(category, '') FROM providers WHERE app_type = ? AND id = ? LIMIT 1"
	ccSQLCurrentProvider = "SELECT id FROM providers WHERE app_type = ? AND is_current = 1 LIMIT 1"
	ccSQLFailoverIDs     = "SELECT id FROM providers WHERE app_type = ? AND in_failover_queue = 1"
	ccSQLAllProviderIDs  = "SELECT id FROM providers WHERE app_type = ? ORDER BY id"
)

// ccSQLProviderModels 从固定字段提取供应商声明的模型名。只读固定键，绝不读取
// 凭证字段；非字符串值由 ccStringValue 过滤。
const ccSQLProviderModels = "SELECT" +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_SMALL_FAST_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_OPUS_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_SONNET_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_HAIKU_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.model') END" +
	" FROM providers WHERE app_type = ? AND id = ? LIMIT 1"

// ccSQLUpstream 依次尝试供应商 settings_config 中的上游字段，取第一个非空值。
// Claude Desktop 供应商的上游同样存放在 $.env.ANTHROPIC_BASE_URL。
var ccSQLUpstream = []string{
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.base_url') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.baseURL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1",
	"SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.apiEndpoint') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1",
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
	models   []string
}

// officialFor 判断供应商是否为该应用的官方供应商。官方供应商通常没有第三方
// 上游，不能把空上游当成覆盖缺口。不同应用的官方 id 前缀不同（claude-official /
// claude-desktop-official）。
func (p ccProvider) officialFor(app string) bool {
	return strings.EqualFold(strings.TrimSpace(p.category), "official") || p.id == app+"-official"
}

// ccAppQuery 是单个应用的供应商解析参数。代理路由与 stack 均按应用独立，
// 当前供应商指针也来自各自的设置字段。
type ccAppQuery struct {
	app             string
	proxyRoute      string
	currentProvider string
	stackEnabled    bool
	stackMembers    []string
}

type ccAppState struct {
	candidateFound bool
	candidate      ccProvider
	members        []ccProvider
	memberMissing  bool
	failover       []ccProvider
	// all 是该应用在数据库中的全部供应商（按 id 排序），用于上报已配置但未
	// 生效的供应商。
	all []ccProvider
}

type ccDBState struct {
	schemaOK     bool
	proxyMissing bool
	proxy        ccProxyRow
	apps         map[string]ccAppState
}

// readCCDB 读取代理数据库。首次打开失败时把 db、-wal、-shm 复制到私有临时
// 目录后重试一次（WAL 模式下只读打开可能因缺少 shm 失败）；仍失败返回错误，
// 调用方上报 db_unreadable。
func readCCDB(ctx context.Context, path string, queries []ccAppQuery) (ccDBState, error) {
	state, err := ccRunDBQuery(ctx, path, queries)
	if err == nil {
		return state, nil
	}
	snapshot, snapErr := ccSnapshotDB(path)
	if snapErr != nil {
		return ccDBState{}, err
	}
	defer os.RemoveAll(snapshot)
	state, retryErr := ccRunDBQuery(ctx, filepath.Join(snapshot, filepath.Base(path)), queries)
	if retryErr != nil {
		return ccDBState{}, retryErr
	}
	return state, nil
}

func ccRunDBQuery(ctx context.Context, path string, queries []ccAppQuery) (ccDBState, error) {
	db, err := ccOpenReadOnly(ctx, path)
	if err != nil {
		return ccDBState{}, err
	}
	defer db.Close()
	return ccCollect(ctx, db, queries)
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

func ccCollect(ctx context.Context, db *sql.DB, queries []ccAppQuery) (ccDBState, error) {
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
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// 没有共享监听配置行：代理模式无法还原端点，但直连模式仍可上报供应商。
		state.schemaOK = true
		state.proxyMissing = true
	case err != nil:
		return state, err
	default:
		state.schemaOK = true
		state.proxy = ccProxyRow{
			proxyEnabled:  proxyEnabled == 1,
			listenAddress: listenAddress,
			listenPort:    listenPort,
			autoFailover:  autoFailover == 1,
		}
	}

	state.apps = make(map[string]ccAppState, len(queries))
	for _, query := range queries {
		appState, err := ccCollectApp(ctx, db, query, state.proxy, hasFailoverColumn)
		if err != nil {
			return state, err
		}
		state.apps[query.app] = appState
	}
	return state, nil
}

// ccCollectApp 解析单个应用的全部供应商、当前供应商、stack 成员与故障转移队列。
func ccCollectApp(ctx context.Context, db *sql.DB, query ccAppQuery, proxy ccProxyRow, hasFailoverColumn bool) (ccAppState, error) {
	var app ccAppState

	// 上报所有已配置供应商，而不只是当前在用项。只读取元数据、固定 URL 与
	// 固定模型字段，绝不整行 SELECT 或读取凭证。
	ids, err := ccQueryIDs(ctx, db, ccSQLAllProviderIDs, query.app)
	if err != nil {
		return app, err
	}
	byID := make(map[string]ccProvider, len(ids))
	for _, id := range ids {
		provider, err := ccLoadProvider(ctx, db, query.app, id)
		if err != nil {
			return app, err
		}
		if provider == nil {
			continue
		}
		byID[id] = *provider
		app.all = append(app.all, *provider)
	}

	candidateID, err := ccCandidateID(ctx, db, query)
	if err != nil {
		return app, err
	}
	if candidateID != "" {
		if candidate, ok := byID[candidateID]; ok {
			app.candidateFound = true
			app.candidate = candidate
		}
	}

	if query.stackEnabled && app.candidateFound {
		seen := map[string]bool{candidateID: true}
		for _, memberID := range query.stackMembers {
			if seen[memberID] {
				continue
			}
			member, ok := byID[memberID]
			if !ok || normalizeBase(member.upstream) == "" {
				app.memberMissing = true
				continue
			}
			seen[memberID] = true
			app.members = append(app.members, member)
		}
	}

	if proxy.autoFailover && hasFailoverColumn {
		seen := map[string]bool{candidateID: true}
		for _, member := range app.members {
			seen[member.id] = true
		}
		failoverIDs, err := ccQueryIDs(ctx, db, ccSQLFailoverIDs, query.app)
		if err != nil {
			return app, err
		}
		for _, id := range failoverIDs {
			if seen[id] {
				continue
			}
			extra, ok := byID[id]
			if !ok || normalizeBase(extra.upstream) == "" {
				continue
			}
			seen[id] = true
			app.failover = append(app.failover, extra)
		}
	}

	return app, nil
}

// ccCandidateID 按 live-state 主路由 → settings 直连供应商 → is_current
// 的顺序确定当前供应商，只返回该应用库中真实存在的 id。
func ccCandidateID(ctx context.Context, db *sql.DB, query ccAppQuery) (string, error) {
	for _, id := range []string{query.proxyRoute, query.currentProvider} {
		if id == "" {
			continue
		}
		exists, err := ccProviderExists(ctx, db, query.app, id)
		if err != nil {
			return "", err
		}
		if exists {
			return id, nil
		}
	}
	var id string
	err := db.QueryRowContext(ctx, ccSQLCurrentProvider, query.app).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

func ccProviderExists(ctx context.Context, db *sql.DB, app, id string) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, ccSQLProviderExists, app, id).Scan(&one)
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
func ccLoadProvider(ctx context.Context, db *sql.DB, app, id string) (*ccProvider, error) {
	var provider ccProvider
	err := db.QueryRowContext(ctx, ccSQLProviderMeta, app, id).Scan(&provider.id, &provider.name, &provider.category)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, query := range ccSQLUpstream {
		var value any
		err := db.QueryRowContext(ctx, query, app, id).Scan(&value)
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

	// 模型名是展示用元数据，尽力读取；提取失败不影响上游解析。
	var models [6]any
	err = db.QueryRowContext(ctx, ccSQLProviderModels, app, id).Scan(
		&models[0], &models[1], &models[2], &models[3], &models[4], &models[5],
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	for _, value := range models {
		if text, ok := ccStringValue(value); ok {
			provider.models = appendUniqueString(provider.models, text)
		}
	}
	return &provider, nil
}

// appendUniqueString 追加去空白后的非空字符串，保持首次出现顺序并去重。
func appendUniqueString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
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

func ccQueryIDs(ctx context.Context, db *sql.DB, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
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
