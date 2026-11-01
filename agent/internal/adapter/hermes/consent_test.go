package hermes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const consentConfigFixture = `hooks_auto_accept: false
hooks:
  pre_tool_call:
    - command: '"/opt/axivow/bin/agent" hook --config "/etc/axivow/agent.yaml" --agent hermes --event pre_tool_call --managed-by axivow'
      timeout: 10
  post_tool_call:
    - command: '"/opt/axivow/bin/agent" hook --config "/etc/axivow/agent.yaml" --agent hermes --event post_tool_call --managed-by axivow'
      timeout: 10
  on_session_start:
    - command: "/usr/local/bin/user-hook session"
`

func writeConsentConfig(t *testing.T, home, body string) string {
	t.Helper()
	path := ConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeAllowlist(t *testing.T, home string, approvals [][2]string) {
	t.Helper()
	type approval struct {
		Event   string `json:"event"`
		Command string `json:"command"`
	}
	file := struct {
		Approvals []approval `json:"approvals"`
	}{}
	for _, pair := range approvals {
		file.Approvals = append(file.Approvals, approval{Event: pair[0], Command: pair[1]})
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AllowlistPath(home), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// requiredPairs 从夹具配置中读取 Hermes 要求逐项确认的 (event, command)。
func requiredPairs(t *testing.T, home string) [][2]string {
	t.Helper()
	doc, err := readConfigDocument(ConfigPath(home))
	if err != nil {
		t.Fatalf("读取夹具配置: %v", err)
	}
	pairs := managedConsentPairs(doc)
	if len(pairs) != 2 {
		t.Fatalf("夹具自有组合数量 = %d，期望 2", len(pairs))
	}
	return pairs
}

func TestConsentStates(t *testing.T) {
	t.Run("配置文件缺失", func(t *testing.T) {
		if got := ReadConsent(t.TempDir()); got != ConsentUntrusted {
			t.Fatalf("ReadConsent = %q，期望 untrusted", got)
		}
	})
	t.Run("未确认", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, consentConfigFixture)
		if got := ReadConsent(home); got != ConsentUntrusted {
			t.Fatalf("ReadConsent = %q，期望 untrusted", got)
		}
	})
	t.Run("部分确认", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, consentConfigFixture)
		pairs := requiredPairs(t, home)
		writeAllowlist(t, home, pairs[:1])
		if got := ReadConsent(home); got != ConsentPartial {
			t.Fatalf("ReadConsent = %q，期望 partial", got)
		}
	})
	t.Run("全部确认", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, consentConfigFixture)
		writeAllowlist(t, home, requiredPairs(t, home))
		if got := ReadConsent(home); got != ConsentTrusted {
			t.Fatalf("ReadConsent = %q，期望 trusted", got)
		}
	})
	t.Run("不同命令不算确认", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, consentConfigFixture)
		pairs := requiredPairs(t, home)
		writeAllowlist(t, home, [][2]string{
			{pairs[0][0], pairs[0][1] + " --extra"},
			{pairs[0][0] + "_other", pairs[0][1]},
		})
		if got := ReadConsent(home); got != ConsentUntrusted {
			t.Fatalf("ReadConsent = %q，期望 untrusted", got)
		}
	})
	t.Run("auto_accept", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, "hooks_auto_accept: true\n")
		if got := ReadConsent(home); got != ConsentAutoAccept {
			t.Fatalf("ReadConsent = %q，期望 auto_accept", got)
		}
	})
	t.Run("auto_accept 优先于允许列表", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, "hooks_auto_accept: true\n")
		pairs := requiredPairsOf(t, consentConfigFixture)
		writeAllowlist(t, home, pairs[:1])
		if got := ReadConsent(home); got != ConsentAutoAccept {
			t.Fatalf("ReadConsent = %q，期望 auto_accept", got)
		}
	})
	t.Run("允许列表损坏", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, consentConfigFixture)
		if err := os.WriteFile(AllowlistPath(home), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ReadConsent(home); got != ConsentUnknown {
			t.Fatalf("ReadConsent = %q，期望 unknown", got)
		}
	})
	t.Run("配置损坏", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, "hooks: \"unterminated\n")
		if got := ReadConsent(home); got != ConsentUnknown {
			t.Fatalf("ReadConsent = %q，期望 unknown", got)
		}
	})
	t.Run("只有用户 hook", func(t *testing.T) {
		home := t.TempDir()
		writeConsentConfig(t, home, "hooks:\n  pre_tool_call:\n    - command: \"/usr/local/bin/user-hook\"\n")
		if got := ReadConsent(home); got != ConsentUntrusted {
			t.Fatalf("ReadConsent = %q，期望 untrusted", got)
		}
	})
}

// requiredPairsOf 在临时 home 中解析固定夹具的 (event, command)。
func requiredPairsOf(t *testing.T, body string) [][2]string {
	t.Helper()
	home := t.TempDir()
	writeConsentConfig(t, home, body)
	return requiredPairs(t, home)
}

func TestConsentNeverWrites(t *testing.T) {
	home := t.TempDir()
	configPath := writeConsentConfig(t, home, consentConfigFixture)
	before, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		_ = ReadConsent(home)
	}
	if _, err := os.Stat(AllowlistPath(home)); !os.IsNotExist(err) {
		t.Fatal("ReadConsent 不应创建允许列表")
	}
	after, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	afterData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterData) != string(beforeData) {
		t.Fatal("ReadConsent 不应修改 config.yaml")
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("ReadConsent 不应改动 config.yaml 的修改时间")
	}

	// 已存在允许列表时同样只读。
	writeAllowlist(t, home, requiredPairs(t, home))
	allowBefore, err := os.Stat(AllowlistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	allowData, err := os.ReadFile(AllowlistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if got := ReadConsent(home); got != ConsentTrusted {
		t.Fatalf("ReadConsent = %q，期望 trusted", got)
	}
	allowAfter, err := os.Stat(AllowlistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	allowAfterData, err := os.ReadFile(AllowlistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if string(allowAfterData) != string(allowData) {
		t.Fatal("ReadConsent 不应修改允许列表")
	}
	if !allowAfter.ModTime().Equal(allowBefore.ModTime()) {
		t.Fatal("ReadConsent 不应改动允许列表的修改时间")
	}
}
