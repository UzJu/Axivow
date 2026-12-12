package mcpinventory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/UzJu/Axivow/agent/internal/discovery/mcptools"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	listedScopePrefix = "mcp-tool:listed:"
	probeTimeout      = 12 * time.Second
	workerCount       = 4
)

type target struct {
	index  int
	name   string
	source string
	config serverConfig
}

type probeResult struct {
	target target
	tools  []tool
	err    error
}

// Collect appends tool assets to the product snapshot using the configurations
// that its own adapter discovered. A single connection failure cannot make a
// different server's successful inventory incomplete or erase its assets.
func Collect(ctx context.Context, home string, snapshot *inventory.Snapshot) {
	if ctx.Err() != nil {
		return
	}
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return
	}
	home = resolvedHome
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	jobs := collectTargets(home, snapshot)
	if len(jobs) == 0 {
		return
	}
	env := userEnvironment(home)
	input := make(chan target, len(jobs))
	output := make(chan probeResult, len(jobs))
	for _, job := range jobs {
		input <- job
	}
	close(input)
	var workers sync.WaitGroup
	for i := 0; i < min(workerCount, len(jobs)); i++ {
		workers.Go(func() {
			for job := range input {
				probeCtx, done := context.WithTimeout(ctx, probeTimeout)
				tools, err := probe(probeCtx, job, home, env)
				done()
				output <- probeResult{target: job, tools: tools, err: err}
			}
		})
	}
	workers.Wait()
	close(output)
	results := make([]probeResult, 0, len(jobs))
	for result := range output {
		results = append(results, result)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].target.index < results[j].target.index })
	for _, result := range results {
		applyResult(snapshot, result)
	}
}

func collectTargets(home string, snapshot *inventory.Snapshot) []target {
	type configFile struct {
		servers map[string]json.RawMessage
		err     error
	}
	files := map[string]configFile{}
	// Claude Code local scope lives under projects["<path>"].mcpServers in the
	// same file. Parse that file once per scan, then pick the project entry.
	localServers := map[string]map[string]map[string]json.RawMessage{}
	localErr := map[string]error{}
	var jobs []target
	for i := range snapshot.Assets {
		asset := &snapshot.Assets[i]
		if asset.AssetType != inventory.AssetMCPServer || asset.PermissionState != inventory.PermissionObserved {
			continue
		}
		kind, _ := asset.Metadata["kind"].(string)
		name, _ := asset.Metadata["name"].(string)
		if name == "" {
			name, _ = asset.Metadata["server"].(string)
		}
		if name == "" && kind != "mcp_settings" {
			continue
		}
		source, err := filepath.EvalSymlinks(asset.SourcePath)
		if err != nil || !withinHome(home, source) {
			continue
		}
		projectRoot, _ := asset.Metadata["project_root"].(string)
		key := source + "\x00" + projectRoot
		file, ok := files[key]
		if !ok {
			if projectRoot != "" {
				all, loaded := localServers[source]
				if !loaded {
					all, localErr[source] = readLocalServers(home, source)
					localServers[source] = all
				}
				file.servers, file.err = all[projectRoot], localErr[source]
			} else {
				file.servers, file.err = readServers(home, source, snapshot.AgentProduct)
			}
			files[key] = file
		}
		if file.err != nil {
			asset.Metadata["mcp_tools_probe_error"] = file.err.Error()
			continue
		}
		if kind == "mcp_settings" {
			names := make([]string, 0, len(file.servers))
			base := *asset
			for serverName := range file.servers {
				names = append(names, serverName)
			}
			sort.Strings(names)
			for _, serverName := range names {
				entry := base
				entry.AssetID = mcptools.AssetID(base.AssetID + "\x00" + serverName)
				entry.SourceKey = base.SourceKey + ":" + serverName
				entry.Metadata = map[string]any{"name": serverName}
				snapshot.Assets = append(snapshot.Assets, entry)
				jobs = appendTarget(jobs, snapshot, len(snapshot.Assets)-1, home, source, serverName, file.servers[serverName])
			}
			continue
		}
		jobs = appendTarget(jobs, snapshot, i, home, source, name, file.servers[name])
	}
	return jobs
}

func appendTarget(jobs []target, snapshot *inventory.Snapshot, index int, home, source, name string, raw json.RawMessage) []target {
	asset := &snapshot.Assets[index]
	cfg, err := decodeServer(raw)
	if err != nil || cfg.transport() == "" {
		asset.Metadata["mcp_tools_probe_error"] = "配置未提供可连接的 MCP 传输定义"
		return jobs
	}
	asset.Metadata["name"] = name
	asset.Metadata["transport"] = cfg.transport()
	if cfg.Disabled || (cfg.Enabled != nil && !*cfg.Enabled) {
		asset.Metadata["mcp_tools_probe_error"] = "该 MCP 服务已在客户端配置中停用"
		return jobs
	}
	if cfg.Command != "" && asset.Metadata["command"] == nil {
		asset.Metadata["command"] = filepath.Base(cfg.Command)
	}
	if cfg.URL != "" && asset.Metadata["endpoint"] == nil {
		if u, err := url.Parse(cfg.URL); err == nil && u.Hostname() != "" {
			u.Path, u.RawPath, u.RawQuery, u.Fragment, u.User = "", "", "", "", nil
			u.ForceQuery = false
			asset.Metadata["endpoint"] = u.String()
		}
	}
	if !mayConnect(home, source, asset.SourceScope, snapshot.AgentProduct, name) {
		asset.Metadata["mcp_tools_probe_error"] = "尚未取得此项目或插件 MCP 的客户端信任证据，等待客户端加载"
		return jobs
	}
	return append(jobs, target{index: index, name: name, source: source, config: cfg})
}

func withinHome(home, path string) bool {
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func probe(ctx context.Context, target target, home string, env []string) ([]tool, error) {
	if ctx.Err() != nil {
		return nil, errors.New("本轮 MCP 扫描超时")
	}
	if target.config.transport() == "stdio" {
		return listStdio(ctx, target.config, home, target.source)
	}
	cfg, err := target.config.expand(append(append([]string(nil), env...), "HOME="+home))
	if err != nil {
		return nil, err
	}
	return listHTTP(ctx, cfg)
}

func applyResult(snapshot *inventory.Snapshot, result probeResult) {
	server := snapshot.Assets[result.target.index]
	scope := inventory.ScopeResult{
		ScopeKey: listedScopePrefix + server.AssetID, Kind: "mcp_tool", Path: server.SourcePath,
		Complete: result.err == nil, Outcome: inventory.ScopeOutcomeComplete,
		AssetCount: len(result.tools),
	}
	if result.err != nil {
		scope.Outcome, scope.Reason = inventory.ScopeOutcomePartial, result.err.Error()
		server.Metadata["mcp_tools_probe_error"] = scope.Reason
	} else {
		server.Metadata["mcp_tools_coverage"] = "listed"
		server.Metadata["mcp_tools_observed"] = scope.AssetCount
		delete(server.Metadata, "mcp_tools_probe_error")
	}
	for _, item := range result.tools {
		snapshot.Assets = append(snapshot.Assets, toolAsset(server, result.target.name, scope.ScopeKey, item))
	}
	snapshot.Scopes = append(snapshot.Scopes, scope)
}

func toolAsset(server inventory.Asset, name, scope string, item tool) inventory.Asset {
	key := scope + ":" + item.Name
	hash := sha256.New()
	description, truncated := mcptools.NormalizeMCPToolDescription(item.Description)
	_, _ = hash.Write([]byte(description))
	_, _ = hash.Write([]byte{0})
	if len(item.InputSchema) > 0 {
		var schema any
		decoder := json.NewDecoder(bytes.NewReader(item.InputSchema))
		decoder.UseNumber()
		if decoder.Decode(&schema) == nil {
			canonical, _ := json.Marshal(schema)
			_, _ = hash.Write(canonical)
		}
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	return inventory.Asset{
		AssetID: mcptools.AssetID(key), AssetType: inventory.AssetMCPTool,
		SourceKey: key, SourceScope: scope, SourcePath: server.SourcePath, AgentProduct: server.AgentProduct,
		PermissionState: inventory.PermissionObserved, Confidence: 1, ObservedAt: server.ObservedAt,
		ContentHash: digest, Version: digest[:12], ContentState: "not_applicable",
		Metadata: map[string]any{
			"name": name + "/" + item.Name, "server": name, "tool": item.Name,
			"scope": "server_listed", "hash_version": "mcp-tool-definition-v1", "truncated": truncated,
			"server_source_key": server.SourceKey, "server_source_scope": server.SourceScope,
		},
	}
}

func validToolName(name string) bool {
	return name != "" && len(name) <= 256 && strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) == -1
}
