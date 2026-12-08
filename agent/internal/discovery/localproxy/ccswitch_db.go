package localproxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
	_ "modernc.org/sqlite"
)

// 只读访问 cc-switch.db。SQL 全部为常量；JSON 只通过 json_valid + json_extract
// 读取固定字段，绝不 SELECT 整行、settings 表、profiles、备份或请求日志。
// providers 查询全部按 app_type 绑定参数；代理监听按 app_type 读取自己的
// proxy_config 行（claude-desktop 与 claude 共用 claude 行）。
const (
	ccSQLTables          = "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('providers', 'proxy_config')"
	ccSQLProviderColumns = "SELECT name FROM pragma_table_info('providers')"
	ccSQLProxyConfigs    = "SELECT app_type, COALESCE(proxy_enabled, 0), COALESCE(listen_address, ''), COALESCE(listen_port, 0), COALESCE(auto_failover_enabled, 0) FROM proxy_config"
	ccSQLAppTypes        = "SELECT DISTINCT app_type FROM providers ORDER BY app_type"
	ccSQLProviderExists  = "SELECT 1 FROM providers WHERE app_type = ? AND id = ? LIMIT 1"
	ccSQLProviderMeta    = "SELECT id, COALESCE(name, ''), COALESCE(category, '') FROM providers WHERE app_type = ? AND id = ? LIMIT 1"
	ccSQLCurrentProvider = "SELECT id FROM providers WHERE app_type = ? AND is_current = 1 LIMIT 1"
	ccSQLFailoverIDs     = "SELECT id FROM providers WHERE app_type = ? AND in_failover_queue = 1"
	ccSQLAllProviderIDs  = "SELECT id FROM providers WHERE app_type = ? ORDER BY id"
)

// ccUpstreamQuery 是一个固定上游字段。field 只作为证据元数据上报，不包含
// 字段值之外的配置内容。
type ccUpstreamQuery struct {
	field string
	sql   string
}

// ccSQLUpstreams 依次尝试各应用常见的上游字段，取第一个非空值。字段清单
// 覆盖 Claude（ANTHROPIC_BASE_URL）、Gemini（GOOGLE_GEMINI_BASE_URL）、
// Hermes/OpenClaw/Pi 等（base_url）以及通用兼容字段。
var ccSQLUpstreams = []ccUpstreamQuery{
	{"env.ANTHROPIC_BASE_URL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"env.GOOGLE_GEMINI_BASE_URL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.GOOGLE_GEMINI_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"env.GEMINI_BASE_URL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.GEMINI_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"env.OPENAI_BASE_URL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.OPENAI_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"env.XAI_BASE_URL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.XAI_BASE_URL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"base_url", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.base_url') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"baseURL", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.baseURL') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
	{"apiEndpoint", "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.apiEndpoint') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"},
}

// ccSQLConfigText 只读取 Codex/Grok 等应用的 config 字符串（TOML），用于
// 提取 base_url 与 model。整段 config 不落日志、不进入资产。
const ccSQLConfigText = "SELECT CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.config') END FROM providers WHERE app_type = ? AND id = ? LIMIT 1"

// ccSQLProviderModels 从固定字段提取供应商声明的模型名。只读固定键，绝不
// 读取凭证字段；非字符串值由 ccStringValue 过滤，数组由 ccModelNames 解析。
const ccSQLProviderModels = "SELECT" +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_SMALL_FAST_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_OPUS_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_SONNET_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.ANTHROPIC_DEFAULT_HAIKU_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.env.GEMINI_MODEL') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.default_model') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.model') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.config.model.name') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.models') END," +
	" CASE WHEN json_valid(settings_config) THEN json_extract(settings_config, '$.modelCatalog.models') END" +
	" FROM providers WHERE app_type = ? AND id = ? LIMIT 1"

// ccTOMLConfig 只声明从供应商 config（TOML）中提取的字段。Codex 把上游写在
// [model_providers.<id>].base_url；其他应用可能使用顶层 base_url。
type ccTOMLConfig struct {
	BaseURL        string `toml:"base_url"`
	Model          string `toml:"model"`
	ModelProvider  string `toml:"model_provider"`
	ModelProviders map[string]struct {
		BaseURL string `toml:"base_url"`
	} `toml:"model_providers"`
}

type ccProxyRow struct {
	proxyEnabled  bool
	listenAddress string
	listenPort    int
	autoFailover  bool
}

// ccProvider 只保留路由展示需要的元数据与真实上游，不含任何凭证。
type ccProvider struct {
	id            string
	name          string
	category      string
	upstream      string
	upstreamField string
	models        []string
}

// officialFor 判断供应商是否为该应用的官方供应商。官方供应商通常没有第三方
// 上游，不能把空上游当成覆盖缺口。不同应用的官方 id 前缀不同。
func (p ccProvider) officialFor(app string) bool {
	return strings.EqualFold(strings.TrimSpace(p.category), "official") || p.id == app+"-official"
}

// ccAppSeed 是单个应用的路由线索：live-state 状态与 settings 中的直连指针。
// 供应商列表由数据库按 app_type 枚举，数据库中的每个应用都会成为一条输入。
type ccAppSeed struct {
	app             string
	live            ccLiveApp
	currentProvider string
}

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
	schemaOK bool
	// proxies 以 app_type 为键；claude-desktop 不在表中，读取时回退 claude。
	proxies map[string]ccProxyRow
	apps    map[string]ccAppState
}

// proxyFor 返回应用的代理监听配置。Claude Desktop 与 Claude Code 共用同一
// 代理进程和 proxy_config 行。
func (s ccDBState) proxyFor(app string) (ccProxyRow, bool) {
	if row, ok := s.proxies[app]; ok {
		return row, true
	}
	if app == AppClaudeDesktop {
		row, ok := s.proxies[AppClaude]
		return row, ok
	}
	return ccProxyRow{}, false
}

// readCCDB 读取代理数据库。首次打开失败时把 db、-wal、-shm 复制到私有临时
// 目录后重试一次（WAL 模式下只读打开可能因缺少 shm 失败）；仍失败返回错误，
// 调用方上报 db_unreadable。
func readCCDB(ctx context.Context, path string, seeds []ccAppSeed) (ccDBState, error) {
	state, err := ccRunDBQuery(ctx, path, seeds)
	if err == nil {
		return state, nil
	}
	snapshot, snapErr := ccSnapshotDB(path)
	if snapErr != nil {
		return ccDBState{}, err
	}
	defer os.RemoveAll(snapshot)
	state, retryErr := ccRunDBQuery(ctx, filepath.Join(snapshot, filepath.Base(path)), seeds)
	if retryErr != nil {
		return ccDBState{}, retryErr
	}
	return state, nil
}

func ccRunDBQuery(ctx context.Context, path string, seeds []ccAppSeed) (ccDBState, error) {
	db, err := ccOpenReadOnly(ctx, path)
	if err != nil {
		return ccDBState{}, err
	}
	defer db.Close()
	return ccCollect(ctx, db, seeds)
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

func ccCollect(ctx context.Context, db *sql.DB, seeds []ccAppSeed) (ccDBState, error) {
	var state ccDBState

	tables, err := ccQueryNames(ctx, db, ccSQLTables)
	if err != nil {
		return state, err
	}
	if !tables["providers"] {
		return state, nil
	}

	columns, err := ccQueryNames(ctx, db, ccSQLProviderColumns)
	if err != nil {
		return state, err
	}
	hasFailoverColumn := columns["in_failover_queue"]
	state.schemaOK = true

	// 代理监听按应用读取自己的行；proxy_config 缺失时仍可上报直连供应商。
	state.proxies = map[string]ccProxyRow{}
	if tables["proxy_config"] {
		rows, err := db.QueryContext(ctx, ccSQLProxyConfigs)
		if err != nil {
			return state, err
		}
		for rows.Next() {
			var app, listenAddress string
			var proxyEnabled, listenPort, autoFailover int
			if err := rows.Scan(&app, &proxyEnabled, &listenAddress, &listenPort, &autoFailover); err != nil {
				rows.Close()
				return state, err
			}
			if app = strings.TrimSpace(app); app == "" {
				continue
			}
			state.proxies[app] = ccProxyRow{
				proxyEnabled:  proxyEnabled == 1,
				listenAddress: listenAddress,
				listenPort:    listenPort,
				autoFailover:  autoFailover == 1,
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return state, err
		}
		rows.Close()
	}

	dbApps, err := ccQueryIDs(ctx, db, ccSQLAppTypes)
	if err != nil {
		return state, err
	}
	seedByApp := make(map[string]ccAppSeed, len(seeds))
	for _, seed := range seeds {
		if seed.app != "" {
			seedByApp[seed.app] = seed
		}
	}
	appSet := make(map[string]struct{}, len(dbApps)+len(seeds))
	for _, app := range dbApps {
		appSet[app] = struct{}{}
	}
	for _, seed := range seeds {
		if seed.app != "" {
			appSet[seed.app] = struct{}{}
		}
	}
	apps := make([]string, 0, len(appSet))
	for app := range appSet {
		apps = append(apps, app)
	}
	sort.Strings(apps)

	state.apps = make(map[string]ccAppState, len(apps))
	for _, app := range apps {
		seed := seedByApp[app]
		seed.app = app
		proxy, _ := state.proxyFor(app)
		appState, err := ccCollectApp(ctx, db, ccAppQuery{
			app:             app,
			proxyRoute:      seed.live.proxyRoute,
			currentProvider: seed.currentProvider,
			stackEnabled:    seed.live.stack != nil && seed.live.stack.enabled,
			stackMembers:    ccStackMemberIDs(seed.live.stack),
		}, proxy, hasFailoverColumn)
		if err != nil {
			return state, err
		}
		state.apps[app] = appState
	}
	return state, nil
}

// ccStackMemberIDs 只提取可解析的 stack 成员 id；无法解析的成员由调用方
// 通过 memberUnparsed 单独标记。
func ccStackMemberIDs(stack *ccStack) []string {
	ids, _ := ccStackMembers(stack)
	return ids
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
	for _, query := range ccSQLUpstreams {
		var value any
		err := db.QueryRowContext(ctx, query.sql, app, id).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if text, ok := ccStringValue(value); ok && strings.TrimSpace(text) != "" {
			provider.upstream = text
			provider.upstreamField = query.field
			break
		}
	}

	// Codex/Grok 等应用把上游与模型写在 config（TOML）里；只提取 base_url 与
	// model，整段配置不进入资产或日志。
	configDoc, hasConfig := ccLoadTOMLConfig(ctx, db, app, id)
	if provider.upstream == "" && hasConfig {
		if upstream, ok := configDoc.upstream(); ok {
			provider.upstream = upstream
			provider.upstreamField = "config.model_providers.base_url"
		}
	}
	if hasConfig {
		provider.models = appendUniqueString(provider.models, configDoc.Model)
	}

	// 模型名是展示用元数据，尽力读取；提取失败不影响上游解析。
	var values [11]any
	err = db.QueryRowContext(ctx, ccSQLProviderModels, app, id).Scan(
		&values[0], &values[1], &values[2], &values[3], &values[4],
		&values[5], &values[6], &values[7], &values[8], &values[9], &values[10],
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	for i, value := range values {
		switch i {
		case 9:
			for _, name := range ccModelNames(value, []string{"id", "name", "model"}) {
				provider.models = appendUniqueString(provider.models, name)
			}
		case 10:
			for _, name := range ccModelNames(value, []string{"model", "displayName", "id", "name"}) {
				provider.models = appendUniqueString(provider.models, name)
			}
		default:
			if text, ok := ccStringValue(value); ok {
				provider.models = appendUniqueString(provider.models, text)
			}
		}
	}
	return &provider, nil
}

// ccLoadTOMLConfig 读取并解析供应商 config（TOML）。字段缺失、非字符串或
// 非法 TOML 都只是没有可用信息，不构成读取失败。
func ccLoadTOMLConfig(ctx context.Context, db *sql.DB, app, id string) (ccTOMLConfig, bool) {
	var value any
	err := db.QueryRowContext(ctx, ccSQLConfigText, app, id).Scan(&value)
	if err != nil {
		return ccTOMLConfig{}, false
	}
	text, ok := ccStringValue(value)
	if !ok || strings.TrimSpace(text) == "" {
		return ccTOMLConfig{}, false
	}
	var doc ccTOMLConfig
	if _, err := toml.Decode(text, &doc); err != nil {
		return ccTOMLConfig{}, false
	}
	return doc, true
}

// upstream 返回 TOML 中当前 provider 的 base_url，其次按 id 排序取第一个
// 非空 model_providers 地址，最后回退顶层 base_url。
func (c ccTOMLConfig) upstream() (string, bool) {
	if c.ModelProvider != "" {
		if entry, ok := c.ModelProviders[c.ModelProvider]; ok {
			if value := strings.TrimSpace(entry.BaseURL); value != "" {
				return value, true
			}
		}
	}
	ids := make([]string, 0, len(c.ModelProviders))
	for id := range c.ModelProviders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if value := strings.TrimSpace(c.ModelProviders[id].BaseURL); value != "" {
			return value, true
		}
	}
	if value := strings.TrimSpace(c.BaseURL); value != "" {
		return value, true
	}
	return "", false
}

// ccModelNames 解析 JSON 数组中的模型名。支持字符串条目和对象条目；只读取
// 指定键的字符串值，非字符串值忽略。
func ccModelNames(value any, keys []string) []string {
	text, ok := ccStringValue(value)
	if !ok || strings.TrimSpace(text) == "" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(text), &items); err != nil {
		return nil
	}
	var names []string
	for _, item := range items {
		var text string
		if err := json.Unmarshal(item, &text); err == nil {
			names = appendUniqueString(names, text)
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(item, &obj); err != nil {
			continue
		}
		for _, key := range keys {
			raw, ok := obj[key]
			if !ok {
				continue
			}
			var text string
			if err := json.Unmarshal(raw, &text); err == nil {
				names = appendUniqueString(names, text)
			}
		}
	}
	return names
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
