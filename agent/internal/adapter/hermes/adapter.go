// Package hermes 是 Hermes Agent 的产品 adapter。当前阶段只实现版本探测、只读
// 发现、能力报告与 Axivow 自有状态标记：不注册 shell hooks、不修改 Hermes
// config.yaml，也不读取 auth.json、.env、SOUL.md 或 session transcripts。
package hermes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	productID      = "hermes"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// versionPattern 从 `hermes --version` 输出中提取第一个语义版本，例如
// "Hermes Agent v0.20.5 (2026.8.19)" 中的 0.20.5；不把随后的日期当作版本。
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "Hermes",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// HermesHome 返回给定用户 home 对应的 Hermes 配置目录。当前用户的 home 会遵守
// HERMES_HOME（Hermes 自身也使用该变量），这是对第三方软件环境变量的观察，不是
// 读取 Axivow 配置。Windows 默认目录为 %LOCALAPPDATA%\hermes，其余为 ~/.hermes。
func HermesHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	current, err := os.UserHomeDir()
	isCurrent := err == nil && filepath.Clean(home) == filepath.Clean(current)
	if isCurrent {
		if env := strings.TrimSpace(os.Getenv("HERMES_HOME")); env != "" {
			return env
		}
	}
	if runtime.GOOS == "windows" {
		if isCurrent {
			if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
				return filepath.Join(local, "hermes")
			}
		}
		return filepath.Join(home, "AppData", "Local", "hermes")
	}
	return filepath.Join(home, ".hermes")
}

// ConfigPath 返回 Hermes config.yaml 的路径。
func ConfigPath(home string) string {
	return filepath.Join(HermesHome(home), "config.yaml")
}

// HermesInstanceID 是某个用户 home 下 Hermes 安装的稳定标识，不会与 Claude
// Code、Codex 或 Axivow 自身的安装 ID 合并。
func HermesInstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|hermes"))
	return "hermes-" + hex.EncodeToString(sum[:8])
}

// DetectVersion 在短超时内探测已安装的 Hermes CLI 版本。二进制缺失、执行失败或
// 输出中没有版本号时返回 ("", reason)，不猜测版本；执行失败时原因包含实际使用
// 的二进制路径与经过截断/压缩的错误输出，避免把“未安装”与“执行出错”混为一谈。
func DetectVersion(home string) (string, string) {
	path, reason := resolveHermesBinary(home)
	if path == "" {
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return "", versionFailureReason(ctx, path, err, out)
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	if line == "" {
		return "", "hermes --version 输出为空"
	}
	return "", "hermes --version 输出中没有版本号"
}

// versionFailureReason 生成可诊断但不泄漏敏感信息的失败原因：只保留路径、超时
// 或退出状态，以及截断到 64 字符并压缩空白后的 stderr/stdout 摘要。
func versionFailureReason(ctx context.Context, path string, err error, out []byte) string {
	prefix := "执行 " + path + " --version 失败"
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return prefix + "：执行超过 " + versionTimeout.String()
	}
	detail := strings.Join(strings.Fields(string(out)), " ")
	if detail == "" {
		detail = err.Error()
	}
	if r := []rune(detail); len(r) > versionMaxLen {
		detail = string(r[:versionMaxLen])
	}
	if detail == "" {
		return prefix
	}
	return prefix + "：" + detail
}

// resolveHermesBinary 先查 PATH，再查常见安装位置。以机器服务身份运行（root）
// 时 PATH 缺少用户级 bin 目录，因此仍按用户 home 逐项探测。
func resolveHermesBinary(home string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if path, err := exec.LookPath("hermes"); err == nil && path != "" {
		return path, ""
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "hermes"),
		"/opt/homebrew/bin/hermes",
		"/usr/local/bin/hermes",
		"/usr/bin/hermes",
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, ""
		}
	}
	return "", "未在 PATH 或用户目录中发现 Hermes CLI"
}

// Capabilities 如实报告当前 adapter 的能力：只读发现已实现，shell hooks 运行
// 时与安装尚未接入。
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	state := adapter.CapabilitySupported
	if version == "" {
		state = adapter.CapabilityUnknown
	}
	return []adapter.Capability{
		{
			Name:           "hermes.version",
			State:          state,
			Reason:         versionReason,
			ProductVersion: version,
			Surface:        "cli",
		},
		{
			Name:    "discovery:assets",
			State:   adapter.CapabilitySupported,
			Surface: "cli",
			Reason:  "只读发现 Skills、optional-skills、Plugins、Hooks、Cron 与 config.yaml 中的 MCP server 名称",
			Actions: []string{"observe"},
		},
		{
			Name:    "hook:runtime",
			State:   adapter.CapabilityUnsupported,
			Surface: "cli",
			Reason:  "当前阶段未注册 Hermes shell hooks；不接收也不阻断 Hermes 事件",
		},
		{
			Name:    "hook:install",
			State:   adapter.CapabilityUnsupported,
			Surface: "cli",
			Reason:  "不会修改 Hermes config.yaml，也未安装 hooks",
		},
	}
}

// integrationState 是 Axivow 自有的 Hermes 集成标记。它是本阶段唯一写入的文件：
// Hermes 自身配置不会被修改。
type integrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	InstalledAt    time.Time `json:"installed_at"`
}

// WriteIntegrationState 写入（或刷新）Axivow 自有状态文件。Task 2 只写标记；
// 后续 hook 安装会替换该行为。
func WriteIntegrationState(path, home string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(integrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "discovery_only",
		InstalledAt:    time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hermes-integration-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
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

// RemoveIntegrationState 只删除 Axivow 自有状态文件，不触碰 Hermes 配置。
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
