// Cline (VS Code 系扩展) 的产品 adapter 元数据、路径解析与版本探测。
// Hook 脚本的安装/卸载与完整性校验见 hooksfile.go，事件解析与决策见 hook.go。
// 契约见 docs/architecture/cline-adapter-hooks.md。
package cline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// clineExtensionID 是 VS Code 系 Marketplace 扩展 ID；Cursor/Windsurf/
// VSCodium/Insiders 使用同一 ID。
const clineExtensionID = "saoudrizwan.claude-dev"

// vscodeVariantDirs 是各 VS Code 系产品的用户扩展目录（相对 home）。
var vscodeVariantDirs = []string{".vscode", ".vscode-insiders", ".cursor", ".windsurf", ".vscode-oss"}

// wiredEvents 是 4.1.26 实际接线的 6 个扩展事件（契约 §3.1）。安装只注册这些；
// 声明但未接线的 TaskResume/Notification/PreCompact 不写脚本。
var wiredEvents = []string{
	"TaskStart",
	"UserPromptSubmit",
	"PreToolUse",
	"PostToolUse",
	"TaskComplete",
	"TaskCancel",
}

// wiredEventSet 用于校验安装事件名，避免任意字符串进入脚本路径或命令。
var wiredEventSet = func() map[string]bool {
	set := make(map[string]bool, len(wiredEvents))
	for _, event := range wiredEvents {
		set[event] = true
	}
	return set
}()

// Adapter 声明 Cline adapter 元数据。Hook 安装/运行时能力为 preview；
// JetBrains/Desktop 表面未确认前不宣称支持。
type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "Cline",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// ManagedHookEvents 返回 Axivow 注册的 6 个扩展事件名（副本）。
func ManagedHookEvents() []string {
	out := make([]string, len(wiredEvents))
	copy(out, wiredEvents)
	return out
}

// Home 返回 Cline 的用户数据目录（~/.cline）。
func Home(home string) string {
	return filepath.Join(home, ".cline")
}

// GlobalStatePath 返回 Cline 的启用开关文件 ~/.cline/data/globalState.json。
func GlobalStatePath(home string) string {
	return filepath.Join(Home(home), "data", "globalState.json")
}

// InstanceID 返回 Cline 在该用户 home 下的稳定安装标识，不与其他产品合并。
func InstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|cline"))
	return "cline-" + hex.EncodeToString(sum[:8])
}

// Documents 解析 Cline 全局 Hooks 所在的 Documents 目录。Windows 下优先
// ~/Documents，其次 ~/OneDrive/Documents；两者都不存在时返回明确错误，绝不猜测。
func Documents(home string) (string, error) {
	return documentsFor(home, runtime.GOOS, isDir)
}

// documentsFor 是 Documents 的可注入版本：GOOS 与目录探测由调用方给出，
// 测试不需要真实 Windows 主机。
func documentsFor(home, goos string, isDirectory func(string) bool) (string, error) {
	if goos == "windows" {
		local := filepath.Join(home, "Documents")
		if isDirectory(local) {
			return local, nil
		}
		oneDrive := filepath.Join(home, "OneDrive", "Documents")
		if isDirectory(oneDrive) {
			return oneDrive, nil
		}
		return "", fmt.Errorf("无法确定 Cline 全局 Hook 目录：%q 与 %q 均不存在", local, oneDrive)
	}
	return filepath.Join(home, "Documents"), nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// DetectVersion 探测 VS Code 系扩展中 Cline 的版本。找不到时返回空版本与原因，
// 绝不猜测。只读取扩展目录名和 extensions.json，不执行 Cline。
func DetectVersion(home string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sawExtensionsDir := false
	for _, variant := range vscodeVariantDirs {
		dir := filepath.Join(home, variant, "extensions")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sawExtensionsDir = true
		if version := versionFromExtensionsJSON(filepath.Join(dir, "extensions.json")); version != "" {
			return version, ""
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			if version, ok := extensionDirVersion(entry.Name()); ok {
				return version, ""
			}
		}
	}
	if !sawExtensionsDir {
		return "", "未发现 VS Code 系扩展目录"
	}
	return "", "未在扩展目录发现 Cline（" + clineExtensionID + "）"
}

// versionFromExtensionsJSON 从 extensions.json 中读取 Cline 扩展版本。
func versionFromExtensionsJSON(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var entries []struct {
		Identifier struct {
			ID string `json:"id"`
		} `json:"identifier"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.Identifier.ID == clineExtensionID && entry.Version != "" {
			return entry.Version
		}
	}
	return ""
}

// extensionDirVersion 从 saoudrizwan.claude-dev-<version>[-<platform>] 目录名
// 提取版本号。
func extensionDirVersion(name string) (string, bool) {
	prefix := clineExtensionID + "-"
	if !strings.HasPrefix(name, prefix) {
		return "", false
	}
	version := strings.TrimPrefix(name, prefix)
	if i := strings.IndexByte(version, '-'); i > 0 {
		version = version[:i]
	}
	if version == "" || !strings.ContainsAny(version, "0123456789") {
		return "", false
	}
	return version, true
}

// Capabilities 是 Task 6 的最小能力表；完整事件级能力在后续任务实现。
// 每个非 supported 条目都带原因，且不把“已安装 adapter”当作所有事件已生效。
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	versionState := adapter.CapabilitySupported
	if version == "" {
		versionState = adapter.CapabilityUnknown
	}
	return []adapter.Capability{
		{
			Name:           "cline.version",
			State:          versionState,
			Reason:         versionReason,
			ProductVersion: version,
			Surface:        "vs-code",
		},
		{
			Name:    "discovery:assets",
			State:   adapter.CapabilitySupported,
			Surface: "vs-code",
			Reason:  "只读发现 VS Code 系扩展/CLI/JetBrains/Desktop 安装证据、规则资产、MCP 设置存在性与 hook 脚本清单",
			Actions: []string{"observe"},
		},
		{
			Name:    "hook:install",
			State:   adapter.CapabilityUnknown,
			Surface: "vs-code",
			Reason:  "安装能力取决于扩展版本与 hooksEnabled；完整能力表在后续任务上报",
		},
		{
			Name:    "hook:runtime",
			State:   adapter.CapabilityUnknown,
			Surface: "vs-code",
			Reason:  "尚未观测到事件",
		},
		{
			Name:    "hook:redact",
			State:   adapter.CapabilityUnsupported,
			Surface: "vs-code",
			Reason:  "文件式 hook 不支持改写入参",
		},
	}
}
