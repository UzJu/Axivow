// Package execpaths 统一各产品 CLI 的用户级安装目录解析。机器服务以
// root/SYSTEM 运行时 PATH 不含用户目录，Windows 的全局 npm 安装也位于
// AppData 而非 POSIX 前缀，必须按平台显式枚举。
package execpaths

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// VersionCommand 返回运行 `<cli> --version` 的命令。Windows 上 npm 全局安装
// 只提供 .cmd/.bat shim，直接 CreateProcess 批处理文件会失败，必须经命令
// 解释器执行；其他平台与可执行文件直接运行。
func VersionCommand(ctx context.Context, path, goos string) *exec.Cmd {
	if goos == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".cmd", ".bat":
			shell := os.Getenv("ComSpec")
			if strings.TrimSpace(shell) == "" {
				shell = "cmd.exe"
			}
			return exec.CommandContext(ctx, shell, "/c", path, "--version")
		}
	}
	return exec.CommandContext(ctx, path, "--version")
}

// BinDirs 返回按优先级排列的可执行文件目录。
func BinDirs(home, goos string) []string {
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
	}
	if goos == "windows" {
		appData := filepath.Join(home, "AppData", "Roaming")
		localAppData := filepath.Join(home, "AppData", "Local")
		dirs = append(dirs,
			filepath.Join(appData, "npm"),
			filepath.Join(localAppData, "pnpm"),
			filepath.Join(localAppData, "Yarn", "bin"),
			`C:\Program Files\nodejs`,
		)
		for _, pattern := range []string{
			filepath.Join(appData, "nvm", "v*"),
			filepath.Join(localAppData, "pnpm", "global", "*"),
		} {
			if matches, err := filepath.Glob(pattern); err == nil {
				dirs = append(dirs, matches...)
			}
		}
		return dirs
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin")
}

// NodeModuleRoots 返回全局 node_modules 根目录。
func NodeModuleRoots(home, goos string) []string {
	roots := []string{
		filepath.Join(home, ".local", "lib", "node_modules"),
		filepath.Join(home, ".npm-global", "lib", "node_modules"),
	}
	if goos == "windows" {
		appData := filepath.Join(home, "AppData", "Roaming")
		localAppData := filepath.Join(home, "AppData", "Local")
		roots = append(roots,
			filepath.Join(appData, "npm", "node_modules"),
			filepath.Join(localAppData, "pnpm", "global", "5", "node_modules"),
			filepath.Join(localAppData, "pnpm", "global", "node_modules"),
			filepath.Join(localAppData, "Yarn", "Data", "global", "node_modules"),
			`C:\Program Files\nodejs\node_modules`,
		)
		if matches, err := filepath.Glob(filepath.Join(appData, "nvm", "v*", "node_modules")); err == nil {
			roots = append(roots, matches...)
		}
		return roots
	}
	// 版本管理器（nvm/fnm/pnpm）与旧版 npm 前缀下的全局安装不在固定系统
	// 目录中，必须显式枚举。
	roots = append(roots, filepath.Join(home, ".npm", "lib", "node_modules"))
	for _, pattern := range []string{
		filepath.Join(home, ".nvm", "versions", "node", "*", "lib", "node_modules"),
		filepath.Join(home, ".local", "share", "fnm", "node-versions", "*", "installation", "lib", "node_modules"),
		filepath.Join(home, ".local", "share", "pnpm", "global", "*", "node_modules"),
		filepath.Join(home, "Library", "pnpm", "global", "*", "node_modules"),
	} {
		if matches, err := filepath.Glob(pattern); err == nil {
			roots = append(roots, matches...)
		}
	}
	return append(roots,
		"/opt/homebrew/lib/node_modules",
		"/usr/local/lib/node_modules",
		"/usr/lib/node_modules",
	)
}

// Candidates 列出一个目录下可能的可执行文件名。
func Candidates(dir, name, goos string) []string {
	if goos == "windows" {
		return []string{
			filepath.Join(dir, name+".exe"),
			filepath.Join(dir, name+".cmd"),
			filepath.Join(dir, name+".bat"),
			filepath.Join(dir, name),
		}
	}
	return []string{filepath.Join(dir, name), filepath.Join(dir, name+".exe")}
}

// IsExecutable 按平台规则判断候选文件是否可作为 CLI 执行。
func IsExecutable(path, goos string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}
