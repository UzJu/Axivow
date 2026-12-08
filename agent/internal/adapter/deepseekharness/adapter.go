package deepseekharness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
)

const versionTimeout = 3 * time.Second

// Adapter is the deployment-configured DeepSeek Harness adapter. Configure must
// run before Capabilities/InstanceID/Install are used by the daemon; the mutex
// keeps the configuration readable while an install pass replaces it.
type Adapter struct {
	mu sync.RWMutex
	// config is returned as a copy so callers never observe a partial update.
	config Configuration
}

// New returns an adapter with documented defaults.
func New() *Adapter { return &Adapter{} }

// Configure replaces the deployment values. Empty fields keep defaults.
func (a *Adapter) Configure(c Configuration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config = c
}

// RulesVerified reports the explicit deployment assertion that both
// synchronous control points were verified on the target Harness build.
func (a *Adapter) RulesVerified() bool {
	return a.Configuration().RulesVerified
}

// Configuration returns a copy of the current deployment values.
func (a *Adapter) Configuration() Configuration {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config
}

// Enabled reports whether local enforcement is configured.
func (a *Adapter) Enabled() bool {
	return a.Configuration().Enabled
}

// Profile returns the configured profile, or the documented default.
func (a *Adapter) Profile() string {
	profile := strings.TrimSpace(a.Configuration().Profile)
	if profile == "" {
		return DefaultProfile
	}
	return profile
}

// HarnessHome resolves the Harness home for one user home, honouring the
// configured override first.
func (a *Adapter) HarnessHome(home string) string {
	if override := strings.TrimSpace(a.Configuration().Home); override != "" {
		return override
	}
	return HarnessHome(home)
}

// Descriptor identifies the product. Lifecycle stays preview: the integration
// is source-inspected, not yet field-verified on every Harness surface.
func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "DeepSeek Harness",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// InstanceID is stable per (Harness home, profile) so two profiles in one home
// never merge into one instance.
func (a *Adapter) InstanceID(home string) string {
	return instanceID(a.HarnessHome(home), a.Profile())
}

func instanceID(harnessHome, profile string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(harnessHome) + "|" + profile))
	return productID + "-" + hex.EncodeToString(sum[:8])
}

// InstanceIDFor derives the same per-(home, profile) instance identity the
// adapter reports. Discovery uses it to find that instance's runtime inventory
// cache without trusting a path supplied by the bundle.
func InstanceIDFor(harnessHome, profile string) string {
	return instanceID(harnessHome, profile)
}

// AgentsHome resolves the shared agents root: DSH_AGENTS_HOME, then ~/.agents.
// Like HarnessHome it honours the variable only for the current user.
func AgentsHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if value := strings.TrimSpace(os.Getenv("DSH_AGENTS_HOME")); value != "" {
			if strings.HasPrefix(value, "~/") || value == "~" {
				return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(value, "~"), "/"))
			}
			return value
		}
	}
	return filepath.Join(home, ".agents")
}

// HarnessHome resolves dsh's own state directory. DSH_HOME is Harness's
// configuration contract and is honoured only for the current user, matching
// how the product itself resolves its home; it never supplies Axivow settings.
func HarnessHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv("DSH_HOME")); env != "" {
			return env
		}
	}
	return filepath.Join(home, ".dsh")
}

// ProfileDir returns the profile directory inside a Harness home.
func ProfileDir(harnessHome, profile string) string {
	return filepath.Join(harnessHome, "profiles", profile)
}

// ProfilePackagePath returns the profile manifest path.
func ProfilePackagePath(harnessHome, profile string) string {
	return filepath.Join(ProfileDir(harnessHome, profile), "package.json")
}

// StatePathFor returns the per-(Harness home, profile) integration marker. A
// single shared marker would let one profile's install or uninstall rewrite and
// then delete another profile's bundle.
func StatePathFor(stateDir, harnessHome, profile string) string {
	sum := sha256.Sum256([]byte(productID + "\x00" + filepath.Clean(harnessHome) + "\x00" + profile))
	return filepath.Join(stateDir, productID+"-"+hex.EncodeToString(sum[:6])+".json")
}

// BundleDirFor returns the Axivow-owned bundle directory derived from the
// integration marker. It is regenerated on every install and never stores
// credentials.
func BundleDirFor(productStatePath string) string {
	base := strings.TrimSuffix(filepath.Base(productStatePath), filepath.Ext(productStatePath))
	return filepath.Join(filepath.Dir(productStatePath), base+"-bundle")
}

// Within reports whether path stays inside base. The uninstaller only deletes a
// bundle directory that the state file records inside the Axivow state
// directory, so a corrupted marker cannot point RemoveAll at arbitrary files.
func Within(base, path string) bool {
	baseAbs, err := filepath.Abs(base)
	if err != nil {
		return false
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(baseAbs, pathAbs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ResolveBinary returns the dsh CLI path and a reason when it cannot be found.
func ResolveBinary(home, configured string) (string, string) {
	return resolveBinary(home, configured)
}

// resolveBinary is replaceable in tests through findDSHBinary.
var resolveBinary = findDSHBinary

// detectVersion is replaceable in tests so gate/capability tests never execute
// a host installation.
var detectVersion = DetectVersion

func findDSHBinary(home, configured string) (string, string) {
	if configured = strings.TrimSpace(configured); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured, ""
		}
		return "", "配置的 integrations.deepseek_harness.binary_path 不存在或不是文件"
	}
	if paths := BinaryCandidates(home); len(paths) > 0 {
		return paths[0], ""
	}
	return "", "未在 PATH 或用户目录中发现 dsh CLI"
}

// BinaryCandidates enumerates read-only discovery paths. PATH lookup is only
// evidence for the current account; other homes supply their own paths.
func BinaryCandidates(home string) []string {
	current, _ := os.UserHomeDir()
	if home == "" {
		home = current
	}
	sameHome := filepath.Clean(home) == filepath.Clean(current)
	if goruntime.GOOS == "windows" {
		sameHome = strings.EqualFold(filepath.Clean(home), filepath.Clean(current))
	}
	var candidates []string
	dirs := append(execpaths.BinDirs(home, goruntime.GOOS), execpaths.RegistryBinDirs(home)...)
	if sameHome {
		if path, err := exec.LookPath("dsh"); err == nil {
			candidates = append(candidates, path)
		}
		if appData := os.Getenv("APPDATA"); goruntime.GOOS == "windows" && filepath.IsAbs(appData) {
			dirs = append(dirs, filepath.Join(appData, "npm"))
		}
		if prefix := os.Getenv("NPM_CONFIG_PREFIX"); filepath.IsAbs(prefix) {
			dirs = append(dirs, prefix, filepath.Join(prefix, "bin"))
		}
	}
	for _, dir := range dirs {
		candidates = append(candidates, execpaths.Candidates(dir, "dsh", goruntime.GOOS)...)
		if goruntime.GOOS == "windows" {
			candidates = append(candidates, filepath.Join(dir, "dsh.ps1"))
		}
	}
	var found []string
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if path, key := execpaths.CanonicalFile(candidate); path != "" && !seen[key] {
			seen[key] = true
			found = append(found, path)
		}
	}
	return found
}

// DetectVersion probes the installed Harness version with a short timeout. A
// missing binary, timeout or unparsable output returns ("", reason) rather
// than a guessed value.
func DetectVersion(home, configuredBinary string) (string, string) {
	path, reason := resolveBinary(home, configuredBinary)
	if path == "" {
		return "", reason
	}
	if version, _, reason := packagejson.VersionFromBinary(path, "@deepseek-ai/dsh"); version != "" {
		return version, ""
	} else if execpaths.Privileged() || goruntime.GOOS == "windows" {
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := runCommandOutput(ctx, path, "--version")
	if err != nil {
		return "", "无法执行 dsh --version（未安装或不在 PATH）"
	}
	if v := versionPattern.FindString(string(out)); v != "" {
		return v, ""
	}
	return "", "dsh --version 输出中没有版本号"
}

// command builds an exec.Cmd. Windows npm shims are .cmd files, which
// CreateProcess cannot execute directly, so they run through cmd.exe.
func command(ctx context.Context, path string, args ...string) *exec.Cmd {
	if goruntime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".ps1":
			all := append([]string{"-NoProfile", "-NonInteractive", "-File", path}, args...)
			return exec.CommandContext(ctx, "powershell.exe", all...)
		case ".cmd", ".bat":
			all := append([]string{"/c", path}, args...)
			return exec.CommandContext(ctx, "cmd.exe", all...)
		}
	}
	return exec.CommandContext(ctx, path, args...)
}

func runCommandOutput(ctx context.Context, path string, args ...string) ([]byte, error) {
	return command(ctx, path, args...).Output()
}
