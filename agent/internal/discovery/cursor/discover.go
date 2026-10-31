// Package cursor 实现 Cursor 的只读资产发现：cursor-agent 安装、用户级
// hooks.json 与 mcp.json、extensions 清单、项目 .cursor/rules、项目 mcp.json
// 与 AGENTS.md。敏感凭证值（env/header/token 值）绝不采集；规则、MCP 配置与
// 指令文件只作为来源证据记录哈希和元数据，不上传正文。
package cursor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "cursor"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// Options 提供发现所需的根目录。形如 lookPath/runVersion 的未导出字段仅供
// 测试注入，生产环境保持零值即可。
type Options struct {
	Home       string
	Workspaces []string

	lookPath   func(string) (string, error)
	runVersion func(context.Context, string) ([]byte, error)
}

// Discover 扫描 Cursor 资产并返回快照。Complete 按来源汇总：文件不存在或未
// 安装 Cursor 属于“成功扫描且没有该资产”；只有存在但读取/解析失败、扩展缺少
// 清单或版本探测失败才使扫描不完整，避免 Backend 据此推断资产移除。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverInstall(ctx, opts) },
		func() ([]inventory.Asset, bool) { return discoverHooksFile(opts) },
		func() ([]inventory.Asset, bool) { return discoverMCP(opts) },
		func() ([]inventory.Asset, bool) { return discoverExtensions(opts) },
		func() ([]inventory.Asset, bool) { return discoverRules(opts) },
		func() ([]inventory.Asset, bool) { return discoverAgentsMD(opts) },
	}

	complete := true
	var assets []inventory.Asset
	for _, scan := range scans {
		got, ok := scan()
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:      "cursor-" + now.Format("20060102T150405"),
		SourceScope: productID,
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

func cursorHomeFor(opts Options) string {
	if opts.Home == "" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".cursor")
	}
	return filepath.Join(opts.Home, ".cursor")
}

// discoverInstall 发现 cursor-agent CLI 安装资产，只记录产品版本与安装路径。
func discoverInstall(ctx context.Context, opts Options) ([]inventory.Asset, bool) {
	scope := scopedScope("cursor-install", opts.Home)
	lookPath := opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err := resolveCursorBinary(opts.Home, lookPath)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, true
		}
		return nil, false
	}
	a := newAsset(inventory.AssetAgent, scope, "cursor:install:cli")
	a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.Metadata = map[string]any{
		"surface":      "cli",
		"command":      "cursor-agent",
		"install_path": path,
	}
	version, verr := runCursorVersion(ctx, opts, path)
	switch {
	case verr != nil:
		a.Metadata["version_error"] = verr.Error()
		return []inventory.Asset{a}, false
	case version == "":
		a.Metadata["version_unparsed"] = true
		return []inventory.Asset{a}, false
	default:
		a.ProductVersion = version
	}
	return []inventory.Asset{a}, true
}

func resolveCursorBinary(home string, lookPath func(string) (string, error)) (string, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var checkErr error
	if lookPath != nil {
		if path, err := lookPath("cursor-agent"); err == nil && path != "" {
			return path, nil
		} else if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
			checkErr = err
		}
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "cursor-agent"),
		filepath.Join(home, ".cursor", "bin", "cursor-agent"),
		"/opt/homebrew/bin/cursor-agent",
		"/usr/local/bin/cursor-agent",
		"/usr/bin/cursor-agent",
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		switch {
		case err == nil && !info.IsDir() && info.Mode()&0o111 != 0:
			return candidate, nil
		case err != nil && !os.IsNotExist(err) && checkErr == nil:
			checkErr = err
		}
	}
	if checkErr != nil {
		return "", checkErr
	}
	return "", exec.ErrNotFound
}

func runCursorVersion(ctx context.Context, opts Options, path string) (string, error) {
	if opts.runVersion != nil {
		out, err := opts.runVersion(ctx, path)
		if err != nil {
			return "", err
		}
		return parseVersionOutput(string(out)), nil
	}
	cctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("执行 cursor-agent --version 失败：%w", err)
	}
	return parseVersionOutput(string(out)), nil
}

// parseVersionOutput 容错解析版本输出：取第一个带点的数字片段，否则返回首行摘要。
func parseVersionOutput(out string) string {
	for _, field := range strings.Fields(out) {
		field = strings.Trim(field, "(),;:[]")
		field = strings.TrimPrefix(field, "v")
		field = strings.TrimPrefix(field, "V")
		if field == "" || field[0] < '0' || field[0] > '9' {
			continue
		}
		if strings.Contains(field, ".") {
			return field
		}
	}
	line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	return line
}

// discoverHooksFile 只记录用户级 hooks.json 的 schema 版本与事件名；hook 命令
// 正文不进入资产。
func discoverHooksFile(opts Options) ([]inventory.Asset, bool) {
	path := filepath.Join(cursorHomeFor(opts), "hooks.json")
	scope := scopedScope("cursor-user-hooks", opts.Home)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		a := brokenHooksAsset(path, scope, inventory.PermissionDenied, "读取 hooks.json 失败："+err.Error())
		return []inventory.Asset{a}, false
	}
	a := newAsset(inventory.AssetHook, scope, "cursor:hooks:hooks.json")
	a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	var root struct {
		Version int                        `json:"version"`
		Hooks   map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{"source": "hooks_json", "configured": true, "reason": "hooks.json 解析失败，可能不是合法 JSON"}
		return []inventory.Asset{a}, false
	}
	events := make([]string, 0, len(root.Hooks))
	for name := range root.Hooks {
		events = append(events, name)
	}
	sort.Strings(events)
	meta := map[string]any{
		"source":         "hooks_json",
		"configured":     true,
		"event_count":    len(events),
		"events":         events,
		"schema_version": root.Version,
	}
	if root.Version == 0 {
		meta["version_missing"] = true
	}
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

func brokenHooksAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetHook, scope, "cursor:hooks:hooks.json")
	a.AssetID = assetID(inventory.AssetHook, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"source": "hooks_json", "reason": reason}
	return a
}

// discoverMCP 解析用户级 ~/.cursor/mcp.json 与项目 .cursor/mcp.json。
func discoverMCP(opts Options) ([]inventory.Asset, bool) {
	type source struct {
		path      string
		scope     string
		keyPrefix string
	}
	sources := []source{{
		path:      filepath.Join(cursorHomeFor(opts), "mcp.json"),
		scope:     scopedScope("cursor-user-mcp", opts.Home),
		keyPrefix: "cursor:mcp:",
	}}
	for _, ws := range opts.Workspaces {
		sources = append(sources, source{
			path:      filepath.Join(ws, ".cursor", "mcp.json"),
			scope:     scopedScope("cursor-project-mcp", ws),
			keyPrefix: "cursor:mcp:" + shortFingerprint(ws) + "/",
		})
	}
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		got, ok := parseMCP(s.path, s.scope, s.keyPrefix)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

func parseMCP(path, scope, keyPrefix string) ([]inventory.Asset, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{brokenMCPAsset(path, scope, inventory.PermissionDenied, "读取 MCP 配置失败："+err.Error())}, false
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return []inventory.Asset{brokenMCPAsset(path, scope, inventory.PermissionUnsupported, "MCP 配置解析失败，可能不是合法 JSON")}, false
	}
	sourceHash := hashBytes(data)
	complete := true
	names := make([]string, 0, len(root.MCPServers))
	for name := range root.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	var assets []inventory.Asset
	for _, name := range names {
		var server struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			URL     string            `json:"url"`
			Env     map[string]string `json:"env"`
			Headers map[string]string `json:"headers"`
		}
		a := newAsset(inventory.AssetMCPServer, scope, keyPrefix+name)
		a.AssetID = assetID(inventory.AssetMCPServer, scope+":"+a.SourceKey)
		a.SourcePath = path
		a.SourceHash = sourceHash
		if json.Unmarshal(root.MCPServers[name], &server) != nil {
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"name": name, "reason": "MCP server 定义解析失败"}
			assets = append(assets, a)
			complete = false
			continue
		}
		meta := map[string]any{
			"name":      name,
			"transport": mcpTransport(server.Type, server.URL),
			"command":   server.Command,
		}
		if redacted, didRedact := redactArgs(server.Args); len(redacted) > 0 {
			meta["args"] = redacted
			if didRedact {
				meta["args_redacted"] = true
			}
		}
		if server.URL != "" {
			meta["endpoint"] = normalizeEndpoint(server.URL)
		}
		// 只记录 env/headers 键名与存在性，值绝不采集。
		if len(server.Env) > 0 {
			meta["env_keys"] = keyPresence(server.Env)
		}
		if len(server.Headers) > 0 {
			meta["header_keys"] = keyPresence(server.Headers)
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, complete
}

func mcpTransport(kind, endpoint string) string {
	if kind != "" {
		return kind
	}
	if endpoint != "" {
		return "sse"
	}
	return "stdio"
}

func brokenMCPAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "cursor:mcp-config")
	a.AssetID = assetID(inventory.AssetMCPServer, scope+":cursor:mcp-config")
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// discoverExtensions 只列出 ~/.cursor/extensions 下的扩展目录与 package.json
// 清单字段；扩展源码不读取、不上传。
func discoverExtensions(opts Options) ([]inventory.Asset, bool) {
	root := filepath.Join(cursorHomeFor(opts), "extensions")
	scope := scopedScope("cursor-user-extensions", opts.Home)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{brokenExtensionAsset(root, scope, inventory.PermissionDenied, "读取 Cursor extensions 目录失败："+err.Error())}, false
	}
	complete := true
	var assets []inventory.Asset
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		manifestPath := filepath.Join(dir, "package.json")
		a := newAsset(inventory.AssetPlugin, scope, "cursor:extension:"+entry.Name())
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = manifestPath
		meta := map[string]any{
			"extension_id":     entry.Name(),
			"manifest":         "package.json",
			"content_uploaded": false,
		}
		data, readErr := os.ReadFile(manifestPath)
		if readErr != nil {
			a.Metadata = meta
			if os.IsNotExist(readErr) {
				a.PermissionState = inventory.PermissionUnsupported
				meta["reason"] = "扩展目录缺少 package.json 清单"
			} else {
				a.PermissionState = inventory.PermissionDenied
				meta["reason"] = "读取扩展清单失败：" + readErr.Error()
			}
			a.Confidence = 0.5
			assets = append(assets, a)
			complete = false
			continue
		}
		var manifest struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			Publisher   string `json:"publisher"`
			Version     string `json:"version"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			meta["reason"] = "扩展清单解析失败，可能不是合法 JSON"
			a.Metadata = meta
			assets = append(assets, a)
			complete = false
			continue
		}
		a.SourceHash = hashBytes(data)
		a.Version = manifest.Version
		meta["name"] = manifest.Name
		meta["display_name"] = manifest.DisplayName
		meta["publisher"] = manifest.Publisher
		meta["version"] = manifest.Version
		a.Metadata = meta
		assets = append(assets, a)
	}
	return assets, complete
}

func brokenExtensionAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetPlugin, scope, "cursor:extension:root")
	a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}

// discoverRules 扫描每个项目 .cursor/rules/** 下的规则文件，只记录哈希与
// 元数据，不上传规则正文。
func discoverRules(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, ws := range opts.Workspaces {
		root := filepath.Join(ws, ".cursor", "rules")
		scope := scopedScope("cursor-project-rules", ws)
		fp := shortFingerprint(ws)
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			a := newAsset(inventory.AssetPrompt, scope, "cursor:rule:"+fp+"/root")
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = root
			a.PermissionState = inventory.PermissionDenied
			a.Confidence = 0.5
			a.Metadata = map[string]any{"kind": "cursor_rule", "reason": "读取 rules 目录失败：" + err.Error()}
			assets = append(assets, a)
			complete = false
			continue
		}
		if !info.IsDir() {
			a := newAsset(inventory.AssetPrompt, scope, "cursor:rule:"+fp+"/root")
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = root
			a.PermissionState = inventory.PermissionUnsupported
			a.Confidence = 0.5
			a.Metadata = map[string]any{"kind": "cursor_rule", "reason": "rules 路径不是目录"}
			assets = append(assets, a)
			complete = false
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				complete = false
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".git", "cache":
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				complete = false
				return nil
			}
			key := "cursor:rule:" + fp + "/" + filepath.ToSlash(rel)
			a := newAsset(inventory.AssetPrompt, scope, key)
			a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.Metadata = map[string]any{
				"name":             d.Name(),
				"relative_path":    filepath.ToSlash(rel),
				"kind":             "cursor_rule",
				"content_uploaded": false,
			}
			hash, hashErr := fileHash(path)
			if hashErr != nil {
				a.PermissionState = inventory.PermissionDenied
				a.Confidence = 0.5
				a.Metadata["reason"] = "读取规则文件失败：" + hashErr.Error()
				assets = append(assets, a)
				complete = false
				return nil
			}
			a.SourceHash = hash
			assets = append(assets, a)
			return nil
		})
	}
	return assets, complete
}

// discoverAgentsMD 记录项目根目录 AGENTS.md，只保留哈希与元数据。
func discoverAgentsMD(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, ws := range opts.Workspaces {
		path := filepath.Join(ws, "AGENTS.md")
		scope := scopedScope("cursor-project-agents", ws)
		key := "cursor:agents:" + shortFingerprint(ws) + "/AGENTS.md"
		a, found, ok := readInstructionAsset(path, scope, key)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, a)
		}
	}
	return assets, complete
}

func readInstructionAsset(path, scope, key string) (inventory.Asset, bool, bool) {
	hash, err := fileHash(path)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		a := newAsset(inventory.AssetPrompt, scope, key)
		a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = path
		a.PermissionState = inventory.PermissionDenied
		a.Confidence = 0.5
		a.Metadata = map[string]any{"name": "AGENTS.md", "kind": "agents_md", "reason": "读取 AGENTS.md 失败：" + err.Error()}
		return a, true, false
	}
	a := newAsset(inventory.AssetPrompt, scope, key)
	a.AssetID = assetID(inventory.AssetPrompt, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hash
	a.Metadata = map[string]any{
		"name":             "AGENTS.md",
		"kind":             "agents_md",
		"content_uploaded": false,
	}
	return a, true, true
}

// newAsset builds an asset in the cursor product namespace.
func newAsset(assetType inventory.AssetType, sourceScope, sourceKey string) inventory.Asset {
	return inventory.Asset{
		AssetType:       assetType,
		SourceScope:     sourceScope,
		SourceKey:       sourceKey,
		PermissionState: inventory.PermissionObserved,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		ObservedAt:      time.Now().UTC(),
		Confidence:      1,
	}
}

// assetID 绑定 cursor 产品命名空间与来源范围，避免与其他产品或其他 home 的
// 同类资产冲突。输出为 32 位十六进制（Backend assets.id 接受无连字符 uuid）。
func assetID(assetType inventory.AssetType, sourceKey string) string {
	sum := sha256.Sum256([]byte("cursor\x00" + string(assetType) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

func scopedScope(base, root string) string {
	return base + ":" + filepath.ToSlash(filepath.Clean(root))
}

func shortFingerprint(value string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(value)))
	return hex.EncodeToString(sum[:4])
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return hashBytes(b), nil
}

func dedupeAssets(assets []inventory.Asset) []inventory.Asset {
	index := make(map[string]int, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		key := dedupeKey(a)
		if i, ok := index[key]; ok {
			out[i] = mergeAsset(out[i], a)
			continue
		}
		index[key] = len(out)
		out = append(out, a)
	}
	return out
}

func dedupeKey(a inventory.Asset) string {
	product := a.AgentProduct
	if product == "" {
		product = productID
	}
	return product + "\x00" + string(a.AssetType) + "\x00" + a.SourceScope + "\x00" + a.SourceKey
}

func mergeAsset(dst, src inventory.Asset) inventory.Asset {
	if dst.SourcePath == "" {
		dst.SourcePath = src.SourcePath
	}
	if dst.SourceHash == "" {
		dst.SourceHash = src.SourceHash
	}
	if dst.ContentHash == "" {
		dst.ContentHash = src.ContentHash
	}
	if dst.ProductVersion == "" {
		dst.ProductVersion = src.ProductVersion
	}
	if dst.Metadata == nil {
		dst.Metadata = make(map[string]any)
	}
	for k, v := range src.Metadata {
		if _, ok := dst.Metadata[k]; !ok {
			dst.Metadata[k] = v
		}
	}
	if src.PermissionState == inventory.PermissionObserved && dst.PermissionState != inventory.PermissionObserved {
		dst.PermissionState = inventory.PermissionObserved
	}
	if src.Confidence > dst.Confidence {
		dst.Confidence = src.Confidence
	}
	return dst
}

func sortAssets(assets []inventory.Asset) {
	sort.SliceStable(assets, func(i, j int) bool {
		a, b := assets[i], assets[j]
		if a.AssetType != b.AssetType {
			return a.AssetType < b.AssetType
		}
		if a.SourceScope != b.SourceScope {
			return a.SourceScope < b.SourceScope
		}
		if a.SourceKey != b.SourceKey {
			return a.SourceKey < b.SourceKey
		}
		return a.AssetID < b.AssetID
	})
}

func keyPresence(m map[string]string) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v != ""
	}
	return out
}

// normalizeEndpoint 归一化为 scheme://host:port/path，去除 query、fragment 与 userinfo。
func normalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

var sensitiveArgNames = map[string]bool{
	"token":         true,
	"token_key":     true,
	"key":           true,
	"apikey":        true,
	"secret":        true,
	"password":      true,
	"passwd":        true,
	"pass":          true,
	"auth":          true,
	"authorization": true,
	"credential":    true,
	"credentials":   true,
}

var sensitiveMarkers = []string{
	"apikey", "apitoken", "authtoken", "accesskey", "secretkey", "privatekey", "password", "token", "secret",
}

// redactArgs 把 MCP 启动参数中明显的凭证值替换为 [已脱敏]。
func redactArgs(args []string) (redacted []string, didRedact bool) {
	if len(args) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(args))
	skipNext := false
	for i, arg := range args {
		if skipNext {
			skipNext = false
			out = append(out, "[已脱敏]")
			didRedact = true
			continue
		}
		if value, ok := redactBearer(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if value, ok := redactHeaderAssignment(arg); ok {
			out = append(out, value)
			didRedact = true
			continue
		}
		if eq := strings.Index(arg, "="); eq > 0 && !strings.HasPrefix(arg, "-") {
			if containsSensitiveMarker(arg[:eq]) {
				out = append(out, arg[:eq]+"=[已脱敏]")
				didRedact = true
				continue
			}
		}
		if isSensitiveFlag(arg) {
			if eq := strings.Index(arg, "="); eq >= 0 {
				out = append(out, arg[:eq+1]+"[已脱敏]")
				didRedact = true
				continue
			}
			out = append(out, arg)
			if i+1 < len(args) {
				skipNext = true
				didRedact = true
			}
			continue
		}
		out = append(out, arg)
	}
	return out, didRedact
}

func redactBearer(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	idx := strings.Index(lower, "bearer ")
	if idx < 0 || strings.TrimSpace(arg[idx+len("bearer "):]) == "" {
		return "", false
	}
	return arg[:idx] + "Bearer [已脱敏]", true
}

func redactHeaderAssignment(arg string) (string, bool) {
	lower := strings.ToLower(arg)
	for _, name := range []string{"authorization", "proxy-authorization", "x-api-key", "x-auth-token", "api-key"} {
		if !strings.HasPrefix(lower, name) {
			continue
		}
		rest := arg[len(name):]
		if strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") {
			if strings.TrimSpace(rest[1:]) == "" {
				return "", false
			}
			return arg[:len(name)] + string(rest[0]) + " [已脱敏]", true
		}
	}
	return "", false
}

func isSensitiveFlag(arg string) bool {
	if !strings.HasPrefix(arg, "-") || len(arg) < 2 {
		return false
	}
	if arg == "-k" {
		return true
	}
	name := strings.ToLower(strings.TrimLeft(arg, "-"))
	if eq := strings.Index(name, "="); eq >= 0 {
		name = name[:eq]
	}
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	for _, part := range parts {
		if sensitiveArgNames[part] {
			return true
		}
	}
	return containsSensitiveMarker(name)
}

func containsSensitiveMarker(name string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name))
	for _, marker := range sensitiveMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}
