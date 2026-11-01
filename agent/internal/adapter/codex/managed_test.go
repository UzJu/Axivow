package codex

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePolicyFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeCodexConfig(t *testing.T, home, body string) {
	t.Helper()
	dir := CodexHome(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writePolicyFile(t, dir, "config.toml", body)
}

func requireHooksDisabled(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("应返回 HooksDisabledError")
	}
	var disabled *HooksDisabledError
	if !errors.As(err, &disabled) {
		t.Fatalf("错误类型 = %T (%v)，期望 *HooksDisabledError", err, err)
	}
	if disabled.Reason == "" {
		t.Fatal("HooksDisabledError 应说明原因")
	}
}

func TestHooksAllowedUserConfig(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		blocked bool
	}{
		{"缺失配置视为允许", "", false},
		{"hooks 启用", "[features]\nhooks = true\n", false},
		{"hooks 禁用", "[features]\nhooks = false\n", true},
		{"其他段不影响", "[mcp_servers.x]\nhooks = false\n", false},
		{"注释忽略", "[features]\n# hooks = false\nhooks = true\n", false},
		{"允许复杂 TOML", "[features]\nhooks = true\n[projects.\"/tmp/a\"]\nargs = [\n  \"a\",\n  \"b\",\n]\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.body != "" {
				writeCodexConfig(t, home, tc.body)
			}
			err := hooksAllowedWithPaths(home, nil)
			if tc.blocked {
				requireHooksDisabled(t, err)
				return
			}
			if err != nil {
				t.Fatalf("hooksAllowed = %v，期望 nil", err)
			}
		})
	}
}

func TestHooksAllowedRequirements(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		blocked bool
	}{
		{"空文件", "", false},
		{"显式允许", "allow_managed_hooks_only = false\n[features]\nhooks = true\n", false},
		{"仅托管 hooks", "allow_managed_hooks_only = true\n", true},
		{"托管禁用 features", "[features]\nhooks = false\n", true},
		{"注释不生效", "# allow_managed_hooks_only = true\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := writePolicyFile(t, t.TempDir(), "requirements.toml", tc.body)
			err := hooksAllowedWithPaths(home, []string{path})
			if tc.blocked {
				requireHooksDisabled(t, err)
				return
			}
			if err != nil {
				t.Fatalf("hooksAllowed = %v，期望 nil", err)
			}
		})
	}
}

func TestHooksAllowedSkipsMissingRequirementsInOrder(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.toml")
	blocked := writePolicyFile(t, dir, "managed_config.toml", "allow_managed_hooks_only = true\n")
	requireHooksDisabled(t, hooksAllowedWithPaths(home, []string{missing, blocked}))
}

func TestRequirementsParseFailureFailsClosed(t *testing.T) {
	home := t.TempDir()
	cases := map[string]string{
		"无法解析的行":       "this is not toml\n",
		"非布尔 allow 值":  "allow_managed_hooks_only = maybe\n",
		"非布尔 features": "[features]\nhooks = \"false\"\n",
		"未闭合段头":        "[features\nhooks = false\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writePolicyFile(t, t.TempDir(), "requirements.toml", body)
			err := hooksAllowedWithPaths(home, []string{path})
			if err == nil {
				t.Fatal("解析失败应返回错误")
			}
			var disabled *HooksDisabledError
			if errors.As(err, &disabled) {
				t.Fatalf("解析失败不是明确的禁用结论: %v", err)
			}
			if !strings.Contains(err.Error(), "托管策略") {
				t.Fatalf("错误应说明托管策略来源: %v", err)
			}
		})
	}
}

func TestRequirementsUnreadableFailsClosed(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	// 目录冒充文件：读取必然失败，用于验证失败关闭。
	path := filepath.Join(dir, "requirements.toml")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := hooksAllowedWithPaths(home, []string{path}); err == nil {
		t.Fatal("不可读的托管策略应返回错误")
	}
}
