package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
)

// maxRecordedProjects bounds how many project paths are taken from
// ~/.claude.json so a large history cannot stretch one discovery pass.
const maxRecordedProjects = 200

// ProjectRoots exposes the project directories from ~/.claude.json to the
// generic adapter seam.
func ProjectRoots(home string) []string {
	return claudeProjectWorkspaces(home)
}

// claudeProjectWorkspaces returns project directories that Claude Code itself
// recorded in ~/.claude.json. This is cheaper and more accurate than guessing
// from running processes: the file lists every project the CLI has opened.
func claudeProjectWorkspaces(home string) []string {
	data, err := fsread.ReadFile(claudecode.ConfigJSONPath(home))
	if err != nil {
		return nil
	}
	var root struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(data, &root) != nil {
		return nil
	}
	dirs := make([]string, 0, len(root.Projects))
	for path := range root.Projects {
		if len(dirs) >= maxRecordedProjects {
			break
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			dirs = append(dirs, filepath.Clean(path))
		}
	}
	sort.Strings(dirs)
	return dirs
}

// mergeWorkspaces appends recorded project directories to configured ones,
// dropping the home itself and duplicates.
func mergeWorkspaces(home string, configured, recorded []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		path = filepath.Clean(path)
		if path == "" || path == "." || path == filepath.Clean(home) || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	for _, path := range configured {
		add(path)
	}
	for _, path := range recorded {
		add(path)
	}
	sort.Strings(out)
	return out
}
