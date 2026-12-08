package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	adapterclaudecode "github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// resolveClaudeBinary 委托 adapter 的 ResolveBinary：候选路径、可执行判断与
// Windows 的 .cmd 处理只保留一份实现，避免发现链路与能力探测/Mods 安装漂移。
// 返回 exec.ErrNotFound 表示确认不存在；其他错误表示无法完成检查（如权限），
// 调用方据此把来源标记为不完整。
func resolveClaudeBinary(home string, lookPath func(string) (string, error)) (string, error) {
	return adapterclaudecode.ResolveBinary(home, lookPath)
}

// discoverInstall 发现 Claude Code 安装资产：PATH 中的 CLI、Desktop、VS Code
// 系与 JetBrains 运行表面。只记录产品、版本、安装路径等证据，不读取认证数据库。只有找到实际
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
	if err != nil && !errors.Is(err, exec.ErrNotFound) {
		complete = false
	}
	if opts.runVersion != nil && path != "" {
		// The version runner is injected only by existing discovery fixtures.
		a := newAgentAsset(scope, "claude:cli")
		a.SourcePath = path
		a.Metadata = map[string]any{"surface": "cli", "install_path": path}
		v, err := runClaudeVersion(ctx, opts, path)
		if err != nil {
			a.Metadata["version_error"] = err.Error()
			complete = false
		} else {
			a.ProductVersion = v
		}
		assets = append(assets, a)
	} else if opts.lookPath == nil {
		positions := make(map[string]int)
		add := func(candidate, version, source string) {
			if !filepath.IsAbs(candidate) {
				return
			}
			canonical, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				return
			}
			key := canonical
			if goruntime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			priorIndex, seen := positions[key]
			if seen && source == "" {
				return
			}
			a := newAgentAsset(scope, "claude:cli:"+key)
			a.SourcePath = canonical
			a.Metadata = map[string]any{"surface": "cli", "install_path": canonical,
				"canonical_install_path": canonical, "identity_source": source, "version_source": source}
			if pe := runtime.VersionText(signedClaudePE(ctx, canonical)); pe != "" {
				a.Metadata["signed_pe_version"] = pe
				a.Metadata["identity_source"] = "claude-signed-pe"
				parts := strings.Split(pe, ".")
				comparable := pe
				if len(parts) == 4 && parts[3] == "0" {
					comparable = strings.Join(parts[:3], ".")
				}
				switch {
				case version == "":
					version = pe
					a.Metadata["version_source"] = "claude-signed-pe"
				case version != pe && version != comparable:
					version = ""
					a.Metadata["install_version_conflict"] = true
				}
			} else if source == "" {
				return
			}
			if seen {
				prior := &assets[priorIndex]
				if a.Metadata["install_version_conflict"] == true ||
					(prior.ProductVersion != "" && version != "" && prior.ProductVersion != version) {
					prior.ProductVersion = ""
					prior.Metadata["install_version_conflict"] = true
					delete(prior.Metadata, "version_source")
				} else if prior.Metadata["install_version_conflict"] != true && prior.ProductVersion == "" && version != "" {
					a.ProductVersion = version
					*prior = a
				}
				return
			}
			if version == "" {
				delete(a.Metadata, "version_source")
			}
			a.ProductVersion = version
			positions[key] = len(assets)
			assets = append(assets, a)
		}
		dirs := append(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(path), filepath.Join(opts.Home, "AppData", "Roaming", "npm"))
		if goruntime.GOOS == "windows" {
			dirs = append(dirs, execpaths.RegistryBinDirs(opts.Home)...)
		}
		for _, root := range claudeNPMInstalls(dirs) {
			if binary, version := claudeNPMVersion(root); binary != "" {
				add(binary, version, "claude-npm-manifest")
			}
		}
		if path != "" {
			add(path, "", "")
		}
		if goruntime.GOOS == "windows" {
			for _, candidate := range windowsNativePaths(opts.Home, dirs) {
				add(candidate, "", "")
			}
		} else {
			native, ok := discoverNativeClaude(ctx, opts.Home, scope)
			assets = append(assets, native...)
			complete = complete && ok
		}
	}

	probes := opts.surfaceProbes
	if probes == nil {
		probes = defaultSurfaceProbes(opts.Home)
	}
	for _, probe := range probes {
		evidence, ok := surfaceEvidence(probe.Patterns)
		complete = complete && ok
		for _, path := range evidence {
			a := newAgentAsset(scope, "claude:"+probe.Surface+":"+path)
			a.SourcePath = path
			metadata := map[string]any{"surface": probe.Surface, "install_path": path, "canonical_install_path": path, "identity_source": "adapter-install-discovery"}
			if probe.Surface == "vs-code" {
				var manifest struct{ Publisher, Name, Version string }
				data, err := fsread.ReadFileLimit(filepath.Join(path, "package.json"), 128<<10)
				if err != nil || json.Unmarshal(data, &manifest) != nil || !strings.EqualFold(manifest.Publisher, "anthropic") || manifest.Name != "claude-code" {
					complete = false
					continue
				}
				metadata["identity_source"] = "claude-vscode-manifest"
				if a.ProductVersion = runtime.VersionText(manifest.Version); a.ProductVersion != "" {
					metadata["version_source"] = "claude-vscode-manifest"
				}
			} else if len(evidence) == 1 {
				a = preserveSurfaceKey(a, scope, probe.Surface)
			}
			if probe.Surface == "desktop" {
				// ProductVersion 必须是 Desktop 内置 Claude Code 引擎版本；
				// app bundle 的 Info.plist 只是桌面应用版本，单独记录。
				if appVersion, appSource := adapterclaudecode.DesktopVersionFromPath(path); appVersion != "" {
					metadata["app_version"] = appVersion
					metadata["app_version_source"] = appSource
				}
				if runtimeVersion, _ := adapterclaudecode.DesktopRuntimeVersion(opts.Home); runtimeVersion != "" {
					a.ProductVersion = runtimeVersion
					metadata["version_source"] = "runtime_dir"
				} else {
					metadata["version_unparsed"] = true
				}
			}
			a.Metadata = metadata
			assets = append(assets, a)
		}
	}

	// JetBrains 表面需要枚举 <root>/<Product>/plugins/ 才能拿到插件目录，
	// 无法用单一证据路径表达，因此单独扫描。
	jetbrains, jetbrainsOK := discoverJetBrainsInstalls(opts)
	assets = append(assets, jetbrains...)
	if !jetbrainsOK {
		complete = false
	}
	return assets, complete
}

// runClaudeVersion 执行 `claude --version` 并解析版本号。默认实现带 3 秒超时；
// 命令失败或超时都不能算成功发现版本。
func runClaudeVersion(ctx context.Context, opts Options, path string) (string, error) {
	out, err := opts.runVersion(ctx, path)
	if err != nil {
		return "", err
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

// defaultSurfaceProbes 返回 Desktop 与 VS Code 系安装证据路径。
// 这些路径只用于“可检测到的证据”，不代表全部可能的安装位置。VS Code 变体
// 与 Cline 适配器保持一致：VS Code、Insiders、Cursor、Windsurf 与 VSCode OSS。
func defaultSurfaceProbes(home string) []surfaceProbe {
	return []surfaceProbe{
		{
			Surface:  "desktop",
			Patterns: adapterclaudecode.DesktopAppCandidates(home),
		},
		{
			Surface: "vs-code",
			Patterns: []string{
				filepath.Join(home, ".vscode", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".vscode-insiders", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".vscode-oss", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".cursor", "extensions", "anthropic.claude-code-*"),
				filepath.Join(home, ".windsurf", "extensions", "anthropic.claude-code-*"),
			},
		},
	}
}

func surfaceEvidence(patterns []string) ([]string, bool) {
	var positions []string
	seen := make(map[string]bool)
	complete := true
	for _, pattern := range patterns {
		matches := []string{pattern}
		if strings.ContainsAny(pattern, "*?[") {
			var err error
			matches, err = filepath.Glob(pattern)
			if err != nil {
				complete = false
				continue
			}
		}
		for _, path := range matches {
			canonical, err := filepath.EvalSymlinks(path)
			if err != nil {
				if !os.IsNotExist(err) {
					complete = false
				}
				continue
			}
			key := canonical
			if goruntime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			if !seen[key] {
				positions = append(positions, canonical)
				seen[key] = true
			}
		}
	}
	return positions, complete
}

func preserveSurfaceKey(a inventory.Asset, scope, surface string) inventory.Asset {
	key := newAgentAsset(scope, "claude:"+surface)
	a.SourceKey, a.AssetID = key.SourceKey, key.AssetID
	return a
}

func newAgentAsset(scope, key string) inventory.Asset {
	a := newAsset(inventory.AssetAgent, scope, key)
	a.AssetID = assetID(inventory.AssetAgent, scope+":"+key)
	return a
}

// All locations are candidates. A valid product signature and PE metadata are
// required before any path can enter installation inventory.
func windowsNativePaths(home string, pathDirs []string) []string {
	locations := make([]string, 0, len(pathDirs)+4)
	for _, dir := range pathDirs {
		if filepath.IsAbs(dir) {
			locations = append(locations, filepath.Join(dir, "claude.exe"))
		}
	}
	if filepath.IsAbs(home) {
		locations = append(locations,
			filepath.Join(home, ".local", "bin", "claude.exe"),
			filepath.Join(home, "AppData", "Local", "Programs", "Claude", "claude.exe"),
			filepath.Join(home, "AppData", "Local", "Microsoft", "WinGet", "Links", "claude.exe"),
		)
	}
	if root := os.Getenv("ProgramFiles"); filepath.IsAbs(root) {
		locations = append(locations, filepath.Join(root, "Claude", "claude.exe"))
	}
	return locations
}
