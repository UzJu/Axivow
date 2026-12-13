// Package antigravity projects local installation and configuration evidence
// without executing hooks, loading plugins, or connecting to MCP servers.
package antigravity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

const Product = "antigravity"
const AdapterVersion = "0.1.0"
const maxRead = 4 << 20
const maxEntries = 4096

type scanner struct {
	snapshot inventory.Snapshot
	scope    *inventory.ScopeResult
}

func Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	now := time.Now().UTC()
	s := scanner{snapshot: inventory.Snapshot{ScanID: Product + "-" + now.Format("20060102T150405"),
		SourceScope: Product, AgentProduct: Product, Complete: true, ObservedAt: now}}
	gemini := filepath.Join(home, ".gemini")
	config := filepath.Join(gemini, "config")
	cli, desktop := filepath.Join(gemini, "antigravity-cli"), filepath.Join(gemini, "antigravity")
	// Antigravity IDE 2.x migrates its user data root to antigravity-ide.
	ide := filepath.Join(gemini, "antigravity-ide")
	for _, surface := range []string{"cli", "desktop"} {
		s.scan(ctx, "install", surface, "", func() {
			candidates := cliPaths(home)
			if surface == "desktop" {
				candidates = desktopPaths(home)
			}
			seen := map[string]bool{}
			for _, candidate := range candidates {
				if _, err := os.Stat(candidate.Path); os.IsPermission(err) {
					s.gap("permission_denied")
				}
				path, key := execpaths.CanonicalFile(candidate.Path)
				if path == "" || seen[key] {
					continue
				}
				seen[key] = true
				asset := s.add(inventory.AssetAgent, path, surface+":"+key, map[string]any{
					"name": "Antigravity", "surface": surface, "install_path": path,
					"canonical_install_path": path, "install_evidence": true,
				})
				version, source, reason := "", "", "distribution_version_unknown"
				if surface == "desktop" {
					version, source = desktopVersion(path, candidate.Version)
				} else {
					version, reason = readCLIVersion(ctx, home, path, now)
					source = "user-helper"
				}
				asset.ProductVersion = version
				if version == "" {
					asset.Metadata["version_error"] = reason
				} else {
					asset.Metadata["version_source"] = source
				}
			}
			if len(seen) == 0 && s.scope.Complete {
				asset := s.add(inventory.AssetAgent, "", surface+":missing", map[string]any{
					"name": "Antigravity", "surface": surface, "reason": "not_installed",
				})
				asset.SourceKey = Product + ":install:" + surface + ":missing"
				asset.PermissionState = inventory.PermissionNotFound
			}
		})
	}

	s.scan(ctx, "config", "user", config, func() {
		if _, err := os.Stat(config); errors.Is(err, os.ErrNotExist) {
			s.scope.Reason = "uninitialized"
		} else if err != nil {
			s.readGap(err)
		}
		s.plugins(filepath.Join(config, "plugins"), "user")
		s.pluginDeclarations(filepath.Join(config, "config.json"))
		s.skills(filepath.Join(config, "skills"), "user")
		s.hooks(filepath.Join(config, "hooks.json"))
		s.mcp(filepath.Join(config, "mcp_config.json"), "global")
	})
	s.scan(ctx, "config", "legacy", gemini, func() {
		s.skills(filepath.Join(gemini, "skills"), "user")
		settings := filepath.Join(gemini, "settings.json")
		s.mcp(settings, "global")
		s.models(settings, "global")
	})
	for _, layer := range []struct{ path, surface string }{{cli, "cli"}, {desktop, "desktop"}, {ide, "desktop"}} {
		s.scan(ctx, "surface", layer.surface, layer.path, func() {
			s.mcp(filepath.Join(layer.path, "mcp_config.json"), layer.surface)
			s.tools(filepath.Join(layer.path, "mcp"), layer.surface)
			s.plugins(filepath.Join(layer.path, "builtin", "plugins"), "bundled")
			s.plugins(filepath.Join(layer.path, "plugins"), layer.surface)
			s.skills(filepath.Join(layer.path, "builtin", "skills"), "bundled")
			s.models(filepath.Join(layer.path, "settings.json"), layer.surface)
		})
	}
	for _, workspace := range workspaces {
		s.scan(ctx, "project", "workspace", workspace, func() {
			for _, name := range []string{"GEMINI.md", "AGENTS.md"} {
				s.prompt(filepath.Join(workspace, name), "project")
			}
			for _, alias := range []string{".agents", ".agent", "_agents", "_agent"} {
				root := filepath.Join(workspace, alias)
				s.skills(filepath.Join(root, "skills"), "project")
				s.rules(filepath.Join(root, "rules"), "project")
				s.hooks(filepath.Join(root, "hooks.json"))
				s.mcp(filepath.Join(root, "mcp_config.json"), "project")
			}
		})
	}
	return s.snapshot
}

func (s *scanner) scan(ctx context.Context, kind, layer, path string, scan func()) {
	scope := inventory.ScopeResult{ScopeKey: Product + "-" + kind + ":" + layer + ":" + path, Kind: kind, Path: path, Complete: true}
	s.scope = &scope
	before := len(s.snapshot.Assets)
	if ctx.Err() == nil {
		scan()
	} else {
		s.gap("cancelled")
	}
	scope.AssetCount = len(s.snapshot.Assets) - before
	s.snapshot.Scopes = append(s.snapshot.Scopes, scope)
	s.snapshot.Complete = s.snapshot.Complete && scope.Complete
}

func (s *scanner) add(kind inventory.AssetType, path, identity string, metadata map[string]any) *inventory.Asset {
	// Use physically distinct paths and per-source identities. Missing installs
	// use a machine-wide key so per-user scans cannot duplicate the gap.
	data, _ := json.Marshal([]string{Product, string(kind), path, identity})
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:16])
	s.snapshot.Assets = append(s.snapshot.Assets, inventory.Asset{
		AssetID: key, AssetType: kind, SourceScope: s.scope.ScopeKey, SourceKey: Product + ":" + key,
		SourcePath: path, Metadata: metadata, AgentProduct: Product, AdapterVersion: AdapterVersion,
		PermissionState: inventory.PermissionObserved, Confidence: 1, ObservedAt: s.snapshot.ObservedAt,
	})
	return &s.snapshot.Assets[len(s.snapshot.Assets)-1]
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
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

func (s *scanner) skills(path, source string) {
	for _, entry := range s.entries(path) {
		if strings.HasPrefix(entry.Name(), ".") || (!entry.IsDir() && entry.Type()&os.ModeSymlink == 0) {
			continue
		}
		file := filepath.Join(path, entry.Name(), "SKILL.md")
		data, ok := s.read(file)
		if !ok {
			continue
		}
		s.add(inventory.AssetSkill, file, "skill", map[string]any{
			"name": entry.Name(), "source": source, "runtime_visible": false, "installed_on_disk": true,
		}).SourceHash = hash(data)
	}
}

func (s *scanner) prompt(path, source string) {
	if data, ok := s.read(path); ok {
		s.add(inventory.AssetPrompt, path, "prompt", map[string]any{
			"name": filepath.Base(path), "source": source, "loaded": false, "candidate": true,
		}).SourceHash = hash(data)
	}
}

func (s *scanner) rules(path, source string) {
	for _, entry := range s.entries(path) {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			s.prompt(filepath.Join(path, entry.Name()), source)
		}
	}
}

func (s *scanner) plugins(path, source string) {
	for _, entry := range s.entries(path) {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(path, entry.Name())
		s.add(inventory.AssetPlugin, dir, "plugin", map[string]any{"name": entry.Name(), "source": source, "installed_on_disk": true})
		s.rules(filepath.Join(dir, "rules"), source)
		s.skills(filepath.Join(dir, "skills"), source)
		s.hooks(filepath.Join(dir, "hooks.json"))
	}
}

func (s *scanner) pluginDeclarations(path string) {
	var config struct{ Plugins json.RawMessage }
	if !s.json(path, &config) || len(config.Plugins) == 0 {
		return
	}
	var plugins map[string]json.RawMessage
	var names []string
	if json.Unmarshal(config.Plugins, &plugins) == nil {
		for name := range plugins {
			names = append(names, name)
		}
	} else if json.Unmarshal(config.Plugins, &names) != nil {
		s.gap("invalid_plugin_declarations")
		return
	}
	for _, name := range names {
		if !safeName(name) {
			continue
		}
		if info, err := os.Stat(filepath.Join(filepath.Dir(path), "plugins", name)); err == nil && info.IsDir() {
			continue
		}
		s.add(inventory.AssetPlugin, path, name, map[string]any{"name": name, "source": "declared", "configured": true})
	}
}

func safeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00")
}

// ProjectRoots returns bounded local workspace hints from the CLI settings.
func ProjectRoots(home string) []string {
	path := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	data, err := fsread.ReadFileLimit(path, maxRead)
	if err != nil {
		return nil
	}
	var settings struct{ TrustedWorkspaces []string }
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	exclude := platform.NewPathExcluder()
	var out []string
	seen := map[string]bool{}
	for _, path := range settings.TrustedWorkspaces {
		if len(out) >= 200 {
			break
		}
		if !filepath.IsAbs(path) || strings.HasPrefix(path, "\\\\") {
			continue
		}
		path = filepath.Clean(path)
		if samePath(path, home) || filepath.Dir(path) == path || seen[path] || exclude.Excluded(path) {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}
