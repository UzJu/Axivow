// Package harness 提供 test/e2e 下 L3 端到端用例的公共辅助。
//
// 这些用例驱动真实 AI 客户端（如 Claude Code）与真实 axivow-agent 二进制，
// 只把模型端点替换成本地 fake，因此在无真实模型调用、无外网的情况下验证
// “客户端 → Hook → Agent → spool/决策”的完整链路。所有辅助函数都使用
// t.TempDir() 或调用方给定的临时目录，不读写开发者真实 home。
package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cmdTimeout 是单个子进程命令的硬上限。真实 Claude Code 完成一次工具回合
// 通常只需数秒，120 秒足以覆盖冷启动与构建，同时避免挂死 CI。
const cmdTimeout = 120 * time.Second

// RepoRoot 从本文件位置向上查找包含 go.mod 的目录，返回仓库根目录。
// 不依赖测试进程的 cwd，保证从任意目录运行 go test 都能定位模块。
func RepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位 harness 源文件")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 向上未找到 go.mod", filepath.Dir(file))
		}
		dir = parent
	}
}

// BuildAgent 在 root 下构建 axivow-agent 到调用方测试的临时目录。
// 返回的路径可直接用作 Hook 命令中的可执行文件。
func BuildAgent(t *testing.T, root string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "axivow-agent")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	stdout, stderr, err := RunCmd(t, root, os.Environ(), "", "go", "build", "-o", bin, "./agent/cmd/axivow-agent")
	if err != nil {
		t.Fatalf("构建 axivow-agent 失败: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	return bin
}

// claudeVersionPattern 匹配 `claude --version` 输出中的语义版本，
// 例如 "2.1.314 (Claude Code)"。
var claudeVersionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// RequireClaude 校验真实 Claude Code 可用且版本不低于门槛，返回其绝对路径。
//
// 缺失或版本过低时使用 t.Skipf 跳过，原因中明确写“矩阵层必须把该 skip 视为
// 失败”，避免把环境缺失误报成通过。Windows 上 Hook 命令依赖 sh/tee 管道，
// 当前未适配，同样跳过并注明。
func RequireClaude(t *testing.T, minMajor, minMinor, minPatch int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上 Claude Code Hook 命令使用 sh/tee 管道且路径语义未适配；矩阵层必须把该 skip 视为失败")
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("PATH 中未找到 claude（L3 端到端需要真实 Claude Code）；矩阵层必须把该 skip 视为失败")
	}
	stdout, stderr, err := RunCmd(t, "", os.Environ(), "", path, "--version")
	if err != nil {
		t.Skipf("执行 claude --version 失败: %v（stdout=%q stderr=%q）；矩阵层必须把该 skip 视为失败", err, stdout, stderr)
	}
	got, ok := parseClaudeVersion(stdout + "\n" + stderr)
	if !ok {
		t.Skipf("无法从 claude --version 输出解析语义版本（stdout=%q stderr=%q）；矩阵层必须把该 skip 视为失败", stdout, stderr)
	}
	want := [3]int{minMajor, minMinor, minPatch}
	if !versionAtLeast(got, want) {
		t.Skipf("Claude Code 版本 %d.%d.%d 低于门槛 %d.%d.%d；矩阵层必须把该 skip 视为失败",
			got[0], got[1], got[2], want[0], want[1], want[2])
	}
	return path
}

// parseClaudeVersion 从版本输出中提取第一个 x.y.z。
func parseClaudeVersion(output string) ([3]int, bool) {
	m := claudeVersionPattern.FindStringSubmatch(output)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		v[i] = n
	}
	return v, true
}

// versionAtLeast 报告 got 是否不低于 want。
func versionAtLeast(got, want [3]int) bool {
	for i := 0; i < 3; i++ {
		if got[i] != want[i] {
			return got[i] > want[i]
		}
	}
	return true
}

// keptEnvNames 是隔离环境里保留的自有变量。其余变量一律丢弃：
// 既避免真实凭据/代理/模型端点泄漏进子进程，也避免当前会话的
// CLAUDECODE/CLAUDE_* 变量改变嵌套 Claude Code 的行为。
var keptEnvNames = map[string]bool{
	"PATH":    true,
	"SHELL":   true,
	"TMPDIR":  true,
	"TZ":      true,
	"LANG":    true,
	"LC_ALL":  true,
	"TERM":    true,
	"USER":    true,
	"LOGNAME": true,
	// Windows 子进程启动必需的最小集合。
	"SYSTEMROOT":  true,
	"SYSTEMDRIVE": true,
	"TEMP":        true,
	"TMP":         true,
	"WINDIR":      true,
	"COMSPEC":     true,
	"PATHEXT":     true,
}

// IsolatedEnv 生成子进程环境：只保留 PATH 等必要变量，覆盖 HOME、
// CLAUDE_CONFIG_DIR 和离线开关，并写入假 API Key。
//
// ANTHROPIC_BASE_URL 固定为不可达占位地址，确保任何用例都不会意外访问
// 真实 API；需要 fake 模型的用例必须用 SetEnv 显式覆盖它。
func IsolatedEnv(t *testing.T, home, cfgDir string) []string {
	t.Helper()
	overrides := map[string]string{
		"HOME":              home,
		"USERPROFILE":       home,
		"CLAUDE_CONFIG_DIR": cfgDir,
		"DISABLE_UPDATES":   "1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"ANTHROPIC_API_KEY":                        "sk-ant-api03-dummy",
		"ANTHROPIC_BASE_URL":                       "http://127.0.0.1:1",
	}
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if _, replaced := overrides[key]; replaced {
			continue
		}
		// 丢弃所有模型端点/凭据变量，以及当前 Claude Code 会话的注入变量。
		if strings.HasPrefix(key, "ANTHROPIC_") || strings.HasPrefix(key, "CLAUDE_") || key == "CLAUDECODE" {
			continue
		}
		if keptEnvNames[key] {
			out = append(out, item)
		}
	}
	for key, value := range overrides {
		out = append(out, key+"="+value)
	}
	return out
}

// SetEnv 返回把 key 覆盖为 value 的新环境切片；已有同名变量会被移除，
// 避免不同平台对重复变量取值不一致。
func SetEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			continue
		}
		out = append(out, item)
	}
	return append(out, prefix+value)
}

// RunCmd 在 dir 下执行命令并返回 stdout/stderr；stdin 为空字符串时子进程
// 读到 EOF，等价于 shell 的 `< /dev/null`。命令超过 cmdTimeout 会被终止并
// 返回带上下文的错误。
func RunCmd(t *testing.T, dir string, env []string, stdin, name string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err = cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out.String(), errOut.String(), fmt.Errorf("命令 %s 超过 %s 未完成: %w", name, cmdTimeout, ctx.Err())
	}
	return out.String(), errOut.String(), err
}

// ShellQuote 用 POSIX 单引号转义一个参数，供 sh -c 脚本拼装使用。
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// WriteFile 写入测试临时文件，失败即让用例失败。
func WriteFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录 %s 失败: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("写入 %s 失败: %v", path, err)
	}
}
