// Cursor hooks.json 的完整性、仓库可见性、项目根解析与版本门槛。
//
// 与 hooksfile.go 的安装/卸载逻辑分开维护：本文件只做只读判定，不写任何文件。
package cursor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// VerifyHooks 状态。
const (
	VerifyOK       = "ok"
	VerifyMissing  = "missing"
	VerifyModified = "modified"
	VerifyForeign  = "foreign"
)

// 仓库跟踪状态。git 不可用或无法判定时记 unknown。
const (
	GitTrackedYes     = "tracked"
	GitTrackedNo      = "untracked"
	GitTrackedUnknown = "unknown"
)

// VerifyHooks 区分 ok/missing/modified/foreign。expectedHash 由
// ExpectedHooksHash 生成。判定精度：
//   - 文件无法解析或 version 不是 1：foreign（无法证明是本安装器写的）；
//   - 没有任何 Axivow 条目：foreign；
//   - 同一事件出现多个自有条目：modified（安装器保证每事件恰好一条）；
//   - 期望哈希不一致：modified。
func VerifyHooks(path, expectedHash string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return VerifyMissing, nil
	}
	if err != nil {
		return "", err
	}
	_, hooks, err := parseHooksDocument(data)
	if err != nil {
		return VerifyForeign, nil
	}
	actual := map[string]hookEntry{}
	counts := map[string]int{}
	for event, entries := range hooks {
		for _, raw := range entries {
			entry, ok := parseHookEntry(raw)
			if !ok || !isAxivowHookEntry(entry) {
				continue
			}
			counts[event]++
			if counts[event] == 1 {
				actual[event] = entry
			}
		}
	}
	if len(actual) == 0 {
		return VerifyForeign, nil
	}
	for _, count := range counts {
		if count > 1 {
			return VerifyModified, nil
		}
	}
	if expectedHash == "" || hashHookEntries(actual) != expectedHash {
		return VerifyModified, nil
	}
	return VerifyOK, nil
}

// ExpectedHooksHash 是安装时写入状态文件的期望命令摘要。命令不含目标文件路径，
// 所以用户级与项目级文件共用同一个哈希。
func ExpectedHooksHash(exePath, configPath string, opts HookOptions) string {
	timeout := opts.TimeoutSeconds
	if timeout <= 0 {
		timeout = defaultHookTimeout
	}
	entries := make(map[string]hookEntry, len(managedHookEvents))
	for _, event := range managedHookEvents {
		entries[event] = hookEntry{
			Command:    hookCommand(exePath, configPath, event),
			Timeout:    timeout,
			FailClosed: opts.FailClosed,
		}
	}
	return hashHookEntries(entries)
}

// ResolveProjectRoots 去重、只保留存在的目录，并跳过 Axivow 状态目录。
func ResolveProjectRoots(configured []string) []string {
	out := make([]string, 0, len(configured))
	seen := make(map[string]bool, len(configured))
	for _, raw := range configured {
		root := filepath.Clean(strings.TrimSpace(raw))
		if strings.TrimSpace(raw) == "" || seen[root] {
			continue
		}
		seen[root] = true
		if ProjectRootProblem(root) != "" {
			continue
		}
		out = append(out, root)
	}
	return out
}

// ProjectRootProblem 返回根不可安装的原因；空串表示可用。
func ProjectRootProblem(root string) string {
	if root == "" || root == "." {
		return "目录为空"
	}
	if filepath.Base(root) == ".axivow" {
		return "Axivow 状态目录不安装项目级 hooks"
	}
	info, err := os.Stat(root)
	if err != nil {
		return "目录不存在或不可访问"
	}
	if !info.IsDir() {
		return "不是目录"
	}
	return ""
}

// SkippedRoots 为配置中不可用的根生成状态记录（去重，保留首次出现的顺序）；
// SkippedRoot 结构定义见 adapter.go。
func SkippedRoots(configured []string) []SkippedRoot {
	var out []SkippedRoot
	seen := make(map[string]bool, len(configured))
	for _, raw := range configured {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		root := filepath.Clean(trimmed)
		if seen[root] {
			continue
		}
		seen[root] = true
		if reason := ProjectRootProblem(root); reason != "" {
			out = append(out, SkippedRoot{Root: root, Reason: reason})
		}
	}
	return out
}

// GitTracked 判定项目 hooks.json 是否已被 git 跟踪。git 不可用或不在仓库内
// 时返回 unknown；不修改 .gitignore。
func GitTracked(root string) string {
	return gitTrackedRun(root)
}

// gitTrackedRun 是 GitTracked 的可注入实现，测试使用它避免依赖真实仓库。
var gitTrackedRun = runGitTracked

// gitTrackedTimeout 限制仓库探测时间，异常仓库（网络文件系统、超大索引）
// 不得拖住安装流程。
var gitTrackedTimeout = 3 * time.Second

func runGitTracked(root string) string {
	if strings.TrimSpace(root) == "" {
		return GitTrackedUnknown
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTrackedTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "--error-unmatch", ".cursor/hooks.json")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err == nil {
		return GitTrackedYes
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() == 1 {
			return GitTrackedNo
		}
	}
	return GitTrackedUnknown
}

// VersionAtLeast 比较 x.y[.z] 形式的产品版本。无法解析、或与门槛相等的
// 预发布版本都视为不满足。
func VersionAtLeast(version, min string) bool {
	v, vPre, ok := parseVersionNumbers(version)
	if !ok {
		return false
	}
	m, _, ok := parseVersionNumbers(min)
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		if v[i] != m[i] {
			return v[i] > m[i]
		}
	}
	return !vPre
}

func parseVersionNumbers(version string) ([3]int, bool, bool) {
	var out [3]int
	version = strings.TrimSpace(version)
	if version == "" {
		return out, false, false
	}
	core := version
	prerelease := false
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		prerelease = strings.ContainsAny(core[i:i+1], "-")
		core = core[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false, false
		}
		out[i] = n
	}
	return out, prerelease, true
}

// hashHookEntries 对 event + 规范化条目做 SHA-256，事件按字典序排列，因此
// 字段顺序、空白和文件位置都不影响结果。
func hashHookEntries(entries map[string]hookEntry) string {
	events := make([]string, 0, len(entries))
	for event := range entries {
		events = append(events, event)
	}
	sort.Strings(events)
	hash := sha256.New()
	for _, event := range events {
		entry := entries[event]
		encoded, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		hash.Write([]byte(event))
		hash.Write([]byte{0})
		hash.Write(encoded)
		hash.Write([]byte{'\n'})
	}
	return hex.EncodeToString(hash.Sum(nil))
}
