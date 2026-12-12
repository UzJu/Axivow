package claudecode

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

const surgicalSettings = `{
    "zeta": 1,
    "hooks": {
        "PreToolUse": [
            {
                "matcher": "*",
                "hooks": [
                    {"type": "command", "command": "user-tool"}
                ]
            }
        ]
    },
    "alpha": {"nested": true}
}
`

func writeSurgicalSettings(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(surgicalSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestInstallPreservesKeyOrderAndIndent 验证外科式安装不重排顶层键、不改变
// 原缩进，并保留用户 handler。
func TestInstallPreservesKeyOrderAndIndent(t *testing.T) {
	path := writeSurgicalSettings(t)
	if err := Install(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", "2.1.340"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zeta := bytes.Index(data, []byte(`"zeta"`))
	hooks := bytes.Index(data, []byte(`"hooks"`))
	alpha := bytes.Index(data, []byte(`"alpha"`))
	if zeta < 0 || hooks < 0 || alpha < 0 || !(zeta < hooks && hooks < alpha) {
		t.Fatalf("顶层键顺序被改变：\n%s", data)
	}
	if !bytes.Contains(data, []byte("    \"zeta\": 1")) {
		t.Fatalf("原缩进被改变：\n%s", data)
	}
	if !bytes.Contains(data, []byte("user-tool")) {
		t.Fatalf("用户 handler 丢失：\n%s", data)
	}
	hooksParsed, err := parseSettingsHooks(data)
	if err != nil {
		t.Fatal(err)
	}
	owned := 0
	for _, group := range hooksParsed["PreToolUse"] {
		for _, handler := range group.Hooks {
			if handler.owned() {
				owned++
			}
		}
	}
	if owned != 1 {
		t.Fatalf("PreToolUse 的 Axivow handler 数量 = %d，期望 1：\n%s", owned, data)
	}
	// 第二次安装必须幂等，不产生字节变化。
	if err := Install(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", "2.1.340"); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, again) {
		t.Fatalf("重复安装改变了文件：\n第一次:\n%s\n第二次:\n%s", data, again)
	}
}

// TestUninstallPreservesUserBytes 验证卸载只删除自有 group，保留键序与用户组。
func TestUninstallPreservesUserBytes(t *testing.T) {
	path := writeSurgicalSettings(t)
	if err := Install(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", "2.1.340"); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("--managed-by axivow")) {
		t.Fatalf("卸载后仍有 Axivow handler：\n%s", data)
	}
	hooksParsed, err := parseSettingsHooks(data)
	if err != nil {
		t.Fatal(err)
	}
	for event, groups := range hooksParsed {
		for _, group := range groups {
			for _, handler := range group.Hooks {
				if handler.owned() {
					t.Fatalf("卸载后 %s 仍有 Axivow handler：\n%s", event, data)
				}
			}
		}
	}
	if !bytes.Contains(data, []byte("user-tool")) {
		t.Fatalf("卸载删除了用户 handler：\n%s", data)
	}
	zeta := bytes.Index(data, []byte(`"zeta"`))
	alpha := bytes.Index(data, []byte(`"alpha"`))
	if zeta < 0 || alpha < 0 || zeta > alpha {
		t.Fatalf("卸载后键序被改变：\n%s", data)
	}
	if !bytes.Contains(data, []byte("    \"zeta\": 1")) {
		t.Fatalf("卸载后缩进被改变：\n%s", data)
	}
}

// TestMixedGroupFallsBackToRewrite 验证同一 matcher group 混有用户 handler 时
// 不使用外科式替换（否则会连同用户 handler 一起替换），仍走原有合并逻辑。
func TestMixedGroupFallsBackToRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	original := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "*",
        "hooks": [
          {"type": "command", "command": "user-tool"},
          {"type": "command", "command": "/opt/axivow/axivow-agent hook --config /etc/axivow/agent.yaml --agent claude-code --event PreToolUse --managed-by axivow"}
        ]
      }
    ]
  }
}
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(path, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", "2.1.340"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("user-tool")) {
		t.Fatalf("回退路径丢失用户 handler：\n%s", data)
	}
	hooks, err := parseSettingsHooks(data)
	if err != nil {
		t.Fatal(err)
	}
	owned := 0
	for _, group := range hooks["PreToolUse"] {
		for _, handler := range group.Hooks {
			if handler.owned() {
				owned++
			}
		}
	}
	if owned != 1 {
		t.Fatalf("PreToolUse 的 Axivow handler 数量 = %d，期望 1：\n%s", owned, data)
	}
}
