// Cline CLI 运行表面的 Hook 接入。
//
// 真实客户端验证（2026-12-11，Linux arm64，Cline CLI 3.0.76）：CLI 从
// $HOME/.cline/hooks 读取无扩展名脚本（Windows 为 <Event>.ps1），按事件名
// TaskStart/TaskResume/TaskCancel/TaskComplete/TaskError/PreToolUse/
// PostToolUse/UserPromptSubmit/SessionShutdown 发现脚本，stdin 为 hookName 为
// snake_case（agent_start 等）的 JSON 信封，与扩展契约共用脚本内容；
// --hooks-dir 只是“额外”目录，CLI 始终加载默认目录 ~/.cline/hooks。
//
// 实测会执行的 CLI 事件：TaskStart、UserPromptSubmit、PreToolUse、PostToolUse、
// TaskComplete、SessionShutdown。TaskCancel 会被发现（telemetry
// hooks.discovery 计数 1），但三条真实取消路径（SIGINT、--timeout、TUI Escape）
// 都只产生 agent_abort 日志/遥测，不执行 TaskCancel 脚本，属客户端派发缺口。
//
// 因此 CLI 表面必须安装到 ~/.cline/hooks；写入扩展所用的 Documents 目录
// 不会被执行。能力只在版本 ≥ CliMinHooksVersion 且脚本校验通过时声明。
package cline

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"time"
)

const (
	// CliMinHooksVersion 是真实验证过文件式 hook 派发的最小 CLI 版本。
	// 更低版本没有证据，安装与能力都必须保持 pending/unknown。
	CliMinHooksVersion = "3.0.76"
	// surfaceCLI 是 Cline CLI 运行表面标识。
	surfaceCLI = "cli"

	cliVersionTimeout = 3 * time.Second
	cliVersionMaxLen  = 64
)

var cliVersionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// cliVersionCommand builds the version probe command. npm 在 Windows 上把 CLI
// 安装为 .cmd/.bat shim，CreateProcess 不能直接执行，必须经过 cmd.exe。
func cliVersionCommand(path string) *exec.Cmd {
	if goruntime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".cmd", ".bat":
			return exec.Command("cmd.exe", "/c", path, "--version")
		}
	}
	return exec.Command(path, "--version")
}

// CliHooksDir 返回 Cline CLI 的全局 Hook 目录 ~/.cline/hooks。
func CliHooksDir(home string) string {
	return filepath.Join(Home(home), "hooks")
}

// VersionAtLeast 报告语义版本 v 是否不低于 min；无法解析时返回 false。
func VersionAtLeast(v, min string) bool { return versionAtLeast(v, min) }

// DetectCliVersion 执行 `cline --version` 探测 CLI 版本。未安装或输出无法
// 解析时返回空版本与原因，由调用方决定跳过安装并如实上报。
func DetectCliVersion() (string, string) {
	path, err := exec.LookPath("cline")
	if err != nil || path == "" {
		return "", "Cline CLI 未安装或不在 PATH（未发现运行表面）"
	}
	cmd := cliVersionCommand(path)
	cmd.Env = append(cmd.Environ(), "CLINE_NO_UPDATE_CHECK=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", "无法执行 Cline CLI：" + err.Error()
	}
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(cliVersionTimeout):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
		return "", "Cline CLI 版本探测超时"
	case err := <-done:
		if err != nil {
			return "", "Cline CLI --version 返回错误：" + err.Error()
		}
	}
	text := strings.TrimSpace(out.String())
	if len(text) > cliVersionMaxLen {
		text = text[:cliVersionMaxLen]
	}
	match := cliVersionPattern.FindString(text)
	if match == "" {
		return "", "Cline CLI --version 输出无法解析"
	}
	return match, ""
}
