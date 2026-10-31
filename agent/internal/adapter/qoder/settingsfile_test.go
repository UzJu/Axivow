package qoder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
)

const settingsSample = `{
  // 用户自己的设置
  "model": {"name": "auto"}, // 行尾注释
  "hooks": {
    // 用户 hook
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "user-hook.sh"}]}
    ],
    "Stop": []
  }
}
`

func installTest(t *testing.T, path string, v Variant, timeout int) {
	t.Helper()
	if err := InstallHooks(path, v, "/opt/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{Normal: timeout}); err != nil {
		t.Fatalf("InstallHooks(%s): %v", v.id(), err)
	}
}

func groupCount(t *testing.T, path, event string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 settings: %v", err)
	}
	hooks, err := jsonc.ParseHooks(data)
	if err != nil {
		t.Fatalf("解析 settings: %v", err)
	}
	raw, ok := hooks[event]
	if !ok {
		return 0
	}
	var groups []json.RawMessage
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatalf("事件 %s 不是数组: %v", event, err)
	}
	return len(groups)
}

func TestInstallPreservesUserContentAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(settingsSample), 0o600); err != nil {
		t.Fatal(err)
	}
	installTest(t, path, International, 10)
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(first)
	for _, want := range []string{"// 用户自己的设置", "// 行尾注释", "// 用户 hook", "user-hook.sh", `"model"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("安装后丢失 %q:\n%s", want, text)
		}
	}
	if got := groupCount(t, path, "PreToolUse"); got != 2 {
		t.Fatalf("PreToolUse 组数 = %d，期望 2", got)
	}
	if got := groupCount(t, path, "Stop"); got != 1 {
		t.Fatalf("Stop 组数 = %d，期望 1", got)
	}
	if !strings.Contains(text, `"--agent","qoder"`) && !strings.Contains(text, `"qoder"`) {
		t.Fatalf("未写入产品 agent 参数:\n%s", text)
	}
	// 幂等：再次安装不应改变文件内容。
	installTest(t, path, International, 10)
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("重复安装不幂等")
	}
	// 指纹校验
	hash := ExpectedHooksHash(International, "/opt/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{Normal: 10})
	state, err := VerifyHooks(path, International, hash)
	if err != nil {
		t.Fatalf("VerifyHooks: %v", err)
	}
	if state != "ok" {
		t.Fatalf("integrity = %q，期望 ok", state)
	}
}

func TestVariantsAreIsolated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(settingsSample), 0o600); err != nil {
		t.Fatal(err)
	}
	installTest(t, path, International, 10)
	installTest(t, path, CN, 10)
	if got := groupCount(t, path, "PreToolUse"); got != 3 {
		t.Fatalf("两个变体安装后组数 = %d，期望 3", got)
	}
	if err := UninstallHooks(path, International); err != nil {
		t.Fatalf("UninstallHooks(qoder): %v", err)
	}
	if got := groupCount(t, path, "PreToolUse"); got != 2 {
		t.Fatalf("卸载国际版后组数 = %d，期望 2（用户 + 国内版）", got)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), `"qoder"`) && !strings.Contains(string(data), `"qoder-cn"`) {
		t.Fatalf("国际版未清理干净")
	}
	if !strings.Contains(string(data), `"qoder-cn"`) {
		t.Fatalf("卸载国际版误删国内版")
	}
	if err := UninstallHooks(path, CN); err != nil {
		t.Fatalf("UninstallHooks(qoder-cn): %v", err)
	}
	if got := groupCount(t, path, "PreToolUse"); got != 1 {
		t.Fatalf("卸载两个变体后组数 = %d，期望 1", got)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "--managed-by") {
		t.Fatalf("仍有自有条目:\n%s", data)
	}
}

func TestUninstallRemovesEmptyEvents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{\n  \"hooks\": {\n    \"Stop\": []\n  }\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	installTest(t, path, International, 10)
	if got := groupCount(t, path, "Stop"); got != 1 {
		t.Fatalf("Stop 组数 = %d", got)
	}
	if err := UninstallHooks(path, International); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	data, _ := os.ReadFile(path)
	hooks, err := jsonc.ParseHooks(data)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, ok := hooks["Stop"]; ok {
		t.Fatalf("空事件 Stop 应被删除:\n%s", data)
	}
}

func TestCorruptedFileIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	broken := []byte(`{"hooks": {`)
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallHooks(path, International, "/opt/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err == nil {
		t.Fatal("损坏 JSON 安装应返回错误")
	}
	data, _ := os.ReadFile(path)
	if string(data) != string(broken) {
		t.Fatalf("损坏文件被覆盖")
	}
	if _, err := VerifyHooks(path, International, "x"); err == nil {
		t.Fatal("损坏 JSON 校验应返回错误")
	}
}

func TestTimeoutValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := InstallHooks(path, International, "/opt/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{Normal: 121}); err == nil {
		t.Fatal("超范围超时应被拒绝")
	}
	if got := DurationSeconds(HookTimeouts{Normal: 121}); got != defaultTimeout {
		t.Fatalf("DurationSeconds 回退 = %d", got)
	}
}

func TestDetectBypass(t *testing.T) {
	makeSettings := func(t *testing.T, body string) string {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	cases := []struct {
		name string
		body string
		want string
	}{
		{"default", `{"hooks": {}}`, BypassEnabled},
		{"kill-switch", `{"disableAllHooks": true}`, BypassDisabledByKillSwitch},
		{"hooks-disabled", `{"hooksConfig": {"enabled": false}}`, BypassDisabledByConfig},
		{"headless-fast", `{"hooksConfig": {"headlessFastMode": true}}`, BypassHeadlessFastMode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := makeSettings(t, tc.body)
			if got := DetectBypass(dir, International); got.State != tc.want {
				t.Fatalf("DetectBypass = %+v，期望 %s", got, tc.want)
			}
		})
	}
	t.Run("env", func(t *testing.T) {
		t.Setenv("QODER_HEADLESS_FAST_HOOKS", "1")
		dir := makeSettings(t, `{"hooks": {}}`)
		if got := DetectBypass(dir, International); got.State != BypassHeadlessFastMode {
			t.Fatalf("env 旁路未识别: %+v", got)
		}
	})
	t.Run("unparseable", func(t *testing.T) {
		dir := makeSettings(t, `{"hooks": [`)
		if got := DetectBypass(dir, International); got.State != BypassUnknown {
			t.Fatalf("损坏配置应为 unknown: %+v", got)
		}
	})
}

func TestConfigDirResolution(t *testing.T) {
	home := t.TempDir()
	if got := ConfigDir(home, "", International); got != filepath.Join(home, ".qoder") {
		t.Fatalf("国际版目录 = %q", got)
	}
	if got := ConfigDir(home, "", CN); got != filepath.Join(home, ".qoder-cn") {
		t.Fatalf("国内版目录 = %q", got)
	}
	explicit := filepath.Join(home, "custom")
	if got := ConfigDir(home, explicit, International); got != explicit {
		t.Fatalf("显式目录 = %q", got)
	}
	if InstanceID(home, International) == InstanceID(home, CN) {
		t.Fatal("两个变体实例 ID 不应相同")
	}
}
