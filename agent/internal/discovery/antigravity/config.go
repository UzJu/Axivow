package antigravity

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

type mcpConfig struct {
	MCPServers map[string]struct {
		Command   string
		URL       string
		ServerURL string
		HTTPURL   string
		Env       map[string]json.RawMessage
		Headers   map[string]json.RawMessage
		Disabled  bool
	}
}

func (s *scanner) mcp(path, layer string) {
	var config mcpConfig
	if !s.json(path, &config) {
		return
	}
	for name, entry := range config.MCPServers {
		if !safeName(name) {
			s.gap("invalid_server_name")
			continue
		}
		url := execpaths.URLOrigin(first(entry.URL, entry.ServerURL, entry.HTTPURL))
		command := filepath.Base(strings.ReplaceAll(entry.Command, "\\", "/"))
		if entry.Command == "" || strings.ContainsAny(command, " \t\r\n\x00?&=@") {
			command = ""
		}
		transport := ""
		if url != "" {
			transport = "streamable-http"
		} else if command != "" {
			transport = "stdio"
		}
		s.add(inventory.AssetMCPServer, path, name, map[string]any{
			"name": name, "server": name, "layer": layer, "configured": true, "disabled": entry.Disabled,
			"transport": transport, "url": url, "command": command, "target": first(url, command),
			"env_keys": keys(entry.Env), "header_keys": keys(entry.Headers),
		})
	}
}

func keys(values map[string]json.RawMessage) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (s *scanner) tools(path, surface string) {
	for _, entry := range s.entries(path) {
		if !entry.IsDir() || !safeName(entry.Name()) {
			continue
		}
		server := entry.Name()
		dir := filepath.Join(path, server)
		serverKey := s.declaredServerKey(server, surface)
		for _, file := range s.entries(dir) {
			if file.IsDir() || !strings.EqualFold(filepath.Ext(file.Name()), ".json") {
				continue
			}
			filePath := filepath.Join(dir, file.Name())
			data, ok := s.read(filePath)
			if !ok {
				continue
			}
			var spec struct{ Name string }
			if json.Unmarshal(data, &spec) != nil || !safeName(spec.Name) {
				s.gap("invalid_tool_schema")
				continue
			}
			if serverKey == "" {
				// The cache directory identifies the server for this surface.
				asset := s.add(inventory.AssetMCPServer, dir, server, map[string]any{
					"name": server, "server": server, "surface": surface, "source": "tool_cache", "runtime_cached": true,
				})
				serverKey = asset.SourceKey
			}
			tool := s.add(inventory.AssetMCPTool, filePath, server+"/"+spec.Name, map[string]any{
				"name": spec.Name, "tool": spec.Name, "server": server, "server_source_key": serverKey,
				"surface": surface, "source": "tool_cache", "runtime_cached": true, "hash_version": "agy-cache-bytes-v1",
			})
			tool.ContentHash = hash(data)
		}
	}
}

// A surface-specific declaration wins over a global declaration. Ambiguous
// names remain tied to the cache row instead of a guessed configuration.
func (s *scanner) declaredServerKey(server, surface string) string {
	var scoped, global string
	var scopedCount, globalCount int
	for _, asset := range s.snapshot.Assets {
		if asset.AssetType != inventory.AssetMCPServer || asset.Metadata["server"] != server ||
			asset.Metadata["configured"] != true || asset.Metadata["disabled"] == true {
			continue
		}
		switch asset.Metadata["layer"] {
		case surface:
			scoped, scopedCount = asset.SourceKey, scopedCount+1
		case "global":
			global, globalCount = asset.SourceKey, globalCount+1
		}
	}
	if scopedCount == 1 {
		return scoped
	}
	if scopedCount == 0 && globalCount == 1 {
		return global
	}
	return ""
}

func (s *scanner) models(path, layer string) {
	type model struct {
		BaseURL      string
		BaseURLSnake string `json:"base_url"`
		Endpoint     string
		Model        string
		Provider     string
	}
	var config struct {
		model
		Models map[string]model
	}
	if !s.json(path, &config) {
		return
	}
	entries := config.Models
	if entries == nil {
		entries = map[string]model{}
	}
	entries[""] = config.model
	for name, entry := range entries {
		address := execpaths.URLOrigin(first(entry.BaseURLSnake, entry.BaseURL, entry.Endpoint))
		if address == "" && entry.Model == "" && name == "" {
			continue
		}
		label := first(entry.Model, name, "Antigravity model endpoint")
		s.add(inventory.AssetModelEndpoint, path, name, map[string]any{
			"name": label, "model": first(entry.Model, name), "provider": entry.Provider, "base_url": address, "layer": layer,
		})
	}
}

func (s *scanner) hooks(path string) {
	var config map[string]map[string]json.RawMessage
	if !s.json(path, &config) {
		return
	}
	for name, group := range config {
		if !safeName(name) {
			s.gap("invalid_hook_name")
			continue
		}
		enabled := true
		if raw := group["enabled"]; len(raw) != 0 && json.Unmarshal(raw, &enabled) != nil {
			s.gap("invalid_hook_enabled")
			continue
		}
		for _, event := range HookEvents() {
			if raw := group[event]; len(raw) != 0 {
				s.add(inventory.AssetHook, path, name+":"+event, map[string]any{
					"name": name, "event": event, "enabled": enabled, "configured": true,
				}).SourceHash = hash(raw)
			}
		}
	}
}

func HookEvents() []string {
	return []string{"SessionStart", "PreToolUse", "PostToolUse", "PreInvocation", "PostInvocation", "Stop"}
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
