package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestHandleHookUpdatesHeartbeat(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pluginPath := PluginPath(home, "")
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		t.Fatal(err)
	}
	pluginBody := []byte("// managed-by: axivow\n// probe\n")
	if err := os.WriteFile(pluginPath, pluginBody, 0o600); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	path := RuntimeStatePath(stateDir)
	heartbeat, err := readRuntimeHeartbeat(path)
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.Product != productID {
		t.Fatalf("心跳 product = %q", heartbeat.Product)
	}
	if heartbeat.LastEventAt.IsZero() || time.Since(heartbeat.LastEventAt) > time.Minute {
		t.Fatalf("last_event_at = %v", heartbeat.LastEventAt)
	}
	if heartbeat.PluginVersion != fixtureVersion || heartbeat.Surface != "cli" {
		t.Fatalf("version/surface = %q/%q", heartbeat.PluginVersion, heartbeat.Surface)
	}
	if goruntime.GOOS != "windows" {
		sum := sha256.Sum256(pluginBody)
		if heartbeat.PluginHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("plugin_hash = %q，期望 %q", heartbeat.PluginHash, hex.EncodeToString(sum[:]))
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if info.Mode().Perm() != 0o600 && goruntime.GOOS != "windows" {
			t.Fatalf("心跳文件权限 = %o，期望 600", info.Mode().Perm())
		}
	}
}

func TestPluginHashTracksCurrentPluginFile(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")

	// pluginPath 可读时必须对当前文件重新计算，不能沿用安装时记录的旧哈希。
	pluginFile := filepath.Join(t.TempDir(), "axivow.js")
	body := []byte("// managed-by: axivow\nexport default {};\n")
	if err := os.WriteFile(pluginFile, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	writeInstallState(t, stateDir, map[string]any{
		"pluginPath": pluginFile,
		"pluginHash": "install-hash",
	})
	if got, want := pluginHashFor(spool), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("pluginHashFor = %q，期望对 install pluginPath 计算 %q", got, want)
	}

	// 插件内容漂移后必须上报新哈希，使心跳暴露篡改。
	tampered := []byte("// managed-by: axivow\nexport default { tampered: true };\n")
	if err := os.WriteFile(pluginFile, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	tamperedSum := sha256.Sum256(tampered)
	if got, want := pluginHashFor(spool), hex.EncodeToString(tamperedSum[:]); got != want {
		t.Fatalf("插件内容变化后 pluginHashFor = %q，期望 %q", got, want)
	}

	writeInstallState(t, stateDir, map[string]any{"pluginHash": "fallback-hash"})
	if got := pluginHashFor(spool); got != "fallback-hash" {
		t.Fatalf("无 pluginPath 时应使用 pluginHash，得到 %q", got)
	}
}

func TestPluginHashFallsBackWhenPluginFileMissing(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	writeInstallState(t, stateDir, map[string]any{
		"pluginPath": filepath.Join(t.TempDir(), "missing-axivow.js"),
		"pluginHash": "install-hash",
	})
	if got := pluginHashFor(spool); got != "install-hash" {
		t.Fatalf("插件文件不可读时应回退安装记录的 pluginHash，得到 %q", got)
	}
}

func TestHandleHookHeartbeatUsesInstallState(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	writeInstallState(t, stateDir, map[string]any{"pluginHash": "install-hash"})
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.PluginHash != "install-hash" {
		t.Fatalf("plugin_hash = %q，期望安装状态值", heartbeat.PluginHash)
	}
}

func TestReadRuntimeHeartbeatRejectsProductMismatch(t *testing.T) {
	path := RuntimeStatePath(t.TempDir())
	foreign := `{"product":"claude-code","last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err == nil {
		t.Fatal("product 不匹配的心跳不得视为 Kilo 心跳")
	}

	missing := `{"last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(missing), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err == nil {
		t.Fatal("缺少 product 的心跳不得视为 Kilo 心跳")
	}

	valid := `{"product":"kilocode","last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err != nil {
		t.Fatalf("合法心跳应可读取: %v", err)
	}
}

func TestCapabilitiesTreatForeignHeartbeatAsUnknown(t *testing.T) {
	pluginDir := t.TempDir()
	writeOwnedPlugin(t, pluginDir)
	stateDir := t.TempDir()
	foreign := `{"product":"codex","last_event_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(RuntimeStatePath(stateDir), []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	capabilities := Capabilities(t.TempDir(), pluginDir, stateDir, "7.8.18")
	if got := findCapability(t, capabilities, "hook:runtime"); got.State != adapter.CapabilityUnknown {
		t.Fatalf("product 不匹配的心跳必须保持 unknown，得到 %q（reason=%q）", got.State, got.Reason)
	}
}

func TestPersistRuntimeHeartbeatStampsProduct(t *testing.T) {
	stateDir := t.TempDir()
	if err := persistRuntimeHeartbeat(stateDir, runtimeHeartbeat{LastEventAt: time.Now().UTC(), Surface: "cli"}); err != nil {
		t.Fatalf("persistRuntimeHeartbeat: %v", err)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.Product != productID {
		t.Fatalf("product = %q，期望 kilocode", heartbeat.Product)
	}
}
