package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Resolve npm's package root from each installation directory. Reading the
// manifest checks package identity without interpreting or executing a shim.
func claudeNPMInstalls(dirs []string) []string {
	var roots []string
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
			continue
		}
		for _, base := range []string{filepath.Join(dir, "node_modules"), filepath.Join(dir, "..", "lib", "node_modules")} {
			roots = append(roots, filepath.Join(base, "@anthropic-ai", "claude-code"))
		}
	}
	return roots
}

func claudeNPMVersion(root string) (binary, version string) {
	data, err := fsread.ReadFileLimit(filepath.Join(root, "package.json"), 128<<10)
	if err != nil {
		return "", ""
	}
	var pkg struct {
		Name, Version string
		Bin           map[string]string
	}
	if json.Unmarshal(data, &pkg) != nil || pkg.Name != "@anthropic-ai/claude-code" {
		return "", ""
	}
	for _, entry := range []string{"bin/claude.exe", pkg.Bin["claude"]} {
		if entry == "" || !filepath.IsLocal(entry) {
			continue
		}
		path, err := filepath.EvalSymlinks(filepath.Join(root, entry))
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			return path, runtime.VersionText(pkg.Version)
		}
	}
	return "", ""
}
