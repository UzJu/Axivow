package userconfig_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/userconfig"
)

// testHome 返回可用于 Ensure 的临时用户 home。Windows 上 hosted runner 创建
// 的临时目录可能归 Administrators 组所有，生产代码会回退到目录名解析账户；
// 用当前账户名作为最后一级目录，模拟真实 profile 目录。
func testHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if runtime.GOOS != "windows" {
		return home
	}
	name := os.Getenv("USERNAME")
	if name == "" {
		return home
	}
	home = filepath.Join(home, name)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatalf("创建测试 home: %v", err)
	}
	return home
}

func machineConfig(home string) config.Config {
	return config.Config{
		Backend: config.BackendConfig{
			Endpoint: "https://control.example.com",
			GRPCAddr: "control.example.com:9444",
		},
		State: config.StateConfig{
			IdentityDir:             filepath.Join(home, ".axivow", "machine-identity"),
			PolicyCacheFile:         filepath.Join(home, ".axivow", "machine-policy-cache.json"),
			EventSpoolFile:          filepath.Join(home, ".axivow", "machine-events.jsonl"),
			SessionRecordTTLHours:   48,
			SessionRecordMaxPerUser: 4096,
		},
	}
}

func TestEnsureCreatesMinimalUserConfig(t *testing.T) {
	home := testHome(t)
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
		"session_record_ttl_hours: 48",
		"session_record_max_per_user: 4096",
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
	// 生成的文件必须能被严格解析，且保留参数可回读。
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load 生成配置失败: %v", err)
	}
	if loaded.State.SessionRecordTTLHours != 48 || loaded.State.SessionRecordMaxPerUser != 4096 {
		t.Fatalf("回读会话记录参数 = %d/%d, want 48/4096",
			loaded.State.SessionRecordTTLHours, loaded.State.SessionRecordMaxPerUser)
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	home := testHome(t)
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
	home := testHome(t)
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

func TestEnsureInsertsMissingSessionRecordLimits(t *testing.T) {
	home := testHome(t)
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"# 用户自己维护的配置",
		"top_unknown: keep # 未知顶层键",
		"backend:",
		"  endpoint: https://control.example.com",
		"  grpc_addr: control.example.com:9444",
		"state:",
		"  # state 注释保留",
		"  policy_cache_file: \"" + filepath.Join(home, ".axivow", "machine-policy-cache.json") + "\"",
		"  custom_state: true",
		"integrations:",
		"  claudecode:",
		"    decision_budget_ms: 900 # 保留注释与自定义值",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := userconfig.Ensure(machineConfig(home), home); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, needle := range []string{
		"# 用户自己维护的配置",
		"top_unknown: keep # 未知顶层键",
		"  # state 注释保留",
		"  custom_state: true",
		"decision_budget_ms: 900 # 保留注释与自定义值",
		"  session_record_ttl_hours: 48",
		"  session_record_max_per_user: 4096",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("更新后缺少 %q:\n%s", needle, text)
		}
	}
	stateAt := strings.Index(text, "state:")
	ttlAt := strings.Index(text, "  session_record_ttl_hours: 48")
	maxAt := strings.Index(text, "  session_record_max_per_user: 4096")
	customAt := strings.Index(text, "  custom_state: true")
	if stateAt < 0 || ttlAt < stateAt || maxAt < ttlAt || customAt < maxAt {
		t.Fatalf("缺少字段应插在 state: 段已有行之前:\n%s", text)
	}
}

func TestEnsureUpdatesAndKeepsSessionRecordLimits(t *testing.T) {
	home := testHome(t)
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	keptLine := "  session_record_max_per_user: '4096'  # 语义相同保留"
	original := strings.Join([]string{
		"state:",
		"  session_record_ttl_hours: 12 # 旧值",
		keptLine,
		"  policy_cache_file: \"" + filepath.Join(home, ".axivow", "machine-policy-cache.json") + "\"",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := userconfig.Ensure(machineConfig(home), home); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "  session_record_ttl_hours: 48") {
		t.Fatalf("过期值未替换:\n%s", text)
	}
	if strings.Contains(text, "session_record_ttl_hours: 12") {
		t.Fatalf("旧值残留:\n%s", text)
	}
	// 语义值相同：保留原行的引号与行尾注释，且不重复插入。
	if strings.Count(text, "session_record_max_per_user") != 1 || !strings.Contains(text, keptLine) {
		t.Fatalf("语义相同的行不应改写:\n%s", text)
	}
}

func TestEnsureAppendsStateSection(t *testing.T) {
	home := testHome(t)
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"# 用户配置，没有 state 段",
		"backend:",
		"  endpoint: https://control.example.com",
		"  grpc_addr: control.example.com:9444",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := userconfig.Ensure(machineConfig(home), home); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# 用户配置，没有 state 段") {
		t.Fatalf("用户注释丢失:\n%s", text)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("追加后不是合法 YAML: %v\n%s", err, text)
	}
	state, ok := parsed["state"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 state 段:\n%s", text)
	}
	if state["session_record_ttl_hours"] != 48 || state["session_record_max_per_user"] != 4096 {
		t.Fatalf("追加的 state 段 = %v", state)
	}
}

func TestEnsureLeavesAmbiguousStateSectionUntouched(t *testing.T) {
	home := testHome(t)
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"state:",
		"  session_record_ttl_hours: 1",
		"state:",
		"  session_record_max_per_user: 64",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := userconfig.Ensure(machineConfig(home), home); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("异常结构应保持原样:\n%s", data)
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 0 {
		t.Fatalf("未变内容不应产生备份: %v", backups)
	}
}

func TestEnsureSessionRecordUpdateIsIdempotent(t *testing.T) {
	home := testHome(t)
	path := filepath.Join(home, ".axivow", userconfig.FileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"# 用户配置",
		"state:",
		"  # 注释",
		"  session_record_ttl_hours: 12",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := machineConfig(home)
	if _, _, err := userconfig.Ensure(cfg, home); err != nil {
		t.Fatalf("首次 Ensure: %v", err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := userconfig.Ensure(cfg, home); err != nil {
		t.Fatalf("二次 Ensure: %v", err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("重复 Ensure 内容变化:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	backups, _ := filepath.Glob(path + ".axivow.*.bak")
	if len(backups) != 1 {
		t.Fatalf("仅首次变化应产生一个备份, got %v", backups)
	}
}

func TestEnsureFallsBackToDefaultSessionRecordLimits(t *testing.T) {
	home := testHome(t)
	cfg := machineConfig(home)
	cfg.State.SessionRecordTTLHours = 0
	cfg.State.SessionRecordMaxPerUser = 0
	path, _, err := userconfig.Ensure(cfg, home)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, needle := range []string{
		"session_record_ttl_hours: 24",
		"session_record_max_per_user: 1024",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("缺少默认值 %q:\n%s", needle, text)
		}
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("config.Load 生成配置失败: %v", err)
	}
}

func TestEnsureRejectsEmptyPolicyCache(t *testing.T) {
	home := testHome(t)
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
