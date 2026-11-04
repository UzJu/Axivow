// Package deepseekharnessplugin embeds the DeepSeek Harness bundle files that
// the Agent writes into an Axivow-managed directory before registering it with
// a Harness profile.
package deepseekharnessplugin

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

// Version is the bundle version written into package.json and reported by the
// plugin envelope.
const Version = "0.2.1"

// session.js is embedded explicitly: package.files alone does not put it into
// the installed bundle, and a missing module breaks the whole plugin at load.
//
//go:embed package.json cordis.patch.yml index.js session.js inventory.js control.js
var files embed.FS

// Files exposes the embedded bundle assets.
func Files() fs.FS { return files }

// CopyTo writes the bundle files into dir with owner-only permissions.
func CopyTo(dir string) error {
	return fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." {
			return os.MkdirAll(dir, 0o700)
		}
		target := filepath.Join(dir, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}
