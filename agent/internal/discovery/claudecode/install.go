package claudecode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// resolveClaudeBinary first uses the process PATH, then checks the locations
// where a user-local Claude Code install commonly lives. The machine service
// runs as root, whose PATH does not include a user's ~/.local/bin, so the
// candidate list is what makes per-user discovery work after installation.
// err 为 exec.ErrNotFound 表示确认不存在；其他错误表示无法完成检查（如权限），
// 调用方据此把来源标记为不完整。
func resolveClaudeBinary(home string, lookPath func(string) (string, error)) (string, error) {
	var checkErr error
	if lookPath != nil {
		if path, err := lookPath("claude"); err == nil && path != "" {
			return path, nil
		} else if err != nil && !errors.Is(err, exec.ErrNotFound) && checkErr == nil {
			checkErr = err
		}
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		filepath.Join(home, ".bun", "bin", "claude"),
		filepath.Join(home, ".npm-global", "bin", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
		"/usr/bin/claude",
	}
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

// discoverInstall 发现 Claude Code 安装资产：PATH 中的 CLI、Desktop 与 VS Code
// 运行表面。只记录产品、版本、安装路径等证据，不读取认证数据库。只有找到实际
// 安装证据的组件才产出资产；未安装、无证据或检查失败属于发现覆盖信息，不产出
// 占位资产，仅由返回的 complete 表示是否能确认扫描完整性。
func discoverInstall(ctx context.Context, opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	// 机器服务可能以 root 扫描多个用户 home，安装资产按 home 区分来源范围。
	scope := scopedScope("install", opts.Home)

	lookPath := opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err := resolveClaudeBinary(opts.Home, lookPath)
	switch {
	case err == nil && path != "":
		a := newAgentAsset(scope, "claude:cli")
		a.SourcePath = path
		a.Metadata = map[string]any{
			"surface":      "cli",
			"command":      "claude",
			"install_path": path,
		}
		version, verr := runClaudeVersion(ctx, opts, path)
		switch {
		case verr != nil:
			a.Metadata["version_error"] = verr.Error()
			complete = false
		case version == "":
			a.Metadata["version_unparsed"] = true
			complete = false
		default:
			a.ProductVersion = version
		}
		assets = append(assets, a)
	case errors.Is(err, exec.ErrNotFound):
		// 未安装 Claude Code 属于成功扫描且没有该资产，不产生占位资产。
	default:
		// 解析可执行文件失败（权限等）会使来源不完整；没有确认安装证据，
		// 因此不产生资产。
		complete = false
	}

	probes := opts.surfaceProbes
	if probes == nil {
		probes = defaultSurfaceProbes(opts.Home)
	}
	for _, probe := range probes {
		evidence, evidenceErr := findSurfaceEvidence(probe.Patterns)
		switch {
		case evidenceErr != nil:
			// 检查安装证据失败（权限等）使来源不完整，不产生占位资产。
			complete = false
		case evidence != "":
			a := newAgentAsset(scope, "claude:"+probe.Surface)
			a.SourcePath = evidence
			a.Metadata = map[string]any{
				"surface":      probe.Surface,
				"install_path": evidence,
			}
			assets = append(assets, a)
		default:
			// 没有找到该运行表面的安装证据：属于成功扫描且没有该资产，
			// 不产生 unsupported 占位资产。
		}
	}
	return assets, complete
}

// runClaudeVersion 执行 `claude --version` 并解析版本号。默认实现带 3 秒超时；
// 命令失败或超时都不能算成功发现版本。
func runClaudeVersion(ctx context.Context, opts Options, path string) (string, error) {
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
		return "", fmt.Errorf("执行 claude --version 失败：%w", err)
	}
	return parseVersionOutput(string(out)), nil
}

// parseVersionOutput 从版本输出中提取形如 2.1.287 的版本号；无法提取时返回首行摘要。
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

// defaultSurfaceProbes 返回 Desktop 与 VS Code 的已知安装证据路径。
// 这些路径只用于“可检测到的证据”，不代表全部可能的安装位置。
func defaultSurfaceProbes(home string) []surfaceProbe {
	return []surfaceProbe{
		{
			Surface: "desktop",
			Patterns: []string{
				"/Applications/Claude.app",
				filepath.Join(home, "Applications", "Claude.app"),
				filepath.Join(home, "AppData", "Local", "Programs", "Claude"),
				filepath.Join(home, ".local", "share", "applications", "claude.desktop"),
			},
		},
		{
			Surface: "vs-code",
			Patterns: []string{
				filepath.Join(home, ".vscode", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".vscode-insiders", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".cursor", "extensions", "anthropic.claude-code-*"),
			},
		},
	}
}

// findSurfaceEvidence 查找第一个存在的证据路径。路径不存在返回空字符串；
// 其他错误（如权限）原样返回，由调用方把来源标记为不完整。
func findSurfaceEvidence(patterns []string) (string, error) {
	for _, pattern := range patterns {
		if !strings.ContainsAny(pattern, "*?[") {
			if _, err := os.Stat(pattern); err == nil {
				return pattern, nil
			} else if !os.IsNotExist(err) {
				return "", err
			}
			continue
		}
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return "", err
		}
		if len(matches) > 0 {
			sort.Strings(matches)
			return matches[0], nil
		}
	}
	return "", nil
}

func newAgentAsset(scope, key string) inventory.Asset {
	a := newAsset(inventory.AssetAgent, scope, key)
	a.AssetID = assetID(inventory.AssetAgent, scope+":"+key)
	return a
}
