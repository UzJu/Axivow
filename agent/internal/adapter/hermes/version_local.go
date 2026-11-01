package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const gitDescribeTimeout = 3 * time.Second

var (
	pyprojectVersionPattern = regexp.MustCompile(`(?m)^\s*version\s*=\s*"([^"]+)"`)
	pythonVersionPattern    = regexp.MustCompile(`(?m)^__version__\s*=\s*"([^"]+)"`)
	eggInfoVersionPattern   = regexp.MustCompile(`(?m)^Version:\s*(\S+)`)
)

// LocalVersion 读取一个用户 home 下 Hermes 安装 checkout 的本地版本。它不执行
// `hermes --version`（该命令可能触发 git ls-remote 等网络操作）。
func LocalVersion(home string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return LocalVersionAt(filepath.Join(HermesHome(home), "hermes-agent"))
}

// LocalVersionAt 按可靠性顺序读取本地版本：git describe（安装 checkout 的精确
// 标签）、install-stamp.json（打包时写入的权威版本）、version_info、
// pyproject.toml 与 Python 元数据。全程不联网。
func LocalVersionAt(repoDir string) (string, string) {
	if !dirExists(repoDir) {
		return "", "未发现 Hermes 安装目录 " + repoDir
	}
	var reasons []string
	if version, reason := gitDescribeVersion(repoDir); version != "" {
		return version, ""
	} else if reason != "" {
		reasons = append(reasons, reason)
	}
	if version := versionFromInfoFile(repoDir); version != "" {
		return version, ""
	}
	if version := versionFromPyproject(filepath.Join(repoDir, "pyproject.toml")); version != "" {
		return version, ""
	}
	if version := versionFromPythonModule(repoDir); version != "" {
		return version, ""
	}
	if version := versionFromEggInfo(repoDir); version != "" {
		return version, ""
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "Hermes 本地安装没有可用的版本元数据")
	}
	return "", strings.Join(reasons, "；")
}

// gitDescribeVersion 在本地 checkout 上运行 `git describe --tags --always`。
// 该命令只读本地对象库，不访问远端；超时 3 秒。
func gitDescribeVersion(repoDir string) (string, string) {
	gitPath := findGit()
	if gitPath == "" {
		return "", "未找到 git 可执行文件"
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitDescribeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, gitPath, "-C", repoDir, "describe", "--tags", "--always").Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", "本地 git describe 超时"
		}
		return "", "本地 git describe 失败"
	}
	return versionFromText(string(out), "git describe")
}

// findGit 先按 PATH 查找；守护进程 PATH 可能很短，再查常见系统位置。
func findGit() string {
	if path, err := exec.LookPath("git"); err == nil && path != "" {
		return path
	}
	for _, candidate := range []string{"/usr/bin/git", "/opt/homebrew/bin/git", "/usr/local/bin/git"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// versionFromInfoFile 读取安装自带的版本元数据。install-stamp.json 是 Hermes
// 打包/安装时写入的权威版本（hermes_cli.version_info 同样优先使用它，避免为取
// 版本执行会联网的命令）。version_info / VERSION 是兼容回退。
func versionFromInfoFile(repoDir string) string {
	if version := versionFromInstallStamp(filepath.Join(repoDir, "install-stamp.json")); version != "" {
		return version
	}
	for _, name := range []string{"version_info", "version_info.txt", "VERSION"} {
		data, err := os.ReadFile(filepath.Join(repoDir, name))
		if err != nil {
			continue
		}
		if version, _ := versionFromText(string(data), name); version != "" {
			return version
		}
	}
	return ""
}

// versionFromInstallStamp 解析 install-stamp.json 的 baseVersion/displayVersion。
func versionFromInstallStamp(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var stamp struct {
		BaseVersion    string `json:"baseVersion"`
		DisplayVersion string `json:"displayVersion"`
	}
	if json.Unmarshal(data, &stamp) != nil {
		return ""
	}
	for _, candidate := range []string{stamp.BaseVersion, stamp.DisplayVersion} {
		if version, _ := versionFromText(candidate, "install-stamp.json"); version != "" {
			return version
		}
	}
	return ""
}

// versionFromPyproject 读取 [project] / [tool.poetry] 的第一个 version 键。
func versionFromPyproject(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	match := pyprojectVersionPattern.FindSubmatch(data)
	if match == nil {
		return ""
	}
	version, _ := versionFromText(string(match[1]), "pyproject.toml")
	return version
}

// versionFromPythonModule 读取 hermes_cli/__init__.py 中的 __version__。
func versionFromPythonModule(repoDir string) string {
	data, err := os.ReadFile(filepath.Join(repoDir, "hermes_cli", "__init__.py"))
	if err != nil {
		return ""
	}
	match := pythonVersionPattern.FindSubmatch(data)
	if match == nil {
		return ""
	}
	version, _ := versionFromText(string(match[1]), "hermes_cli/__init__.py")
	return version
}

// versionFromEggInfo 读取本地 editable/安装生成的 egg-info 版本。
func versionFromEggInfo(repoDir string) string {
	data, err := os.ReadFile(filepath.Join(repoDir, "hermes_agent.egg-info", "PKG-INFO"))
	if err != nil {
		return ""
	}
	match := eggInfoVersionPattern.FindSubmatch(data)
	if match == nil {
		return ""
	}
	version, _ := versionFromText(string(match[1]), "PKG-INFO")
	return version
}

// versionFromText 提取文本中的第一个语义版本；没有时返回来源相关原因。
func versionFromText(text, source string) (string, string) {
	if match := versionPattern.FindString(strings.TrimSpace(text)); match != "" {
		return match, ""
	}
	return "", source + " 输出中没有版本号"
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
