package discovery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ProjectScanOptions bounds a filesystem walk for project-level agent folders.
type ProjectScanOptions struct {
	// Depth is the maximum directory depth below each root. 0 disables the scan.
	Depth int
	// MaxDirs caps visited directories across all roots.
	MaxDirs int
	// Timeout caps wall-clock time across all roots.
	Timeout time.Duration
}

var skippedProjectDirs = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"Library":      true,
	"Applications": true,
	"System":       true,
	"Volumes":      true,
	"private":      true,
	"tmp":          true,
	"var":          true,
	"Pods":         true,
	"DerivedData":  true,
	"Movies":       true,
	"Music":        true,
	"Pictures":     true,
}

// ScanProjectWorkspaces finds project roots that contain agent configuration:
// a .claude/.agents directory, .mcp.json, CLAUDE.md or AGENTS.md. The walk is
// depth-, count- and time-bounded, skips hidden and dependency directories and
// never follows symlinks. Results are sorted and deduplicated.
func ScanProjectWorkspaces(roots []string, opts ProjectScanOptions) []string {
	if opts.Depth <= 0 || len(roots) == 0 {
		return nil
	}
	if opts.MaxDirs <= 0 {
		opts.MaxDirs = 12000
	}
	deadline := time.Time{}
	if opts.Timeout > 0 {
		deadline = time.Now().Add(opts.Timeout)
	}
	stop := errors.New("project scan limit reached")
	seen := map[string]bool{}
	var found []string
	visited := 0
	add := func(dir string) {
		dir = filepath.Clean(dir)
		if seen[dir] {
			return
		}
		seen[dir] = true
		found = append(found, dir)
	}
	for _, root := range roots {
		root = filepath.Clean(root)
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if entry != nil && entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				return stop
			}
			if entry.IsDir() {
				if path != root {
					name := entry.Name()
					// Project config folders are recorded and never descended into.
					if name == ".claude" || name == ".agents" {
						add(filepath.Dir(path))
						return filepath.SkipDir
					}
					if skippedProjectDirs[name] || strings.HasPrefix(name, ".") {
						return filepath.SkipDir
					}
					if dirDepth(root, path) > opts.Depth {
						return filepath.SkipDir
					}
				}
				visited++
				if visited > opts.MaxDirs {
					return stop
				}
				return nil
			}
			switch entry.Name() {
			case ".mcp.json", "CLAUDE.md", "AGENTS.md":
				if dirDepth(root, filepath.Dir(path)) <= opts.Depth {
					add(filepath.Dir(path))
				}
			}
			return nil
		})
	}
	sort.Strings(found)
	return found
}

func dirDepth(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return 0
	}
	return strings.Count(rel, string(filepath.Separator)) + 1
}
