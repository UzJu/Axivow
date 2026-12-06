package userconfig_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/userconfig"
)

func machineConfig(home string) config.Config {
	return config.Config{
		Backend: config.BackendConfig{
			Endpoint: "https://control.example.com",
			GRPCAddr: "control.example.com:9444",
		},
		State: config.StateConfig{
			IdentityDir:     filepath.Join(home, ".axivow", "machine-identity"),
			PolicyCacheFile: filepath.Join(home, ".axivow", "machine-policy-cache.json"),
			EventSpoolFile:  filepath.Join(home, ".axivow", "machine-events.jsonl"),
		},
	}
}

func TestEnsureCreatesMinimalUserConfig(t *testing.T) {
	home := t.TempDir()
	path, created, err := userconfig.Ensure(machineConfig(home), home)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !created {
		t.Fatalf("首次生成应返回 created=true")
	}
	if want := filepath.Join(home, ".axivow", userconfig.FileName); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("权限 = %o, want 600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	text := string(data)
	for _, needle := range []string{
		"endpoint: https://control.example.com",
		"grpc_addr: control.example.com:9444",
		filepath.Join(home, ".axivow", "identity"),
		filepath.Join(home, ".axivow", "machine-policy-cache.json"),
		filepath.Join(home, ".axivow", "events.jsonl"),
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("配置缺少 %q:\n%s", needle, text)
		}
	}
	// 不复制机器凭证或安装密钥。
	for _, forbidden := range []string{"device_token", "install_key", "password"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("用户配置不应包含 %q:\n%s", forbidden, text)
		}
	}
	// 生成的文件必须能被严格解析。
	if _, err := config.Load(path); err != nil {
		t.Fatalf("config.Load 生成配置失败: %v", err)
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	home := t.TempDir()
	cfg := machineConfig(home)
	if _, _, err := userconfig.Ensure(cfg, home); err != nil {
		t.Fatalf("首次 Ensure: %v", err)
	}
	path, created, err := userconfig.Ensure(cfg, home)
	if err != nil {
		t.Fatalf("二次 Ensure: %v", err)
	}
	if created {
		t.Fatalf("已存在时 created 应为 false")
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 0 {
		t.Fatalf("内容未变化时不应产生备份: %v", backups)
	}
}

func TestEnsurePreservesUserSectionsAndUpdatesAddresses(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"# 用户自己维护的配置",
		"backend:",
		"  endpoint: \"https://old.example.com\"",
		"  grpc_addr: \"old.example.com:9444\"",
		"integrations:",
		"  claudecode:",
		"    decision_budget_ms: 900 # 保留注释与自定义值",
		"state:",
		"  policy_cache_file: \"" + filepath.Join(home, ".axivow", "machine-policy-cache.json") + "\"",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	_, created, err := userconfig.Ensure(machineConfig(home), home)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if created {
		t.Fatalf("已有文件时 created 应为 false")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, needle := range []string{
		"# 用户自己维护的配置",
		"decision_budget_ms: 900 # 保留注释与自定义值",
		"endpoint: \"https://control.example.com\"",
		"grpc_addr: \"control.example.com:9444\"",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("更新后缺少 %q:\n%s", needle, text)
		}
	}
	if strings.Contains(text, "old.example.com") {
		t.Fatalf("旧地址未替换:\n%s", text)
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 1 {
		t.Fatalf("地址变化时应保留一个备份, got %v", backups)
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(backup), "old.example.com") {
		t.Fatalf("备份应包含原内容:\n%s", backup)
	}
}

func TestEnsureRejectsEmptyPolicyCache(t *testing.T) {
	home := t.TempDir()
	cfg := machineConfig(home)
	cfg.State.PolicyCacheFile = ""
	if _, _, err := userconfig.Ensure(cfg, home); err == nil {
		t.Fatalf("缺少 state.policy_cache_file 时应报错")
	}
}

func TestEnsureRejectsEmptyHome(t *testing.T) {
	if _, _, err := userconfig.Ensure(config.Config{}, ""); err == nil {
		t.Fatalf("空 home 应报错")
	}
}
