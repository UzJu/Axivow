package deepseekharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/deepseek-harness"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	installTimeout = 180 * time.Second
	bridgeFileMode = 0o600
)

// InstallConfig carries the primitive install inputs. It mirrors
// integration.InstallOptions without importing the integration package.
type InstallConfig struct {
	HarnessHome string
	// UserHome 是 OS 账户 home，只用于 CLI 探测（PATH/%APPDATA%/npm prefix）。
	// 它不能由 HarnessHome 代替：DSH_HOME 可以指向任意数据目录。
	UserHome         string
	Profile          string
	BinaryPath       string
	AgentBinary      string
	AxivowConfigPath string
	ProductStatePath string
	HelperStatePath  string
	// HookTimeoutSeconds bounds one synchronous bridge decision.
	HookTimeoutSeconds int
	// FailClosed denies at the two verified control points when neither the
	// helper nor the CLI can answer.
	FailClosed bool
	// MaxObserveInflight bounds fallback CLI subprocesses for observations.
	MaxObserveInflight int
}

// userHomeFor resolves the OS account home used for CLI discovery (PATH,
// %APPDATA%, npm prefix). It deliberately ignores HarnessHome.
func (cfg InstallConfig) userHomeFor() string {
	if home := strings.TrimSpace(cfg.UserHome); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

// integrationState is the Axivow-owned marker for one Harness profile. It
// records what Axivow installed and never contains Harness credentials.
type integrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	BundleName     string    `json:"bundle_name"`
	BundleVersion  string    `json:"bundle_version"`
	BundleDir      string    `json:"bundle_dir"`
	HarnessHome    string    `json:"harness_home"`
	Profile        string    `json:"profile"`
	ProfileDir     string    `json:"profile_dir"`
	CLI            string    `json:"cli,omitempty"`
	Mode           string    `json:"mode"`
	InstalledAt    time.Time `json:"installed_at"`
}

// bridgeFile is read by index.js at apply time. It carries only local paths and
// bounded budgets, never tokens or policy content.
type bridgeFile struct {
	Schema             string `json:"schema"`
	AgentBinary        string `json:"agentBinary"`
	AxivowConfigPath   string `json:"axivowConfigPath"`
	HarnessHome        string `json:"harnessHome"`
	Profile            string `json:"profile"`
	HarnessVersion     string `json:"harnessVersion,omitempty"`
	BundleName         string `json:"bundleName"`
	BundleVersion      string `json:"bundleVersion"`
	TimeoutMS          int    `json:"timeoutMs"`
	FailClosed         bool   `json:"failClosed"`
	MaxObserveInflight int    `json:"maxObserveInflight"`
	HelperStatePath    string `json:"helperStatePath,omitempty"`
	// InventoryEnabled turns on the bounded runtime registry observation
	// (tools/skills). Older bundles without the module must not be told to
	// publish: the plugin treats a missing flag as disabled.
	InventoryEnabled bool `json:"inventoryEnabled"`
	// ControlEnabled lets the bundle poll the helper's local control queue for
	// a verified kill_session command. Older bundles ignore it.
	ControlEnabled bool   `json:"controlEnabled"`
	InstalledAt    string `json:"installedAt"`
}

// runDSH executes the Harness CLI. It is replaceable in tests so no test
// depends on a host installation.
var runDSH = defaultRunDSH

func defaultRunDSH(ctx context.Context, exe, harnessHome string, args ...string) ([]byte, error) {
	if goruntime.GOOS == "windows" && execpaths.ServiceAccount() {
		return nil, errors.New("DeepSeek Harness plugin management requires a user session; service accounts have no per-user Harness profile")
	}
	cctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	cmd := command(cctx, exe, args...)
	cmd.Dir = harnessHome
	cmd.Env = append(os.Environ(), "DSH_HOME="+harnessHome)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// The package manager's stderr can echo registry credentials; the error
		// carries only the command and the exit failure.
		return nil, fmt.Errorf("dsh %s: %w", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

// Install writes the Axivow bundle and registers it in the Harness profile
// through the product's own plugin manager. Axivow never edits the profile
// manifest or lockfile by hand.
func Install(ctx context.Context, cfg InstallConfig) error {
	if cfg.ProductStatePath == "" {
		return errors.New("deepseek-harness: ProductStatePath 不能为空")
	}
	profile := strings.TrimSpace(cfg.Profile)
	if profile == "" {
		profile = DefaultProfile
	}
	if err := ValidateProfileName(profile); err != nil {
		return err
	}
	harnessHome := strings.TrimSpace(cfg.HarnessHome)
	if harnessHome == "" {
		harnessHome, _ = os.UserHomeDir()
		harnessHome = HarnessHome(harnessHome)
	}
	if info, err := os.Stat(harnessHome); err != nil || !info.IsDir() {
		return fmt.Errorf("DeepSeek Harness home 不存在：%s（先用 dsh 初始化）", harnessHome)
	}
	profileDir := ProfileDir(harnessHome, profile)
	if _, err := os.Stat(ProfilePackagePath(harnessHome, profile)); err != nil {
		// 不静默切换到另一个 profile：把实际存在的 profile 列出来，由用户显式
		// 选择。把 desktop 的安装写成 web 生效是最危险的误报。
		return fmt.Errorf("Harness profile %q 未初始化（%s）；先运行 dsh --profile %s。已初始化的 profile：%s",
			profile, profileDir, profile, strings.Join(availableProfiles(harnessHome), "、"))
	}
	exe, reason := resolveBinary(cfg.userHomeFor(), cfg.BinaryPath)
	if exe == "" {
		return fmt.Errorf("%w: 未找到 dsh CLI：%s", adapter.ErrProductNotInstalled, reason)
	}

	timeoutSeconds := cfg.HookTimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = DefaultHookTimeoutSeconds
	}
	inflight := cfg.MaxObserveInflight
	if inflight <= 0 {
		inflight = DefaultMaxObserveInflight
	}

	// Overwrite the bundle files in place instead of removing the directory
	// first: a failure while staging must not destroy a working previous
	// install that the profile still references.
	bundleDir := BundleDirFor(cfg.ProductStatePath)
	if err := pluginasset.CopyTo(bundleDir); err != nil {
		return err
	}
	version, _ := detectVersion(harnessHome, exe)
	if err := writeBridgeFile(bundleDir, cfg, harnessHome, profile, version, timeoutSeconds*1000, inflight); err != nil {
		return err
	}

	state := integrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		BundleName:     AxivowBundleName,
		BundleVersion:  pluginasset.Version,
		BundleDir:      bundleDir,
		HarnessHome:    filepath.Clean(harnessHome),
		Profile:        profile,
		ProfileDir:     profileDir,
		CLI:            exe,
		Mode:           "registering",
		InstalledAt:    time.Now().UTC(),
	}
	// Do not erase a previous marker before the new registration succeeds: a
	// failed upgrade must leave the old install diagnosable and removable.
	if _, err := runDSH(ctx, exe, harnessHome, "plugin", "--profile", profile, "add", bundleDir); err != nil {
		return fmt.Errorf("向 Harness profile 注册 Axivow bundle 失败：%w", err)
	}

	gate := gateForProfile(harnessHome, profile)
	if gate.State != "ok" {
		// The CLI may report success while the profile cannot resolve the
		// bundle (for example a rejected platform or a partial pnpm run).
		// Record the profile so uninstall can clean it, then report the truth.
		_ = writeIntegrationState(cfg.ProductStatePath, state)
		return fmt.Errorf("bundle 已注册但 profile 尚未生效：%s", gate.Reason)
	}
	state.Mode = "bundle"
	return writeIntegrationState(cfg.ProductStatePath, state)
}

// Uninstall removes only the Axivow bundle from the profile and deletes the
// Axivow-owned bundle directory and marker.
func Uninstall(ctx context.Context, cfg InstallConfig) error {
	if strings.TrimSpace(cfg.ProductStatePath) == "" {
		return errors.New("deepseek-harness: ProductStatePath 不能为空")
	}
	statePath := cfg.ProductStatePath
	state, stateErr := ReadIntegrationState(statePath)
	if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) {
		// An unreadable marker cannot tell us which profile and bundle
		// directory this installation owns. Deleting a guessed path could
		// remove another profile's live bundle.
		return fmt.Errorf("无法读取 DeepSeek Harness 安装状态（%s）：%w", cfg.ProductStatePath, stateErr)
	}
	harnessHome := strings.TrimSpace(cfg.HarnessHome)
	profile := strings.TrimSpace(cfg.Profile)
	binaryPath := cfg.BinaryPath
	if state == nil {
		// The configured profile (and therefore the derived state path) may
		// have changed after installation. Fall back to the single recorded
		// installation for this Harness home, then to the single recorded
		// installation overall. Multiple matches are ambiguous and refuse.
		stateDir := filepath.Dir(statePath)
		found, foundPath, err := FindInstalledState(stateDir, harnessHome, "")
		if err != nil {
			return err
		}
		if found == nil {
			found, foundPath, err = FindInstalledState(stateDir, "", "")
			if err != nil {
				return err
			}
		}
		if found != nil {
			state = found
			statePath = foundPath
		}
	}
	if state != nil {
		// The recorded install is authoritative; configuration may have been
		// edited since it was written.
		if state.HarnessHome != "" {
			harnessHome = state.HarnessHome
		}
		if state.Profile != "" {
			profile = state.Profile
		}
		if state.CLI != "" && binaryPath == "" {
			binaryPath = state.CLI
		}
	}
	if harnessHome == "" {
		home, _ := os.UserHomeDir()
		harnessHome = HarnessHome(home)
	}
	if profile == "" {
		profile = DefaultProfile
	}
	bundleDir := BundleDirFor(statePath)
	if state != nil && state.BundleDir != "" {
		bundleDir = state.BundleDir
	}
	if !Within(filepath.Dir(statePath), bundleDir) {
		return fmt.Errorf("安装状态记录的 bundle 目录不在 Axivow 状态目录内，拒绝删除：%s", bundleDir)
	}

	var configErr error
	selected, known := profileReference(harnessHome, profile)
	switch {
	case !known:
		// An unreadable or invalid manifest cannot confirm that the profile no
		// longer references the bundle. Deleting the linked directory would
		// break the profile, so keep it for a later retry.
		configErr = fmt.Errorf("无法确认 Harness profile 是否仍引用 %s（package.json 不可读或无效）；保留 bundle 目录", AxivowBundleName)
	case selected:
		exe, reason := resolveBinary(cfg.userHomeFor(), binaryPath)
		if exe == "" {
			configErr = fmt.Errorf("%w: dsh CLI 未安装（%s）；profile 仍选择 %s，保留 bundle 目录", adapter.ErrProductNotInstalled, reason, AxivowBundleName)
		} else if _, err := runDSH(ctx, exe, harnessHome, "plugin", "--profile", profile, "remove", AxivowBundleName); err != nil {
			configErr = fmt.Errorf("从 Harness profile 移除 Axivow bundle 失败：%w", err)
		}
	}
	if configErr != nil {
		return configErr
	}
	if err := os.RemoveAll(bundleDir); err != nil {
		return err
	}
	if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// profileReference reports whether the profile manifest still lists the Axivow
// bundle and whether that could be determined. A missing file is a known "not
// selected"; an unreadable or invalid file is unknown and must block deletion.
func profileReference(harnessHome, profile string) (selected, known bool) {
	data, err := os.ReadFile(ProfilePackagePath(harnessHome, profile))
	if err != nil {
		return false, os.IsNotExist(err)
	}
	var manifest profileManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return false, false
	}
	for _, name := range manifest.DSH.Profile.Bundles {
		if strings.TrimSpace(name) == AxivowBundleName {
			return true, true
		}
	}
	return false, true
}

// availableProfiles lists initialized profiles for diagnostics. It never
// changes the configured profile.
func availableProfiles(harnessHome string) []string {
	entries, err := os.ReadDir(filepath.Join(harnessHome, "profiles"))
	if err != nil {
		return []string{"（无）"}
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := os.Stat(ProfilePackagePath(harnessHome, entry.Name())); err == nil {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return []string{"（无）"}
	}
	sort.Strings(names)
	return names
}

func gateForProfile(harnessHome, profile string) GateReport {
	a := New()
	a.Configure(Configuration{Home: harnessHome, Profile: profile})
	return a.GateState(harnessHome)
}

func writeBridgeFile(dir string, cfg InstallConfig, harnessHome, profile, version string, timeoutMS, inflight int) error {
	data, err := json.MarshalIndent(bridgeFile{
		Schema:             "axivow.deepseek-harness.bridgefile/v1",
		AgentBinary:        cfg.AgentBinary,
		AxivowConfigPath:   cfg.AxivowConfigPath,
		HarnessHome:        harnessHome,
		Profile:            profile,
		HarnessVersion:     version,
		BundleName:         AxivowBundleName,
		BundleVersion:      pluginasset.Version,
		TimeoutMS:          timeoutMS,
		FailClosed:         cfg.FailClosed,
		MaxObserveInflight: inflight,
		HelperStatePath:    cfg.HelperStatePath,
		InventoryEnabled:   true,
		ControlEnabled:     true,
		InstalledAt:        time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "bridge.json"), append(data, '\n'))
}

// FindInstalledState returns the single recorded installation for one Harness
// home (optionally narrowed to a profile), including unfinished registrations.
// It lets the hook gate and uninstall keep working after an operator edits the
// configured profile without orphaning the installation that is recorded.
func FindInstalledState(stateDir, harnessHome, profile string) (*integrationState, string, error) {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	type candidate struct {
		state *integrationState
		path  string
	}
	var bundles, others []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || !strings.HasPrefix(entry.Name(), productID+"-") {
			continue
		}
		path := filepath.Join(stateDir, entry.Name())
		state, err := ReadIntegrationState(path)
		if err != nil || state == nil {
			continue
		}
		// Include unfinished registrations so uninstall can clean them after a
		// failed add. The gate still rejects a non-bundle mode when it reads
		// this result.
		if state.Product != productID {
			continue
		}
		if harnessHome != "" && filepath.Clean(state.HarnessHome) != filepath.Clean(harnessHome) {
			continue
		}
		if profile != "" && state.Profile != profile {
			continue
		}
		if state.Mode == "bundle" {
			bundles = append(bundles, candidate{state: state, path: path})
		} else {
			others = append(others, candidate{state: state, path: path})
		}
	}
	// Prefer a completed installation over an unfinished registration: a
	// failed install must not make a live bundle look ambiguous.
	pick := func(list []candidate) (*candidate, error) {
		switch len(list) {
		case 0:
			return nil, nil
		case 1:
			return &list[0], nil
		default:
			return nil, fmt.Errorf("存在多个 DeepSeek Harness 安装状态，无法确定生效的 profile")
		}
	}
	chosen, err := pick(bundles)
	if err != nil {
		return nil, "", err
	}
	if chosen == nil {
		chosen, err = pick(others)
		if err != nil {
			return nil, "", err
		}
	}
	if chosen == nil {
		return nil, "", nil
	}
	return chosen.state, chosen.path, nil
}

// ReadIntegrationState returns the Axivow marker, or nil when absent.
func ReadIntegrationState(path string) (*integrationState, error) {
	if path == "" {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var state integrationState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func writeIntegrationState(path string, state integrationState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".deepseek-harness-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(bridgeFileMode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// RecordGateCoverageGap writes a coverage gap for a hook invocation the core
// refused before evaluating policy (disabled, not installed, unsupported
// version). It never fabricates a decision.
func RecordGateCoverageGap(spoolPath, eventName, reason, instanceID string) {
	// Gate gaps are decided before the envelope is parsed, so there is no
	// stable event identity or schema version to preserve.
	recordCoverageGap(spoolPath, eventName, reason, instanceID, "", "")
}
