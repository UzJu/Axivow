package deepseekharness

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

type installation struct {
	path, key, surface, version, versionSource, anchor string
}

func discoverInstallations(opts Options) ([]installation, string) {
	var paths []string
	reason := "未在 PATH 或用户目录中发现 dsh CLI"
	if opts.ResolveDSH != nil || opts.BinaryPath != "" {
		resolve := opts.ResolveDSH
		if resolve == nil {
			resolve = deepseekharness.ResolveBinary
		}
		exe, why := resolve(opts.Home, opts.BinaryPath)
		if exe != "" {
			paths = []string{exe}
		} else {
			reason = why
		}
	} else {
		paths = deepseekharness.BinaryCandidates(opts.Home)
	}
	var installs []installation
	for _, exe := range paths {
		path, key := execpaths.CanonicalFile(exe)
		if opts.DetectDSH != nil && path == "" {
			path, key = exe, exe
		}
		if path == "" {
			continue
		}
		version, manifest, _ := packagejson.VersionFromBinary(path, "@deepseek-ai/dsh")
		source := "npm-manifest"
		if opts.DetectDSH != nil {
			version, _ = opts.DetectDSH(opts.Home, opts.BinaryPath)
			source = "cli-probe"
		}
		// The npm shim and POSIX symlink are aliases of the package.
		if canonical, physical := execpaths.CanonicalFile(manifest); canonical != "" && version != "" {
			manifest, key = canonical, physical
		}
		installs = append(installs, installation{path, key, "cli", version, source, manifest})
	}
	for _, candidate := range desktopCandidates(opts.Home) {
		path, key := execpaths.CanonicalFile(candidate.Path)
		if path == "" {
			continue
		}
		dir := filepath.Dir(path)
		app := filepath.Join(dir, "resources", "app")
		if runtime.GOOS == "darwin" {
			app = filepath.Join(filepath.Dir(dir), "Resources", "app")
		}
		anchor := filepath.Join(app, "dsh", "package.json")
		version, _, _ := packagejson.VersionFromManifest(anchor, "@deepseek-ai/dsh", "@deepseek-ai/dsh-desktop")
		source := "npm-manifest"
		if version == "" {
			version, _, _ = packagejson.VersionFromManifest(filepath.Join(app, "package.json"), "deepseek-harness", "deepseek-harness-desktop", "dsh-desktop", "@deepseek-ai/dsh-desktop")
		}
		if version == "" {
			version, source = agentruntime.VersionText(candidate.Version), "uninstall-registry"
		}
		if version == "" {
			version, source = agentruntime.VersionText(execpaths.PEFileVersion(path)), "pe-file-version"
		}
		if version != "" && !strings.HasPrefix(version, "0.") && source == "pe-file-version" {
			version = "" // Current DSH releases are 0.x. Unidentified PE versions can be Electron versions.
		}
		if version == "" && runtime.GOOS == "darwin" {
			version, source = agentruntime.VersionText(execpaths.BundleVersion(filepath.Join(filepath.Dir(dir), "Info.plist"))), "info-plist"
		}
		installs = append(installs, installation{path, key, "desktop", version, source, anchor})
	}
	return installs, reason
}

func desktopCandidates(home string) []execpaths.DesktopCandidate {
	var paths []string
	switch runtime.GOOS {
	case "windows":
		name := "DeepSeek Harness.exe"
		paths = []string{
			filepath.Join(home, "AppData", "Local", "Programs", "DeepSeek Harness", name),
			filepath.Join(home, "AppData", "Local", "Programs", "deepseek-harness", name),
		}
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if root != "" {
				paths = append(paths, filepath.Join(root, "DeepSeek Harness", name))
			}
		}
		// Prefer validated uninstall entries so the version survives deduplication.
		candidates := execpaths.RegistryDesktop(home, "DeepSeek Harness", name)
		for _, path := range paths {
			candidates = append(candidates, execpaths.DesktopCandidate{Path: path})
		}
		return candidates
	case "darwin":
		name := filepath.Join("DeepSeek Harness.app", "Contents", "MacOS", "DeepSeek Harness")
		paths = []string{filepath.Join("/Applications", name), filepath.Join(home, "Applications", name)}
	case "linux":
		paths = []string{"/opt/DeepSeek Harness/deepseek-harness", "/opt/deepseek-harness/deepseek-harness"}
	}
	var out []execpaths.DesktopCandidate
	for _, path := range paths {
		out = append(out, execpaths.DesktopCandidate{Path: path})
	}
	return out
}

func installAsset(install installation) inventory.Asset {
	key := "deepseek-harness:install:" + install.surface + ":" + sha256Hex([]byte(install.key))
	asset := newAsset(inventory.AssetAgent, "deepseek-harness-install", key)
	asset.SourcePath, asset.ProductVersion = install.path, install.version
	asset.Metadata = map[string]any{"name": "DeepSeek Harness", "surface": install.surface,
		"install_path": install.path, "canonical_install_path": install.path, "install_evidence": true}
	if install.version == "" {
		asset.Metadata["version_error"] = "distribution_version_unknown"
	} else {
		asset.Metadata["version_source"] = install.versionSource
	}
	return asset
}
