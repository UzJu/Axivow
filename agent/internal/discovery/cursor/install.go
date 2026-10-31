package cursor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// defaultCursorSystemPaths are absolute fallback install locations. They are a
// named default so tests can pass an empty slice through Options.systemPaths
// and never read a real installation on the host.
var defaultCursorSystemPaths = []string{
	"/opt/homebrew/bin/cursor-agent",
	"/usr/local/bin/cursor-agent",
	"/usr/bin/cursor-agent",
}

// discoverInstall 发现 cursor-agent CLI 安装资产，只记录产品版本与安装路径。
func discoverInstall(ctx context.Context, opts Options) ([]inventory.Asset, bool) {
	scope := scopedScope("cursor-install", opts.Home)
	lookPath := opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	systemPaths := opts.systemPaths
	if systemPaths == nil {
		systemPaths = defaultCursorSystemPaths
	}
	path, err := resolveCursorBinary(opts.Home, lookPath, systemPaths)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, true
		}
		return nil, false
	}
	a := newAsset(inventory.AssetAgent, scope, "cursor:install:cli")
	a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.Metadata = map[string]any{
		"surface":      "cli",
		"command":      "cursor-agent",
		"install_path": path,
	}
	version, verr := runCursorVersion(ctx, opts, path)
	switch {
	case verr != nil:
		a.Metadata["version_error"] = verr.Error()
		return []inventory.Asset{a}, false
	case version == "":
		a.Metadata["version_unparsed"] = true
		return []inventory.Asset{a}, false
	default:
		a.ProductVersion = version
	}
	return []inventory.Asset{a}, true
}

func resolveCursorBinary(home string, lookPath func(string) (string, error), systemPaths []string) (string, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var checkErr error
	if lookPath != nil {
		if path, err := lookPath("cursor-agent"); err == nil && path != "" {
			return path, nil
		} else if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
			checkErr = err
		}
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "cursor-agent"),
		filepath.Join(home, ".cursor", "bin", "cursor-agent"),
	}
	candidates = append(candidates, systemPaths...)
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		switch {
		case err == nil && !info.IsDir() && info.Mode()&0o111 != 0:
			return candidate, nil
		case err != nil && !os.IsNotExist(err) && checkErr == nil:
			checkErr = err
		}
	}
	if checkErr != nil {
		return "", checkErr
	}
	return "", exec.ErrNotFound
}

func runCursorVersion(ctx context.Context, opts Options, path string) (string, error) {
	if opts.runVersion != nil {
		out, err := opts.runVersion(ctx, path)
		if err != nil {
			return "", err
		}
		return parseVersionOutput(string(out)), nil
	}
	cctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("执行 cursor-agent --version 失败：%w", err)
	}
	return parseVersionOutput(string(out)), nil
}

// parseVersionOutput 容错解析版本输出：取第一个带点的数字片段，否则返回首行摘要。
func parseVersionOutput(out string) string {
	for _, field := range strings.Fields(out) {
		field = strings.Trim(field, "(),;:[]")
		field = strings.TrimPrefix(field, "v")
		field = strings.TrimPrefix(field, "V")
		if field == "" || field[0] < '0' || field[0] > '9' {
			continue
		}
		if strings.Contains(field, ".") {
			return field
		}
	}
	line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	return line
}
