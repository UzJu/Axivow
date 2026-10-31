package modsbridge

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadOrCreateStateRotatesCapabilityAndUses0600(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "mods-state.json")
	state, err := LoadOrCreateState(path)
	if err != nil {
		t.Fatalf("创建 state 失败: %v", err)
	}
	if state.URL != DefaultStateURL {
		t.Fatalf("默认 URL 不符: %q", state.URL)
	}
	if state.Capability == "" {
		t.Fatal("capability 不应为空")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("state 文件不存在: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("state 文件权限期望 0600，得到 %o", info.Mode().Perm())
	}
	if runtime.GOOS != "windows" {
		if dirInfo, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		} else if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("state 目录权限期望 0700，得到 %o", dirInfo.Mode().Perm())
		}
	}

	again, err := LoadOrCreateState(path)
	if err != nil {
		t.Fatalf("二次读取失败: %v", err)
	}
	if again.URL != state.URL {
		t.Fatalf("轮换应保留 URL: %+v != %+v", again, state)
	}
	if again.Capability == state.Capability {
		t.Fatal("每次 Agent 启动应轮换 capability")
	}
	current, err := LoadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if current != again {
		t.Fatalf("state 文件应记录最新 capability: %+v != %+v", current, again)
	}
}

func TestLoadStateMissingReturnsNotExist(t *testing.T) {
	_, err := LoadState(filepath.Join(t.TempDir(), "missing.json"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("期望 ErrNotExist，得到 %v", err)
	}
}

func TestLoadStateRejectsInvalidContent(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"bad json":        `{`,
		"empty cap":       `{"url":"http://127.0.0.1:47827/v1/mods","capability":""}`,
		"non-loopback":    `{"url":"http://192.0.2.1:47827/v1/mods","capability":"c"}`,
		"https":           `{"url":"https://127.0.0.1:47827/v1/mods","capability":"c"}`,
		"wrong path":      `{"url":"http://127.0.0.1:47827/other","capability":"c"}`,
		"missing port":    `{"url":"http://127.0.0.1/v1/mods","capability":"c"}`,
		"query parameter": `{"url":"http://127.0.0.1:47827/v1/mods?x=1","capability":"c"}`,
	}
	for name, content := range cases {
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadState(path); err == nil {
			t.Fatalf("%s: 期望校验失败", name)
		}
	}
}

func TestSaveStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mods-state.json")
	want := State{URL: "http://127.0.0.1:47827/v1/mods", Capability: "mods-abc"}
	if err := SaveState(path, want); err != nil {
		t.Fatalf("保存 state 失败: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("state 必须是 JSON 对象: %v", err)
	}
	if raw["url"] != want.URL || raw["capability"] != want.Capability {
		t.Fatalf("state 字段不符: %v", raw)
	}
	got, err := LoadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("回读不一致: %+v != %+v", got, want)
	}
}

func TestKnownEventCoverage(t *testing.T) {
	for _, name := range SubscribedEvents {
		if !IsSubscribedEvent(name) || !IsKnownEvent(name) {
			t.Fatalf("订阅事件 %q 应被识别", name)
		}
	}
	for _, name := range ClassicFallbackEvents {
		if IsSubscribedEvent(name) {
			t.Fatalf("classic 回退事件 %q 不应出现在默认订阅清单", name)
		}
		if !IsClassicFallbackEvent(name) || !IsKnownEvent(name) {
			t.Fatalf("classic 回退事件 %q 应被识别", name)
		}
	}
	for _, name := range PlannedEvents {
		if IsSubscribedEvent(name) || IsClassicFallbackEvent(name) {
			t.Fatalf("planned 事件 %q 不应出现在订阅或 classic 清单", name)
		}
		if !IsKnownEvent(name) {
			t.Fatalf("planned 事件 %q 应被识别为已知事件", name)
		}
	}
	for _, name := range []string{"", "agent.hacked", "session/start", "SessionStart", "classic.Nope"} {
		if IsKnownEvent(name) {
			t.Fatalf("%q 不应被识别为已知事件", name)
		}
	}
	if len(SubscribedEvents) != 107 {
		t.Fatalf("默认订阅事件应为 107 个，得到 %d", len(SubscribedEvents))
	}
	if len(ClassicFallbackEvents) != 33 {
		t.Fatalf("classic 回退事件应为 33 个，得到 %d", len(ClassicFallbackEvents))
	}
	if len(PlannedEvents) != 3 {
		t.Fatalf("planned 事件应为 3 个，得到 %d", len(PlannedEvents))
	}
}
