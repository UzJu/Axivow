// Package cursor 是 Cursor 的产品 adapter：版本探测、能力报告、Axivow 自有
// 集成状态，以及用户级/项目级 hooks.json 的安装与卸载（见 hooksfile.go）。
package cursor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	productID      = "cursor"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// versionPattern extracts a semver-ish version from `cursor-agent --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// plistVersionPattern accepts dotted bundle versions such as 3.2 or 3.2.16.
var plistVersionPattern = regexp.MustCompile(`^\d+(?:\.\d+)+(?:[-+][0-9A-Za-z.-]+)?$`)

// infoPlistPath is the macOS Cursor.app version fallback. It is a variable so
// tests can point at a synthetic bundle instead of the host application.
var infoPlistPath = "/Applications/Cursor.app/Contents/Info.plist"

// defaultCursorSystemPaths are absolute fallback install locations. Tests call
// detectVersion with an explicit empty slice so they never read a real host
// installation.
var defaultCursorSystemPaths = []string{
	"/opt/homebrew/bin/cursor-agent",
	"/usr/local/bin/cursor-agent",
	"/usr/bin/cursor-agent",
}

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "Cursor",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// CursorHome returns the Cursor configuration directory for a user home.
// Cursor documents no custom configuration-directory environment variable, so
// none is read here.
func CursorHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".cursor")
}

// HooksPath returns the user-level hooks.json path for a user home.
func HooksPath(home string) string {
	return filepath.Join(CursorHome(home), "hooks.json")
}

// CursorInstanceID is a stable identifier for the Cursor installation in the
// given user home. It never merges with Claude Code or Codex installation IDs.
func CursorInstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|cursor"))
	return "cursor-" + hex.EncodeToString(sum[:8])
}

// DetectVersion probes the installed cursor-agent CLI first and falls back to
// the macOS Cursor.app bundle version. A missing binary, timeout, unparsable
// output or missing bundle returns ("", reason) rather than a guessed value.
func DetectVersion(home string) (string, string) {
	return detectVersion(home, exec.LookPath, defaultCursorSystemPaths, runtime.GOOS, infoPlistPath)
}

func detectVersion(home string, lookPath func(string) (string, error), systemPaths []string, goos, plistPath string) (string, string) {
	version, reason := versionFromCLI(home, lookPath, systemPaths)
	if version != "" {
		return version, ""
	}
	if goos == "darwin" {
		if v := versionFromInfoPlist(plistPath); v != "" {
			return v, ""
		}
		return "", "cursor-agent 不可用（" + reason + "）；未读取到 Cursor.app 的 CFBundleShortVersionString"
	}
	return "", reason
}

func versionFromCLI(home string, lookPath func(string) (string, error), systemPaths []string) (string, string) {
	path, reason := resolveCursorBinary(home, lookPath, systemPaths)
	if path == "" {
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", "cursor-agent --version failed (not installed, timed out or not executable)"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	if line == "" {
		return "", "cursor-agent --version printed nothing"
	}
	return "", "cursor-agent --version printed no version"
}

// resolveCursorBinary first uses PATH, then user-local install locations and
// the injected system fallbacks. The machine service runs as root, whose PATH
// lacks user-specific bin dirs; tests pass a nil/empty systemPaths slice.
func resolveCursorBinary(home string, lookPath func(string) (string, error), systemPaths []string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if lookPath != nil {
		if path, err := lookPath("cursor-agent"); err == nil && path != "" {
			return path, ""
		}
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "cursor-agent"),
		filepath.Join(home, ".cursor", "bin", "cursor-agent"),
	}
	candidates = append(candidates, systemPaths...)
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, ""
		}
	}
	return "", "cursor-agent not found in PATH or the user home"
}

// versionFromInfoPlist reads CFBundleShortVersionString from an XML plist.
// A binary plist or missing key returns "" instead of a partial guess.
func versionFromInfoPlist(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	dec := xml.NewDecoder(f)
	pending := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key":
			var key string
			if err := dec.DecodeElement(&key, &start); err != nil {
				return ""
			}
			pending = strings.TrimSpace(key) == "CFBundleShortVersionString"
		case "string":
			if !pending {
				continue
			}
			var value string
			if err := dec.DecodeElement(&value, &start); err != nil {
				return ""
			}
			value = strings.TrimSpace(value)
			if plistVersionPattern.MatchString(value) {
				return value
			}
			return ""
		}
	}
}

// ProjectState 记录一个项目根的安装结果与仓库可见性。
type ProjectState struct {
	Root       string `json:"root"`
	Path       string `json:"path"`
	GitTracked string `json:"git_tracked"`
}

// SkippedRoot 记录因不可用而未安装的项目根（见 hooksfile.go）。
type SkippedRoot struct {
	Root   string `json:"root"`
	Reason string `json:"reason"`
}

// IntegrationState is the Axivow-owned marker for a Cursor integration. It
// records which hooks files Axivow installed so Uninstall can clean only its
// own entries, plus the expected hooks hash for integrity checks.
type IntegrationState struct {
	Product        string         `json:"product"`
	AdapterVersion string         `json:"adapter_version"`
	ProductVersion string         `json:"product_version"`
	Scope          string         `json:"scope"`
	Enabled        bool           `json:"enabled"`
	FailClosed     bool           `json:"fail_closed"`
	UserPath       string         `json:"user_path"`
	Projects       []ProjectState `json:"projects"`
	Skipped        []SkippedRoot  `json:"skipped"`
	HooksHash      string         `json:"hooks_hash"`
	GitTracked     string         `json:"git_tracked"`
	// CreatedPaths 记录安装器新建的 hooks.json 与其 .cursor 目录。卸载只删除这些
	// 路径上变空的文件/目录，用户预存的配置不会被当成 Axivow 产物清理。
	CreatedPaths []string `json:"created_paths,omitempty"`
	// Integrity 是写入状态时的完整性快照；能力上报会重新校验当前文件。
	Integrity string `json:"integrity,omitempty"`
	// LastHookEventAt 在 HandleHook 首次（随后每分钟至多一次）成功处理事件后
	// 更新，用于把 hook:runtime 从 pending_review 转为 supported。
	LastHookEventAt *time.Time `json:"last_hook_event_at,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	InstalledAt     time.Time  `json:"installed_at"`
}

// NewIntegrationState builds the marker written after an install attempt.
func NewIntegrationState(productVersion string) IntegrationState {
	return IntegrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		ProductVersion: productVersion,
		Projects:       []ProjectState{},
		Skipped:        []SkippedRoot{},
		InstalledAt:    time.Now().UTC(),
	}
}

// ReadIntegrationState reads a previously written marker. A missing file
// returns (nil, nil); corrupt content returns an error.
func ReadIntegrationState(path string) (*IntegrationState, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state IntegrationState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("解析 Cursor 集成状态 %q: %w", path, err)
	}
	return &state, nil
}

// integrationStateLockSuffix 是状态文件锁后缀；安装器与 Hook 进程用它串行化
// 读-改-写，避免 last_hook_event_at 覆盖安装结果或反向覆盖。
const integrationStateLockSuffix = ".lock"

// WriteIntegrationState writes (or refreshes) the Axivow-owned state file.
//
// 该文件不含密钥，并且安装者与 Cursor hook 进程可能是不同用户：文件用 0644、
// 目录用 0755，与策略缓存权限一致。两种权限都显式 Chmod，不受 umask 影响。
// 写入在排他文件锁内完成，和 Hook 进程的 last_hook_event_at 更新互不覆盖。
func WriteIntegrationState(path string, state IntegrationState) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	release, err := acquireFileLock(path + integrationStateLockSuffix)
	if err != nil {
		return err
	}
	defer release()
	if state.Integrity == "" {
		state.Integrity = computeIntegrity(&state)
	}
	return writeIntegrationState(path, state)
}

// UpdateIntegrationState 在排他锁内读取并修改现有状态文件。mutate 返回 false
// 表示无需写回。状态文件缺失或损坏时返回错误，由调用方决定是否忽略；Hook
// 证据更新不得因此创建状态文件或覆盖安装记录。
func UpdateIntegrationState(path string, mutate func(*IntegrationState) bool) error {
	if path == "" {
		return nil
	}
	// 不创建目录：Hook 证据更新不得无中生有地留下状态目录或文件。
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return err
	}
	release, err := acquireFileLock(path + integrationStateLockSuffix)
	if err != nil {
		return err
	}
	defer release()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var state IntegrationState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("解析 Cursor 集成状态 %q: %w", path, err)
	}
	if !mutate(&state) {
		return nil
	}
	return writeIntegrationState(path, state)
}

// writeIntegrationState 执行实际写入；调用方必须已持有状态锁。
func writeIntegrationState(path string, state IntegrationState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cursor-integration-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// RemoveIntegrationState removes only the Axivow-owned state file.
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	release, err := acquireFileLock(path + integrationStateLockSuffix)
	if err != nil {
		return err
	}
	defer release()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// HooksFiles 返回状态记录的用户级与项目级 hooks.json 路径，用于完整性校验。
func (s *IntegrationState) HooksFiles() []string {
	paths := make([]string, 0, 1+len(s.Projects))
	if s.UserPath != "" {
		paths = append(paths, s.UserPath)
	}
	for _, project := range s.Projects {
		if project.Path != "" {
			paths = append(paths, project.Path)
		}
	}
	return paths
}
