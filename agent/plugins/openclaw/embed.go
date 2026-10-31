// Package openclawplugin embeds the OpenClaw bridge plugin files that the
// Agent installs into an Axivow-managed directory.
package openclawplugin

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

// Version is the bridge plugin version written by the installer and reported
// by the plugin envelope.
const Version = "0.1.0"

//go:embed openclaw.plugin.json package.json index.js
var files embed.FS

// Files exposes the embedded plugin assets.
func Files() fs.FS { return files }

// CopyTo writes the plugin files into dir with owner-only permissions.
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
