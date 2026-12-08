//go:build darwin

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestDarwinHelperPlistContent(t *testing.T) {
	home := "/Users/alice"
	content := helperPlistContent("/opt/axivow/bin/axivow-agent", "/Users/alice/.axivow/agent.yaml", home)
	checks := []string{
		"<key>Label</key>\n\t<string>com.axivow.agent.helper</string>",
		"<string>/opt/axivow/bin/axivow-agent</string>",
		"<string>helper</string>",
		"<string>--config</string>",
		"<string>/Users/alice/.axivow/agent.yaml</string>",
		"<string>--ensure-integration</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<true/>",
		"<key>StandardOutPath</key>\n\t<string>/Users/alice/.axivow/helper.log</string>",
		"<key>StandardErrorPath</key>\n\t<string>/Users/alice/.axivow/helper.log</string>",
	}
	for _, check := range checks {
		if !strings.Contains(content, check) {
			t.Fatalf("plist 缺少 %q:\n%s", check, content)
		}
	}
}

func TestHomeOwnerUIDMatchesStat(t *testing.T) {
	home := t.TempDir()
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("Stat_t 断言失败")
	}
	uid, gid, err := homeOwnerUID(home)
	if err != nil {
		t.Fatalf("homeOwnerUID: %v", err)
	}
	if uid != int(stat.Uid) || gid != int(stat.Gid) {
		t.Fatalf("homeOwnerUID = %d:%d，期望 %d:%d", uid, gid, stat.Uid, stat.Gid)
	}
}

func TestDarwinEnsureHelperForUserCreatesAndStarts(t *testing.T) {
	home := t.TempDir()
	execPath := "/opt/axivow/bin/axivow-agent"
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	uid, _, err := homeOwnerUID(home)
	if err != nil {
		t.Fatal(err)
	}
	uidText := strconv.Itoa(uid)
	plistPath := filepath.Join(home, "Library", "LaunchAgents", helperAgentName)

	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) >= 4 && args[3] == "bootout" {
			return os.ErrNotExist // 未加载时 bootout 会失败，必须被忽略
		}
		return nil
	})

	res, err := EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if !res.Installed || !res.Created || res.Updated || !res.Started {
		t.Fatalf("结果 = %+v，期望 Installed/Created/Started", res)
	}
	wantCalls := []string{
		"launchctl asuser " + uidText + " launchctl bootout gui/" + uidText + "/" + helperAgentLabel,
		"launchctl asuser " + uidText + " launchctl bootstrap gui/" + uidText + " " + plistPath,
		"launchctl asuser " + uidText + " launchctl kickstart -k gui/" + uidText + "/" + helperAgentLabel,
	}
	if strings.Join(calls, "\n") != strings.Join(wantCalls, "\n") {
		t.Fatalf("launchctl 调用 = %q，期望 %q", calls, wantCalls)
	}

	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != helperPlistContent(execPath, userConfig, home) {
		t.Fatalf("plist 内容不符：\n%s", raw)
	}
	assertOwnedBy(t, plistPath, uid)
	assertOwnedBy(t, filepath.Dir(plistPath), uid)
}

func TestDarwinEnsureHelperForUserIdempotentWhenUnchanged(t *testing.T) {
	home := t.TempDir()
	execPath := "/opt/axivow/bin/axivow-agent"
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	uid, _, err := homeOwnerUID(home)
	if err != nil {
		t.Fatal(err)
	}
	uidText := strconv.Itoa(uid)
	plistPath := filepath.Join(home, "Library", "LaunchAgents", helperAgentName)
	withServiceCommand(t, func(string, ...string) error { return nil })
	if _, err := EnsureHelperForUser(home, execPath, userConfig); err != nil {
		t.Fatalf("首次 EnsureHelperForUser: %v", err)
	}
	before, err := os.Stat(plistPath)
	if err != nil {
		t.Fatal(err)
	}

	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})
	withServiceCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return []byte("state = running\n"), nil
	})
	res, err := EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("再次 EnsureHelperForUser: %v", err)
	}
	if !res.Installed || res.Created || res.Updated || res.Started {
		t.Fatalf("结果 = %+v，期望仅 Installed", res)
	}
	wantPrint := "launchctl asuser " + uidText + " launchctl print gui/" + uidText + "/" + helperAgentLabel
	if len(calls) != 1 || calls[0] != wantPrint {
		t.Fatalf("调用 = %q，期望仅 %q", calls, wantPrint)
	}
	after, err := os.Stat(plistPath)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatal("内容未变化时不应重写 plist")
	}
}

func TestDarwinEnsureHelperForUserStartsUnchangedButStoppedHelper(t *testing.T) {
	home := t.TempDir()
	execPath := "/opt/axivow/bin/axivow-agent"
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	withServiceCommand(t, func(string, ...string) error { return nil })
	if _, err := EnsureHelperForUser(home, execPath, userConfig); err != nil {
		t.Fatalf("首次 EnsureHelperForUser: %v", err)
	}

	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})
	withServiceCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, os.ErrNotExist // 作业未加载
	})
	res, err := EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if res.Created || res.Updated || !res.Started {
		t.Fatalf("结果 = %+v，期望不重写但重新启动", res)
	}
	if len(calls) != 3 || !strings.Contains(calls[0], " print ") || !strings.Contains(calls[1], " bootstrap ") || !strings.Contains(calls[2], " kickstart ") {
		t.Fatalf("调用 = %q，期望 print 失败后 bootstrap 与 kickstart", calls)
	}
}

func TestDarwinEnsureHelperForUserKickstartsLoadedButStoppedHelper(t *testing.T) {
	home := t.TempDir()
	execPath := "/opt/axivow/bin/axivow-agent"
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	withServiceCommand(t, func(string, ...string) error { return nil })
	if _, err := EnsureHelperForUser(home, execPath, userConfig); err != nil {
		t.Fatalf("首次 EnsureHelperForUser: %v", err)
	}
	uid, _, err := homeOwnerUID(home)
	if err != nil {
		t.Fatal(err)
	}
	uidText := strconv.Itoa(uid)

	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})
	withServiceCommandOutput(t, func(string, ...string) ([]byte, error) {
		return []byte("state = not running\n"), nil
	})
	res, err := EnsureHelperForUser(home, execPath, userConfig)
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if !res.Started || res.Created || res.Updated {
		t.Fatalf("结果 = %+v，期望仅 Started", res)
	}
	want := "launchctl asuser " + uidText + " launchctl kickstart -k gui/" + uidText + "/" + helperAgentLabel
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("调用 = %q，期望 %q", calls, want)
	}
}

func TestDarwinEnsureHelperForUserUpdatesChangedContent(t *testing.T) {
	home := t.TempDir()
	userConfig := filepath.Join(home, ".axivow", "agent.yaml")
	withServiceCommand(t, func(string, ...string) error { return nil })
	if _, err := EnsureHelperForUser(home, "/opt/axivow/bin/old", userConfig); err != nil {
		t.Fatalf("首次 EnsureHelperForUser: %v", err)
	}

	var calls []string
	withServiceCommand(t, func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	})
	res, err := EnsureHelperForUser(home, "/opt/axivow/bin/new", userConfig)
	if err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if !res.Installed || res.Created || !res.Updated || !res.Started {
		t.Fatalf("结果 = %+v，期望 Installed/Updated/Started", res)
	}
	if len(calls) != 3 || !strings.Contains(calls[0], " bootout ") || !strings.Contains(calls[1], " bootstrap ") || !strings.Contains(calls[2], " kickstart ") {
		t.Fatalf("调用 = %q，期望 bootout 后 bootstrap 与 kickstart", calls)
	}
	raw, err := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", helperAgentName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "/opt/axivow/bin/new") {
		t.Fatalf("plist 未更新：\n%s", raw)
	}
}

func TestDarwinEnsureHelperForUserRejectsMissingInputs(t *testing.T) {
	if _, err := EnsureHelperForUser("", "/bin/axivow-agent", "/tmp/a.yaml"); err == nil {
		t.Fatal("空 home 应返回错误")
	}
	if _, err := EnsureHelperForUser(t.TempDir(), "", "/tmp/a.yaml"); err == nil {
		t.Fatal("空 exePath 应返回错误")
	}
	if _, err := EnsureHelperForUser(t.TempDir(), "/bin/axivow-agent", ""); err == nil {
		t.Fatal("空 userConfig 应返回错误")
	}
}

func assertOwnedBy(t *testing.T, path string, uid int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s Stat_t 断言失败", path)
	}
	if int(stat.Uid) != uid {
		t.Fatalf("%s 属主 uid = %d，期望 %d", path, stat.Uid, uid)
	}
}
