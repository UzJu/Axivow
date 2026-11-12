package cursor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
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
	path, err := resolveCursorBinary(opts.Home, lookPath, opts.binDirs, systemPaths, runtime.GOOS)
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

// resolveCursorBinary 先查 PATH，再查产品专属 ~/.cursor/bin，最后遍历共享
// execpaths 生成的用户级与系统级 bin 目录以及显式追加的 systemPaths。产品专属
// 目录优先于通用目录，保证用户已有的 ~/.cursor/bin/cursor-agent 不被系统级同名
// 安装覆盖。binDirs 为 nil 时按 goos 生成平台默认目录，测试可传非空切片隔离
// 宿主机安装。POSIX 上 BinDirs 已包含 homebrew/usr-local/usr 系统目录，因此同一
// 绝对路径只探测一次，避免系统路径被 Stat 两遍。
func resolveCursorBinary(home string, lookPath func(string) (string, error), binDirs, systemPaths []string, goos string) (string, error) {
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
	if binDirs == nil {
		binDirs = execpaths.BinDirs(home, goos)
	}
	seen := make(map[string]struct{})
	try := func(candidate string) (string, bool) {
		key := filepath.Clean(candidate)
		if _, ok := seen[key]; ok {
			return "", false
		}
		seen[key] = struct{}{}
		if execpaths.IsExecutable(candidate, goos) {
			return candidate, true
		}
		if _, err := os.Stat(candidate); err != nil && !os.IsNotExist(err) && checkErr == nil {
			checkErr = err
		}
		return "", false
	}
	dirs := make([]string, 0, len(binDirs)+1)
	dirs = append(dirs, filepath.Join(home, ".cursor", "bin"))
	dirs = append(dirs, binDirs...)
	for _, dir := range dirs {
		for _, candidate := range execpaths.Candidates(dir, "cursor-agent", goos) {
			if path, ok := try(candidate); ok {
				return path, nil
			}
		}
	}
	for _, candidate := range systemPaths {
		if path, ok := try(candidate); ok {
			return path, nil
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
	out, err := execpaths.VersionCommand(cctx, path, runtime.GOOS).Output()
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
