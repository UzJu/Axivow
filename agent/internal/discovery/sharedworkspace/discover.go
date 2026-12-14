// Package sharedworkspace discovers workspace-level shared agent assets
// (.agents, .agent, _agents, _agent). These directories are a cross-agent
// convention, not evidence for one product, so their assets are reported
// without an agent_product and land in the console's unattributed group.
package sharedworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// SharedScope is the snapshot and source scope prefix for unattributed
// workspace shared assets.
const SharedScope = "shared-workspace"

// Aliases are the workspace directory names recognized as a shared agent
// convention.
var Aliases = []string{".agents", ".agent", "_agents", "_agent"}

const (
	maxRead    = 4 << 20
	maxEntries = 4096
)

type scanner struct {
	snapshot inventory.Snapshot
	scope    *inventory.ScopeResult
}

// Discover scans the shared directories of every workspace and returns one
// unattributed snapshot (empty AgentProduct). A complete scan retires removed
// shared assets through per-scope tombstones.
func Discover(ctx context.Context, workspaces []string, now time.Time) inventory.Snapshot {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s := &scanner{snapshot: inventory.Snapshot{
		ScanID:      SharedScope + "-" + now.Format("20060102T150405"),
		SourceScope: SharedScope,
		Complete:    true,
		ObservedAt:  now,
	}}
	for _, workspace := range workspaces {
		workspace = filepath.Clean(strings.TrimSpace(workspace))
		if workspace == "" || workspace == "." {
			continue
		}
		s.scanWorkspace(ctx, workspace)
	}
	return s.snapshot
}

func (s *scanner) scanWorkspace(ctx context.Context, workspace string) {
	scope := inventory.ScopeResult{
		ScopeKey: SharedScope + ":workspace:" + workspace,
		Kind:     "project",
		Path:     workspace,
		Complete: true,
	}
	s.scope = &scope
	before := len(s.snapshot.Assets)
	if ctx.Err() == nil {
		for _, alias := range Aliases {
			root := filepath.Join(workspace, alias)
			s.skills(filepath.Join(root, "skills"), alias)
			s.rules(filepath.Join(root, "rules"), alias)
			s.hooks(filepath.Join(root, "hooks.json"), alias)
			s.mcp(filepath.Join(root, "mcp_config.json"), alias)
		}
	} else {
		s.gap("cancelled")
	}
	scope.AssetCount = len(s.snapshot.Assets) - before
	s.snapshot.Scopes = append(s.snapshot.Scopes, scope)
	s.snapshot.Complete = s.snapshot.Complete && scope.Complete
}

func (s *scanner) add(kind inventory.AssetType, path, identity, alias string, metadata map[string]any) *inventory.Asset {
	data, _ := json.Marshal([]string{SharedScope, string(kind), path, identity})
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:16])
	metadata["shared_workspace"] = true
	metadata["shared_alias"] = alias
	s.snapshot.Assets = append(s.snapshot.Assets, inventory.Asset{
		AssetID: key, AssetType: kind, SourceScope: s.scope.ScopeKey, SourceKey: SharedScope + ":" + key,
		SourcePath: path, Metadata: metadata, AdapterVersion: "",
		PermissionState: inventory.PermissionObserved, Confidence: 1, ObservedAt: s.snapshot.ObservedAt,
	})
	return &s.snapshot.Assets[len(s.snapshot.Assets)-1]
}

func (s *scanner) gap(reason string) {
	if s.scope.Complete {
		s.scope.Reason = reason
	}
	s.scope.Complete = false
}

func (s *scanner) readGap(err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
	case errors.Is(err, os.ErrPermission):
		s.gap("permission_denied")
	default:
		s.gap("unreadable")
	}
}

func (s *scanner) entries(path string) []os.DirEntry {
	info, err := os.Stat(path)
	if err != nil {
		s.readGap(err)
		return nil
	}
	if !info.IsDir() {
		s.gap("invalid_directory")
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		s.readGap(err)
		return nil
	}
	defer dir.Close()
	entries, err := dir.ReadDir(maxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		s.readGap(err)
		return nil
	}
	if len(entries) > maxEntries {
		s.gap("entry_limit")
		entries = entries[:maxEntries]
	}
	return entries
}

func (s *scanner) read(path string) ([]byte, bool) {
	data, err := fsread.ReadFileLimit(path, maxRead)
	if err != nil {
		s.readGap(err)
		return nil, false
	}
	return data, true
}

func (s *scanner) json(path string, out any) bool {
	data, ok := s.read(path)
	if !ok {
		return false
	}
	if json.Unmarshal(data, out) != nil {
		s.gap("invalid_json")
		return false
	}
	return true
}

func (s *scanner) skills(path, alias string) {
	entries := s.entries(path)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") || (!entry.IsDir() && entry.Type()&os.ModeSymlink == 0) {
			continue
		}
		file := filepath.Join(path, entry.Name(), "SKILL.md")
		data, ok := s.read(file)
		if !ok {
			continue
		}
		asset := s.add(inventory.AssetSkill, file, "skill", alias, map[string]any{
			"name": entry.Name(), "source": "project", "runtime_visible": false, "installed_on_disk": true,
		})
		asset.SourceHash = hash(data)
		asset.ContentState = "pending_upload"
	}
}

func (s *scanner) rules(path, alias string) {
	entries := s.entries(path)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			file := filepath.Join(path, entry.Name())
			if data, ok := s.read(file); ok {
				s.add(inventory.AssetPrompt, file, "prompt", alias, map[string]any{
					"name": entry.Name(), "source": "project",
				}).SourceHash = hash(data)
			}
		}
	}
}

func (s *scanner) hooks(path, alias string) {
	var config map[string]map[string]json.RawMessage
	if !s.json(path, &config) {
		return
	}
	names := make([]string, 0, len(config))
	for name := range config {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !safeName(name) {
			s.gap("invalid_hook_name")
			continue
		}
		group := config[name]
		enabled := true
		if raw := group["enabled"]; len(raw) != 0 && json.Unmarshal(raw, &enabled) != nil {
			s.gap("invalid_hook_enabled")
			continue
		}
		for _, event := range hookEvents {
			if raw := group[event]; len(raw) != 0 {
				s.add(inventory.AssetHook, path, name+":"+event, alias, map[string]any{
					"name": name, "event": event, "enabled": enabled, "configured": true,
				}).SourceHash = hash(raw)
			}
		}
	}
}

var hookEvents = []string{"SessionStart", "PreToolUse", "PostToolUse", "PreInvocation", "PostInvocation", "Stop"}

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

func (s *scanner) mcp(path, alias string) {
	var config mcpConfig
	if !s.json(path, &config) {
		return
	}
	names := make([]string, 0, len(config.MCPServers))
	for name := range config.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := config.MCPServers[name]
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
		s.add(inventory.AssetMCPServer, path, name, alias, map[string]any{
			"name": name, "server": name, "layer": "project", "configured": true, "disabled": entry.Disabled,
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

func safeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00")
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
