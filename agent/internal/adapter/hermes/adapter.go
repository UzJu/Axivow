// Package hermes 是 Hermes Agent 的产品 adapter：版本探测、只读发现、能力与
// 版本门槛、Axivow 自有 shell hook 的安装/卸载、consent 只读探测、同步 hook
// 处理与集成状态闭环。
//
// 修改范围只限 ~/.hermes/config.yaml 中命令含 `--managed-by axivow` 的条目；
// Axivow 绝不写入 Hermes 的 consent 记录，也不读取 auth.json、.env、SOUL.md
// 或 session transcripts。
package hermes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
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

// DetectVersion 优先读取本地安装元数据（git describe、install-stamp.json 等），
// 避免执行会触发网络操作的 `hermes --version`；本地元数据不可用时才在短超时内
// 执行已解析的二进制。二进制缺失、执行失败或输出中没有版本号时返回
// ("", reason)，不猜测版本。
func DetectVersion(home string) (string, string) {
	localVersion, localReason := LocalVersion(home)
	if localVersion != "" {
		return localVersion, ""
	}
	path, reason := ResolveBinary(home)
	if path == "" {
		if localReason != "" {
			return "", localReason + "；" + reason
		}
		return "", reason
	}
	version, execReason := DetectVersionAt(path)
	if version != "" {
		return version, ""
	}
	if localReason != "" && execReason != "" {
		return "", localReason + "；" + execReason
	}
	if execReason != "" {
		return "", execReason
	}
	return "", localReason
}

// DetectVersionAt 探测一个已解析的 Hermes CLI 路径。发现层已经确定实际安装
// 路径时使用它，避免再次按 PATH 解析导致证据与真实安装不一致。
func DetectVersionAt(path string) (string, string) {
	if strings.TrimSpace(path) == "" {
		return "", "未提供 Hermes CLI 路径"
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := execpaths.VersionCommand(ctx, path, runtime.GOOS).CombinedOutput()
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

// ResolveBinary 返回一个用户 home 对应的 Hermes CLI 路径；找不到时返回空路径
// 与原因。发现层用它取得与版本探测一致的安装路径。
func ResolveBinary(home string) (string, string) {
	return resolveHermesBinary(home)
}

// resolveHermesBinary 先查 PATH，再查常见安装位置。以机器服务身份运行（root）
// 时 PATH 缺少用户级 bin 目录，因此仍按用户 home 逐项探测。
func resolveHermesBinary(home string) (string, string) {
	return resolveHermesBinaryForOS(home, runtime.GOOS)
}

// resolveHermesBinaryForOS 是 resolveHermesBinary 的可注入 goos 版本，测试用
// 合成目录覆盖 Windows 安装，不读取宿主机真实安装。
func resolveHermesBinaryForOS(home, goos string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if path, err := exec.LookPath("hermes"); err == nil && path != "" {
		return path, ""
	}
	for _, dir := range execpaths.BinDirs(home, goos) {
		for _, candidate := range execpaths.Candidates(dir, "hermes", goos) {
			if execpaths.IsExecutable(candidate, goos) {
				return candidate, ""
			}
		}
	}
	return "", "未在 PATH 或用户目录中发现 Hermes CLI"
}
