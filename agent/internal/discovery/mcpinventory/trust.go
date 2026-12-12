package mcpinventory

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
)

// Automatically discovered repositories and plugin downloads can contain MCP
// declarations before the owning client has trusted them. A scan must not
// run their commands or expand their headers using the user's environment.
func mayConnect(home, source, scope, product, name string) bool {
	// Claude Code local scope is stored in the user's own ~/.claude.json, not
	// in a repository or downloaded plugin; it is as trusted as user scope.
	// Check the prefix before the path substring checks below, since a project
	// directory may itself contain "project".
	if strings.HasPrefix(scope, "local-mcp:") {
		return true
	}
	if !strings.Contains(scope, "project") && !strings.Contains(scope, "plugin") && !strings.Contains(scope, "workspace") {
		return true
	}
	if product != "claude-code" || !strings.HasPrefix(scope, "project-mcp") || filepath.Base(source) != ".mcp.json" {
		return false
	}
	project := filepath.Dir(source)
	var state struct {
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
			projectMCPSettings
		} `json:"projects"`
	}
	if !readJSONConfig(home, claudecode.ConfigJSONPath(home), &state) {
		return false
	}
	workspace := state.Projects[project]
	if !workspace.Trusted {
		return false
	}
	var userSettings, localSettings projectMCPSettings
	readJSONConfig(home, claudecode.SettingsPath(home), &userSettings)
	readJSONConfig(home, filepath.Join(project, ".claude", "settings.local.json"), &localSettings)
	if slices.Contains(userSettings.Disabled, name) || slices.Contains(localSettings.Disabled, name) || slices.Contains(workspace.Disabled, name) {
		return false
	}
	// A repository's settings.local.json can only veto a connection here.
	// Approval comes from the config and state stored outside the repository.
	return userSettings.All || workspace.All || slices.Contains(userSettings.Enabled, name) || slices.Contains(workspace.Enabled, name)
}

type projectMCPSettings struct {
	All      bool     `json:"enableAllProjectMcpServers"`
	Enabled  []string `json:"enabledMcpjsonServers"`
	Disabled []string `json:"disabledMcpjsonServers"`
}

func readJSONConfig(home, path string, dst any) bool {
	data, err := readOwnedConfig(home, path)
	return err == nil && json.Unmarshal(data, dst) == nil
}
