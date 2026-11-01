package hermes

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	testExePath    = "/opt/axivow/axivow-agent"
	testConfigPath = "/etc/axivow/agent.yaml"

	// 伪密钥只用于验证安装器逐字节保留配置值；任何断言失败信息都不得包含它。
	fixtureSecret = "sk-fixture"

	userConfigFixture = `# Hermes 用户配置（测试夹具）
custom_providers:
  local:
    api_key: sk-fixture
    base_url: "http://127.0.0.1:1234"
hooks:
  outbound:
    enabled: false
    url: "https://example.invalid/hook"
  pre_tool_call:
    # 用户自己的工具前钩子
    - command: "/usr/local/bin/user-hook pre"
      timeout: 5
      matcher: "terminal"
  on_session_start:
    - command: "/usr/local/bin/user-hook session"
hooks_auto_accept: false
unknown_top_level:
  nested: [1, 2, 3]
`
)

func writeHermesConfig(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("写入夹具配置失败: %v", err)
	}
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件失败: %v", err)
	}
	return data
}

func parseYAMLNode(t *testing.T, data []byte) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("解析 YAML 失败: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		t.Fatal("夹具根节点不是 mapping")
	}
	return &doc
}

func configHooks(t *testing.T, path string) (*yaml.Node, *yaml.Node) {
	t.Helper()
	doc := parseYAMLNode(t, readFile(t, path))
	root := doc.Content[0]
	hooks := mappingValue(root, hooksKey)
	if hooks == nil || hooks.Kind != yaml.MappingNode {
		t.Fatal("配置缺少 hooks mapping")
	}
	return root, hooks
}

func entriesMatching(seq *yaml.Node, managed bool) []*yaml.Node {
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil
	}
	var out []*yaml.Node
	for _, item := range seq.Content {
		if isManagedHookEntry(item) == managed {
			out = append(out, item)
		}
	}
	return out
}

func requireSingleManagedEntry(t *testing.T, hooks *yaml.Node, event string) *yaml.Node {
	t.Helper()
	managed := entriesMatching(mappingValue(hooks, event), true)
	if len(managed) != 1 {
		t.Fatalf("hooks.%s 自有条目数量 = %d，期望 1", event, len(managed))
	}
	return managed[0]
}

func backupsOf(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".axivow.*.bak")
	if err != nil {
		t.Fatalf("查找备份失败: %v", err)
	}
	return matches
}

func requireSecretSurvives(t *testing.T, data []byte) {
	t.Helper()
	// 失败信息只描述结果，绝不打印配置内容。
	if !strings.Contains(string(data), fixtureSecret) {
		t.Fatal("安装/卸载后伪密钥未被逐字节保留")
	}
}

func TestInstallPreservesUserHooksAndOutbound(t *testing.T) {
	path := writeHermesConfig(t, userConfigFixture, 0o600)
	original := parseYAMLNode(t, []byte(userConfigFixture))
	originalHooks := mappingValue(original.Content[0], hooksKey)

	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	data := readFile(t, path)
	root, hooks := configHooks(t, path)

	if got, want := mappingValue(root, "unknown_top_level"), mappingValue(original.Content[0], "unknown_top_level"); !nodesEqual(got, want) {
		t.Fatal("未知顶层键被修改")
	}
	if got, want := mappingValue(root, "hooks_auto_accept"), mappingValue(original.Content[0], "hooks_auto_accept"); !nodesEqual(got, want) {
		t.Fatal("hooks_auto_accept 被修改")
	}
	if got, want := mappingValue(hooks, "outbound"), mappingValue(originalHooks, "outbound"); !nodesEqual(got, want) {
		t.Fatal("hooks.outbound 被修改")
	}

	preUser := entriesMatching(mappingValue(hooks, "pre_tool_call"), false)
	if len(preUser) != 1 || !nodesEqual(preUser[0], entriesMatching(mappingValue(originalHooks, "pre_tool_call"), false)[0]) {
		t.Fatal("用户 pre_tool_call 条目被修改")
	}
	sessionUser := entriesMatching(mappingValue(hooks, "on_session_start"), false)
	if len(sessionUser) != 1 || !nodesEqual(sessionUser[0], entriesMatching(mappingValue(originalHooks, "on_session_start"), false)[0]) {
		t.Fatal("用户 on_session_start 条目被修改")
	}

	for _, event := range managedEvents {
		entry := requireSingleManagedEntry(t, hooks, event)
		command := mappingValue(entry, commandKey)
		if command == nil || !strings.Contains(command.Value, ManagedHookMarker) {
			t.Fatalf("hooks.%s 缺少归属 marker", event)
		}
		if want := ManagedCommand(event, testExePath, testConfigPath); command.Value != want {
			t.Fatalf("hooks.%s 命令经过 YAML 编码后未逐字符保留", event)
		}
		if timeout := mappingValue(entry, timeoutKey); timeout == nil || timeout.Value != "10" {
			t.Fatalf("hooks.%s timeout 未写入 10", event)
		}
		if failClosed := mappingValue(entry, failClosedField); failClosed != nil {
			t.Fatalf("fail_closed=false 时 hooks.%s 不应写 fail_closed", event)
		}
	}

	if !strings.Contains(string(data), "# Hermes 用户配置（测试夹具）") {
		t.Fatal("顶层注释未被保留")
	}
	if !strings.Contains(string(data), "# 用户自己的工具前钩子") {
		t.Fatal("用户 hook 注释未被保留")
	}

	wantOrder := []string{"outbound", "pre_tool_call", "on_session_start",
		"post_tool_call", "pre_llm_call", "post_llm_call", "on_session_end",
		"on_session_finalize", "on_session_reset", "subagent_start", "subagent_stop", "pre_verify"}
	if got := keys(hooks); strings.Join(got, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("hooks 键顺序 = %v", got)
	}
}

func TestInstallPreservesSecretValues(t *testing.T) {
	path := writeHermesConfig(t, userConfigFixture, 0o600)
	requireSecretSurvives(t, readFile(t, path))

	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		// 只报告错误类型，避免把配置内容带进测试输出。
		t.Fatalf("InstallHooks 失败: %T", err)
	}
	requireSecretSurvives(t, readFile(t, path))

	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks 失败: %T", err)
	}
	requireSecretSurvives(t, readFile(t, path))
}

func TestInstallIdempotent(t *testing.T) {
	path := writeHermesConfig(t, userConfigFixture, 0o600)
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	first := readFile(t, path)
	firstBackups := len(backupsOf(t, path))

	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("再次 InstallHooks: %v", err)
	}
	if got := readFile(t, path); string(got) != string(first) {
		t.Fatal("重复安装改变了配置文件内容")
	}
	if got := len(backupsOf(t, path)); got != firstBackups {
		t.Fatalf("重复安装新增了备份: %d → %d", firstBackups, got)
	}
	_, hooks := configHooks(t, path)
	for _, event := range managedEvents {
		requireSingleManagedEntry(t, hooks, event)
	}
}

func TestInstallFailClosedOnlyOnPreToolCall(t *testing.T) {
	path := writeHermesConfig(t, "hooks: {}\n", 0o600)
	// TimeoutSeconds=0 时应使用默认 10。
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{FailClosed: true}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	_, hooks := configHooks(t, path)
	for _, event := range managedEvents {
		entry := requireSingleManagedEntry(t, hooks, event)
		if timeout := mappingValue(entry, timeoutKey).Value; timeout != "10" {
			t.Fatalf("hooks.%s timeout = %s，期望默认 10", event, timeout)
		}
		failClosed := mappingValue(entry, failClosedField)
		if event == eventPreToolCall {
			if failClosed == nil || failClosed.Value != "true" {
				t.Fatal("pre_tool_call 应写入 fail_closed: true")
			}
			continue
		}
		if failClosed != nil {
			t.Fatalf("hooks.%s 不应写 fail_closed", event)
		}
	}
}

func TestUpgradeReplacesManagedCommand(t *testing.T) {
	path := writeHermesConfig(t, userConfigFixture, 0o600)
	if err := InstallHooks(path, "/opt/axivow-v1/axivow-agent", testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("首次 InstallHooks: %v", err)
	}
	if err := InstallHooks(path, "/opt/axivow-v2/axivow-agent", testConfigPath, HookOptions{TimeoutSeconds: 20}); err != nil {
		t.Fatalf("升级 InstallHooks: %v", err)
	}
	_, hooks := configHooks(t, path)
	data := string(readFile(t, path))
	if strings.Contains(data, "axivow-v1") {
		t.Fatal("升级后仍保留旧可执行文件路径")
	}
	for _, event := range managedEvents {
		entry := requireSingleManagedEntry(t, hooks, event)
		command := mappingValue(entry, commandKey).Value
		if !strings.Contains(command, "axivow-v2") {
			t.Fatalf("hooks.%s 未指向新可执行文件", event)
		}
		if timeout := mappingValue(entry, timeoutKey).Value; timeout != "20" {
			t.Fatalf("hooks.%s timeout = %s，期望 20", event, timeout)
		}
	}
}

func TestUninstallRemovesOnlyManaged(t *testing.T) {
	path := writeHermesConfig(t, userConfigFixture, 0o600)
	original := parseYAMLNode(t, []byte(userConfigFixture))
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	data := readFile(t, path)
	if strings.Contains(string(data), ManagedHookMarker) {
		t.Fatal("卸载后仍存在自有条目")
	}
	requireSecretSurvives(t, data)
	root, hooks := configHooks(t, path)
	if got, want := mappingValue(root, "unknown_top_level"), mappingValue(original.Content[0], "unknown_top_level"); !nodesEqual(got, want) {
		t.Fatal("卸载修改了未知顶层键")
	}
	originalHooks := mappingValue(original.Content[0], hooksKey)
	if got, want := mappingValue(hooks, "outbound"), mappingValue(originalHooks, "outbound"); !nodesEqual(got, want) {
		t.Fatal("卸载修改了 hooks.outbound")
	}
	for _, event := range []string{"pre_tool_call", "on_session_start"} {
		got := entriesMatching(mappingValue(hooks, event), false)
		want := entriesMatching(mappingValue(originalHooks, event), false)
		if len(got) != len(want) || !nodesEqual(got[0], want[0]) {
			t.Fatalf("卸载修改了用户 %s 条目", event)
		}
	}
	if got := keys(hooks); strings.Join(got, ",") != "outbound,pre_tool_call,on_session_start" {
		t.Fatalf("卸载后 hooks 键 = %v", got)
	}
}

func TestUninstallDropsEmptyEventKey(t *testing.T) {
	// 场景一：配置原本没有 hooks；安装后再卸载不应留下空 hooks mapping。
	path := writeHermesConfig(t, "custom_providers:\n  local:\n    api_key: sk-fixture\n", 0o600)
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	doc := parseYAMLNode(t, readFile(t, path))
	if mappingValue(doc.Content[0], hooksKey) != nil {
		t.Fatal("卸载后应删除变空的 hooks 键")
	}
	requireSecretSurvives(t, readFile(t, path))

	// 场景二：hooks 中仍有 outbound 时保留 hooks mapping，只删除空事件键。
	path = writeHermesConfig(t, "hooks:\n  outbound:\n    enabled: false\n", 0o600)
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	if err := UninstallHooks(path); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	_, hooks := configHooks(t, path)
	if got := keys(hooks); len(got) != 1 || got[0] != "outbound" {
		t.Fatalf("卸载后 hooks 键 = %v，期望仅 outbound", got)
	}
}

func TestHooksConflictRejected(t *testing.T) {
	cases := map[string]string{
		"hooks 非 mapping": "hooks: \"not-a-mapping\"\n",
		"事件键非 sequence":   "hooks:\n  pre_tool_call: \"not-a-sequence\"\n",
		"根节点非 mapping":    "- a\n- b\n",
	}
	for name, fixture := range cases {
		path := writeHermesConfig(t, fixture, 0o600)
		err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10})
		if !errors.Is(err, ErrHooksConflict) {
			t.Fatalf("%s: err = %v，期望 ErrHooksConflict", name, err)
		}
		if got := string(readFile(t, path)); got != fixture {
			t.Fatalf("%s: 冲突时不应写入文件", name)
		}
		if backups := backupsOf(t, path); len(backups) != 0 {
			t.Fatalf("%s: 冲突时不应产生备份", name)
		}
	}
}

func TestCorruptYAMLNotOverwritten(t *testing.T) {
	fixture := "hooks: \"unterminated\n"
	path := writeHermesConfig(t, fixture, 0o600)
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err == nil {
		t.Fatal("损坏的 YAML 应返回错误")
	}
	if got := string(readFile(t, path)); got != fixture {
		t.Fatal("损坏的 YAML 不应被覆盖")
	}
	if backups := backupsOf(t, path); len(backups) != 0 {
		t.Fatal("损坏的 YAML 不应产生备份")
	}
	if err := UninstallHooks(path); err == nil {
		t.Fatal("卸载损坏的 YAML 应返回错误")
	}
	if got := string(readFile(t, path)); got != fixture {
		t.Fatal("卸载不应覆盖损坏的 YAML")
	}
}

func TestBackupMode0600(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 没有 POSIX 文件权限位，权限用例只在类 Unix 平台执行")
	}
	// 备份与原文件内容相同（可能含明文 key），必须收紧到 0600；
	// 原文件自身权限沿用 installfile 的既有行为保持不变。
	path := writeHermesConfig(t, userConfigFixture, 0o644)
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	backups := backupsOf(t, path)
	if len(backups) != 1 {
		t.Fatalf("备份数量 = %d，期望 1", len(backups))
	}
	info, err := os.Stat(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("备份权限 = %o，期望 600", got)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("目标文件权限 = %o，期望沿用原值 644", got)
	}
}

func TestVerifyHooksStates(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "config.yaml")
	if state, err := VerifyHooks(missingPath, ""); err != nil || state != HookStateMissing {
		t.Fatalf("缺失文件: state=%q err=%v", state, err)
	}

	path := writeHermesConfig(t, userConfigFixture, 0o600)
	if state, err := VerifyHooks(path, ""); err != nil || state != HookStateMissing {
		t.Fatalf("未安装: state=%q err=%v", state, err)
	}
	if err := InstallHooks(path, testExePath, testConfigPath, HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	hash, err := CommandsHash(path)
	if err != nil || hash == "" {
		t.Fatalf("CommandsHash: %q err=%v", hash, err)
	}
	if state, err := VerifyHooks(path, hash); err != nil || state != HookStateOK {
		t.Fatalf("安装后: state=%q err=%v", state, err)
	}
	if state, err := VerifyHooks(path, ""); err != nil || state != HookStateForeign {
		t.Fatalf("无记录指纹: state=%q err=%v", state, err)
	}

	// 外部改写（例如 hermes config set）后指纹应变化。
	edited := strings.Replace(string(readFile(t, path)), "timeout: 10", "timeout: 11", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if state, err := VerifyHooks(path, hash); err != nil || state != HookStateModified {
		t.Fatalf("外部改写: state=%q err=%v", state, err)
	}
}
