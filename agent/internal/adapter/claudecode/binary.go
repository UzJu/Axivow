package claudecode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
)

// ResolveBinary 查找 Claude Code 启动器：先查 PATH，再查固定的用户级与平台
// 安装位置。机器级服务（root / LocalSystem）的 PATH 通常不含用户目录，所以
// 候选列表是安装后按用户发现的关键。
//
// 返回 exec.ErrNotFound 表示确认不存在；其他错误表示无法完成检查（例如
// 权限不足），调用方应把对应来源标记为不完整，而不是“未安装”。
//
// discovery 包复用该函数，避免两处候选列表和 Windows 扩展名判断各自漂移。
func ResolveBinary(home string, lookPath func(string) (string, error)) (string, error) {
	var checkErr error
	if lookPath != nil {
		path, err := lookPath("claude")
		switch {
		case err == nil && path != "":
			return path, nil
		case err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil:
			checkErr = err
		}
	}
	for _, candidate := range claudeBinaryCandidates(home) {
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		switch {
		case err == nil && !info.IsDir() && claudeBinaryRunnable(info):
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

// CommandContext 构造运行已解析二进制所需的命令。Windows 上 .cmd/.bat 启动器
// 必须经 cmd.exe 执行，详见 claude_command_windows.go。
func CommandContext(ctx context.Context, path string, args ...string) *exec.Cmd {
	return claudeCommandContext(ctx, path, args...)
}

// claudeBinaryCandidates lists candidate paths in search order. Existing
// order (user-local installs first) is kept; platformClaudeCandidates appends
// the OS-specific locations.
func claudeBinaryCandidates(home string) []string {
	if home == "" {
		// filepath.Join with an empty root would produce relative paths that
		// could resolve against the working directory.
		return platformClaudeCandidates(home)
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		filepath.Join(home, ".npm-global", "bin", "claude"),
		filepath.Join(home, ".bun", "bin", "claude"),
	}
	return append(candidates, platformClaudeCandidates(home)...)
}

// firstClaudeBinary returns the first existing, runnable candidate.
func firstClaudeBinary(candidates []string) string {
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if !claudeBinaryRunnable(info) {
			continue
		}
		return candidate
	}
	return ""
}

// claudeBinaryRunnable reports whether a candidate looks executable. On
// Windows os.Stat reports 0666/0444 for ordinary files and never sets Unix
// execute bits (see os/types_windows.go fileStat.mode), so the mode check
// applies only where those bits exist; the extension is the signal instead.
func claudeBinaryRunnable(info os.FileInfo) bool {
	if goruntime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}
