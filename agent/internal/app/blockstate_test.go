package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func newTestBlockStore(t *testing.T, ttl time.Duration, capacity int) (*blockStateStore, string, string) {
	t.Helper()
	identityDir := t.TempDir()
	policyDir := t.TempDir()
	store, err := newBlockStateStore(identityDir, filepath.Join(policyDir, blockStateFileName), ttl, capacity)
	if err != nil {
		t.Fatalf("newBlockStateStore: %v", err)
	}
	return store, identityDir, policyDir
}

func readBlockFile(t *testing.T, path string) blockStateFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	var file blockStateFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	return file
}

func TestBlockStateRecordPersistsBothCopies(t *testing.T) {
	store, identityDir, policyDir := newTestBlockStore(t, time.Hour, 10)
	rec := persistentBlockRecord{
		Product:        "claude-code",
		TargetType:     blockTargetTypeSession,
		SessionID:      "native-session-1",
		Reason:         "persistent_block：测试",
		SourceActionID: "act-1",
	}
	if err := store.Record(rec); err != nil {
		t.Fatalf("Record: %v", err)
	}

	identityPath := filepath.Join(identityDir, blockStateFileName)
	info, err := os.Stat(identityPath)
	if err != nil {
		t.Fatalf("权威状态不存在: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("身份目录状态权限 = %o，期望 0600", got)
	}
	helperPath := filepath.Join(policyDir, blockStateFileName)
	helperInfo, err := os.Stat(helperPath)
	if err != nil {
		t.Fatalf("helper 投影不存在: %v", err)
	}
	if got := helperInfo.Mode().Perm(); got != 0o644 {
		t.Fatalf("helper 投影权限 = %o，期望 0644", got)
	}

	file := readBlockFile(t, identityPath)
	if len(file.Blocks) != 1 {
		t.Fatalf("blocks = %d，期望 1", len(file.Blocks))
	}
	got := file.Blocks[0]
	if got.Product != "claude-code" || got.SessionID != "native-session-1" ||
		got.SourceActionID != "act-1" || got.Reason == "" {
		t.Fatalf("记录字段不完整: %+v", got)
	}
	if got.CreatedAt.IsZero() || got.ExpiresAt.IsZero() {
		t.Fatalf("created_at/expires_at 必须写入: %+v", got)
	}
	if d := got.ExpiresAt.Sub(got.CreatedAt); d != time.Hour {
		t.Fatalf("TTL = %s，期望 1h", d)
	}
	projection := readBlockFile(t, helperPath)
	if len(projection.Blocks) != 1 || projection.Blocks[0].SessionID != got.SessionID {
		t.Fatalf("投影内容与权威副本不一致: %+v", projection)
	}
}

func TestBlockStateSurvivesReload(t *testing.T) {
	store, identityDir, policyDir := newTestBlockStore(t, time.Hour, 10)
	if err := store.Record(persistentBlockRecord{
		Product: "codex", TargetType: blockTargetTypeAgent, AgentInstanceID: "inst-x",
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	// 新实例模拟 Agent 重启：只能从磁盘读取。
	reloaded, err := newBlockStateStore(identityDir, filepath.Join(policyDir, blockStateFileName), time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	records, err := reloaded.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].AgentInstanceID != "inst-x" {
		t.Fatalf("重启后未恢复阻断: %+v", records)
	}
}

func TestBlockStateExpiryAndPurge(t *testing.T) {
	store, identityDir, _ := newTestBlockStore(t, time.Minute, 10)
	base := time.Now().UTC().Add(-2 * time.Minute)
	store.now = func() time.Time { return base }
	if err := store.Record(persistentBlockRecord{
		Product: "claude-code", TargetType: blockTargetTypeSession, SessionID: "s-exp",
	}); err != nil {
		t.Fatal(err)
	}
	records, err := store.Records()
	if err != nil || len(records) != 1 {
		t.Fatalf("未过期前应可见: records=%v err=%v", records, err)
	}

	store.now = func() time.Time { return base.Add(2 * time.Minute) }
	records, err = store.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("过期记录不应生效: %+v", records)
	}
	removed, err := store.PurgeExpired()
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d，期望 1", removed)
	}
	file := readBlockFile(t, filepath.Join(identityDir, blockStateFileName))
	if len(file.Blocks) != 0 {
		t.Fatalf("过期记录未被清理: %+v", file.Blocks)
	}
}

func TestBlockStateCapacityEvictsOldest(t *testing.T) {
	store, _, _ := newTestBlockStore(t, time.Hour, 2)
	base := time.Now().UTC().Add(-time.Hour)
	for i, session := range []string{"s-old", "s-mid", "s-new"} {
		store.now = func() time.Time { return base.Add(time.Duration(i) * time.Minute) }
		if err := store.Record(persistentBlockRecord{
			Product: "claude-code", TargetType: blockTargetTypeSession, SessionID: session,
		}); err != nil {
			t.Fatal(err)
		}
	}
	records, err := store.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("capacity 未生效: %+v", records)
	}
	ids := map[string]bool{}
	for _, rec := range records {
		ids[rec.SessionID] = true
	}
	if ids["s-old"] {
		t.Fatalf("最旧记录应被淘汰: %+v", records)
	}
	if !ids["s-mid"] || !ids["s-new"] {
		t.Fatalf("应保留最新两条: %+v", records)
	}
}

func TestBlockStateCorruptFailsClosed(t *testing.T) {
	store, identityDir, policyDir := newTestBlockStore(t, time.Hour, 10)
	path := filepath.Join(identityDir, blockStateFileName)
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Records(); err == nil {
		t.Fatal("损坏状态必须返回错误，不能当作无阻断")
	}
	if err := store.Record(persistentBlockRecord{
		Product: "claude-code", TargetType: blockTargetTypeSession, SessionID: "s",
	}); err == nil {
		t.Fatal("损坏状态上写入必须失败，不能静默覆盖")
	}
	if _, err := store.Clear(blockTargetMatch{SourceActionID: "x"}); err == nil {
		t.Fatal("损坏状态上清理必须失败")
	}
	// 文件保持损坏原状，没有被静默重置。
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "{not-json" {
		t.Fatalf("损坏文件被改写: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(policyDir, blockStateFileName)); !os.IsNotExist(err) {
		t.Fatalf("失败写入不应发布投影: %v", err)
	}
}

func TestBlockStateValidatesTTLAndCapacity(t *testing.T) {
	dir := t.TempDir()
	if _, err := newBlockStateStore(dir, "", 0, 0); err != nil {
		t.Fatalf("零值应使用默认值: %v", err)
	}
	for _, ttl := range []time.Duration{time.Second, 31 * 24 * time.Hour, 0 - time.Minute} {
		if _, err := newBlockStateStore(dir, "", ttl, 10); err == nil {
			t.Fatalf("TTL %s 应被拒绝", ttl)
		}
	}
	if _, err := newBlockStateStore(dir, "", time.Minute, 0); err != nil {
		t.Fatalf("TTL 下限应合法: %v", err)
	}
	if _, err := newBlockStateStore(dir, "", 30*24*time.Hour, 1); err != nil {
		t.Fatalf("TTL 上限应合法: %v", err)
	}
	for _, capacity := range []int{-1, blockStateCapacityMax + 1} {
		if _, err := newBlockStateStore(dir, "", time.Hour, capacity); err == nil {
			t.Fatalf("容量 %d 应被拒绝", capacity)
		}
	}
}

func TestBlockStateClearBySourceActionAndTarget(t *testing.T) {
	store, _, _ := newTestBlockStore(t, time.Hour, 10)
	if err := store.Record(persistentBlockRecord{
		Product: "claude-code", TargetType: blockTargetTypeSession, SessionID: "s-a", SourceActionID: "act-a",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(persistentBlockRecord{
		Product: "claude-code", TargetType: blockTargetTypeSession, SessionID: "s-b", SourceActionID: "act-b",
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err := store.Clear(blockTargetMatch{SourceActionID: "act-a"})
	if err != nil || cleared != 1 {
		t.Fatalf("按 source_action_id 清除 = %d err=%v", cleared, err)
	}
	cleared, err = store.Clear(blockTargetMatch{TargetType: blockTargetTypeSession, TargetID: "s-b"})
	if err != nil || cleared != 1 {
		t.Fatalf("按目标清除 = %d err=%v", cleared, err)
	}
	records, _ := store.Records()
	if len(records) != 0 {
		t.Fatalf("清除后仍有记录: %+v", records)
	}
	if cleared, err := store.Clear(blockTargetMatch{SourceActionID: "missing"}); err != nil || cleared != 0 {
		t.Fatalf("不存在的目标应清除 0 条: %d err=%v", cleared, err)
	}
}

// --- command-level integration ---

func TestKillSessionCommandWritesPersistentBlock(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordClientSessionPID(t, home, "sess-block", agentruntime.ProductCodex, 68001)
	fakeProcessTable(t, []platform.Process{proc(68001, 1, "codex")})

	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-block",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-block",
		Reason:            "风险会话",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s)，期望 SUCCEEDED", result.Status, result.Reason)
	}
	store, err := app.persistentBlockStore()
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("应写入 1 条持久阻断，实际 %+v", records)
	}
	rec := records[0]
	if rec.TargetType != blockTargetTypeSession || rec.SessionID != "sess-block" ||
		rec.Product != agentruntime.ProductCodex || rec.SourceActionID != "cmd-block" {
		t.Fatalf("阻断记录字段不正确: %+v", rec)
	}
	if !strings.Contains(rec.Reason, "persistent_block") {
		t.Fatalf("reason 必须明确 persistent_block: %q", rec.Reason)
	}
	details := result.Evidence.Details.GetFields()
	if details["persistent_block_state"].GetStringValue() != "recorded" {
		t.Fatalf("evidence persistent_block_state = %q", details["persistent_block_state"].GetStringValue())
	}
}

func TestKillSessionNoProcessDoesNotWriteBlock(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	fakeSessionHomes(t, t.TempDir())
	fakeProcessTable(t, nil)

	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-none",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "missing",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)
	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v，期望 FAILED", result.Status)
	}
	if _, err := os.Stat(filepath.Join(app.config.IdentityDirPath(), blockStateFileName)); !os.IsNotExist(err) {
		t.Fatalf("未终止进程时不得写阻断状态: %v", err)
	}
}

func TestEndpointKillDoesNotWriteSessionBlock(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	fakeProcessTable(t, []platform.Process{proc(68002, 1, "codex")})

	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-endpoint",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)
	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s)，期望 SUCCEEDED", result.Status, result.Reason)
	}
	if _, err := os.Stat(filepath.Join(app.config.IdentityDirPath(), blockStateFileName)); !os.IsNotExist(err) {
		t.Fatalf("endpoint 级 kill 不得写 session 阻断: %v", err)
	}
}

func TestKillAgentCommandWritesAgentBlock(t *testing.T) {
	app, priv := newCommandTestApp(t)
	// 本用例验证实例 ID 映射，不依赖宿主机用户数：默认枚举每个用户 home 时
	// 每个 home 会各写一条记录，这里固定为只覆盖守护进程自己的 home。
	singleHome := false
	app.config.Discovery.EnumerateUserHomes = &singleHome
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	fakeProcessTable(t, []platform.Process{proc(68003, 1, "codex")})

	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-agent-block",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT,
		TargetId:          "inst-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)
	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s)，期望 SUCCEEDED", result.Status, result.Reason)
	}
	store, _ := app.persistentBlockStore()
	records, err := store.Records()
	if err != nil || len(records) != 1 {
		t.Fatalf("agent 阻断记录 = %+v err=%v", records, err)
	}
	if records[0].TargetType != blockTargetTypeAgent || records[0].Product != "codex" {
		t.Fatalf("agent 阻断记录字段不正确: %+v", records[0])
	}
	// 安装 ID 对 helper 不可见，阻断必须落到本机 codex adapter 的原生实例 ID。
	wantInstance := ""
	for _, ad := range app.adapterList() {
		if string(ad.Descriptor().ID) == "codex" {
			home, _ := os.UserHomeDir()
			wantInstance = ad.InstanceID(home)
		}
	}
	if wantInstance == "" || records[0].AgentInstanceID != wantInstance {
		t.Fatalf("agent 实例 ID = %q，期望 %q", records[0].AgentInstanceID, wantInstance)
	}
}

func TestKillBlockPersistenceFailureDowngradesToPartial(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordClientSessionPID(t, home, "sess-fail", agentruntime.ProductCodex, 68004)
	fakeProcessTable(t, []platform.Process{proc(68004, 1, "codex")})

	// 身份目录内的目标文件被目录占用：读取/替换都会失败，但签名公钥仍可读。
	if err := os.Mkdir(filepath.Join(app.config.IdentityDirPath(), blockStateFileName), 0o700); err != nil {
		t.Fatal(err)
	}

	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-block-fail",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-fail",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)
	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
		t.Fatalf("status = %v (%s)，期望 PARTIAL", result.Status, result.Reason)
	}
	if !strings.Contains(result.Reason, "持久阻断") {
		t.Fatalf("reason 必须说明持久阻断失败: %q", result.Reason)
	}
	if got := result.Evidence.Details.GetFields()["persistent_block_state"].GetStringValue(); got != "failed" {
		t.Fatalf("evidence persistent_block_state = %q", got)
	}
}

func TestUnconfiguredIdentitySkipsBlockWithoutFailingKill(t *testing.T) {
	app := newTestApp()
	app.config = config.Config{}
	result := &agentv1.ActionResult{
		Status:   agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED,
		Evidence: &agentv1.ActionEvidence{Details: stringDetails(map[string]string{})},
	}
	app.applyPersistentBlock(result, blockTargetTypeSession, "sess-noconf", []string{"codex"},
		&agentv1.ControlCommand{CommandId: "cmd-noconf"})
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("未配置身份目录不应把终止标成失败: %v", result.Status)
	}
	details := result.Evidence.Details.GetFields()
	if got := details["persistent_block_state"].GetStringValue(); got != "unconfigured" {
		t.Fatalf("evidence persistent_block_state = %q", got)
	}
}

func TestRecoverClearsPersistentBlock(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	home := t.TempDir()
	fakeSessionHomes(t, home)
	recordClientSessionPID(t, home, "sess-recover", agentruntime.ProductCodex, 68006)
	fakeProcessTable(t, []platform.Process{proc(68006, 1, "codex")})

	kill := &agentv1.ControlCommand{
		CommandId:         "cmd-orig",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-recover",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, kill)
	if result := app.handleCommand(kill); result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("kill status = %v (%s)", result.Status, result.Reason)
	}

	recoverCmd := &agentv1.ControlCommand{
		CommandId:  "cmd-recover-block",
		Action:     agentv1.ControlAction_CONTROL_ACTION_RECOVER,
		TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:   "ep-1",
		Parameters: stringDetails(map[string]string{
			"original_action_id": "cmd-orig",
		}),
	}
	signCommandForTest(t, priv, recoverCmd)
	result := app.handleCommand(recoverCmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
		t.Fatalf("recover status = %v (%s)，期望 PARTIAL", result.Status, result.Reason)
	}
	details := result.Evidence.Details.GetFields()
	if got := details["persistent_blocks_cleared"].GetStringValue(); got != "1" {
		t.Fatalf("persistent_blocks_cleared = %q", got)
	}
	if got := details["persistent_block_state"].GetStringValue(); got != "cleared" {
		t.Fatalf("persistent_block_state = %q", got)
	}
	store, _ := app.persistentBlockStore()
	records, err := store.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("恢复后阻断未清除: %+v", records)
	}
}

func TestBlockStateRecordRejectsUnknownTarget(t *testing.T) {
	app := newTestApp()
	app.config = config.Config{State: config.StateConfig{IdentityDir: t.TempDir()}}
	if _, err := app.recordPersistentBlock("weird", "x", []string{""}, &agentv1.ControlCommand{}); err == nil {
		t.Fatal("未知目标类型应被拒绝")
	}
}

func TestPruneBlockRecordsDropsUnusableEntries(t *testing.T) {
	now := time.Now()
	records, expired := pruneBlockRecords([]persistentBlockRecord{
		{TargetType: "session", SessionID: "keep", ExpiresAt: now.Add(time.Hour)},
		{TargetType: "session", SessionID: "", ExpiresAt: now.Add(time.Hour)},
		{TargetType: "agent", AgentInstanceID: "a", ExpiresAt: now.Add(-time.Minute)},
		{TargetType: "unknown", SessionID: "x", ExpiresAt: now.Add(time.Hour)},
	}, now)
	if len(records) != 1 || records[0].SessionID != "keep" {
		t.Fatalf("records = %+v", records)
	}
	if expired != 3 {
		t.Fatalf("expired = %d，期望 3", expired)
	}
}

func TestBlockStateStoreErrorsAreTyped(t *testing.T) {
	store, identityDir, _ := newTestBlockStore(t, time.Hour, 1)
	_ = os.Remove(filepath.Join(identityDir, blockStateFileName))
	if _, err := store.Clear(blockTargetMatch{SourceActionID: "none"}); err != nil {
		t.Fatalf("缺失文件应视为空状态: %v", err)
	}
	if _, err := newBlockStateStore("", "", 0, 0); !errors.Is(err, errBlockStateUnconfigured) {
		t.Fatalf("空身份目录错误类型 = %v", err)
	}
}

// TestVMKillSwitchPersistentBlockE2E 是仅在专用 VM 上运行的端到端验证：
// 真实进程表 + 临时身份目录 + 真实 helper/Hook 子进程。默认跳过；由 VM 验证
// 脚本设置 AXIVOW_VM_* 环境后执行。
func TestVMKillSwitchPersistentBlockE2E(t *testing.T) {
	if os.Getenv("AXIVOW_VM_KILL_E2E") != "1" {
		t.Skip("VM 端到端验证未启用（AXIVOW_VM_KILL_E2E!=1）")
	}
	if runtime.GOOS != "darwin" {
		t.Fatalf("该验证只在 macOS VM 上执行，当前 %s", runtime.GOOS)
	}
	cfgPath := strings.TrimSpace(os.Getenv("AXIVOW_VM_CONFIG"))
	hookBin := strings.TrimSpace(os.Getenv("AXIVOW_VM_HOOK_BIN"))
	sessionID := strings.TrimSpace(os.Getenv("AXIVOW_VM_SESSION"))
	clientPID, err := strconv.Atoi(strings.TrimSpace(os.Getenv("AXIVOW_VM_CLIENT_PID")))
	if cfgPath == "" || hookBin == "" || sessionID == "" || err != nil || clientPID <= 0 {
		t.Fatal("缺少 AXIVOW_VM_CONFIG / AXIVOW_VM_HOOK_BIN / AXIVOW_VM_SESSION / AXIVOW_VM_CLIENT_PID")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("读取配置: %v", err)
	}
	app := New(nil, "vm-e2e", cfg, cfgPath)
	app.endpointID = "ep-vm"
	app.installationID = "inst-vm"

	// 写入测试公钥，用于签名 Kill/Recover 命令；VM 临时身份目录不含真实身份。
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.IdentityDirPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.IdentityDirPath(), "policy_public_key.pem"),
		pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}

	// 真实 session 记录必须已由 fake 客户端进程内的 Hook 写入。
	home, _ := os.UserHomeDir()
	rec, err := agentruntime.LoadSessionPID(filepath.Join(home, ".axivow"), sessionID)
	if err != nil {
		t.Fatalf("未找到会话记录: %v", err)
	}
	if rec.EffectivePIDKind() != agentruntime.PIDKindClient || rec.PID != clientPID {
		t.Fatalf("会话记录未解析到真实客户端: %+v (want pid %d)", rec, clientPID)
	}
	if got := rec.EffectiveProduct(); got == "" {
		t.Fatal("会话记录缺少产品")
	}
	t.Logf("会话记录: product=%s client_pid=%d", rec.EffectiveProduct(), rec.PID)

	kill := &agentv1.ControlCommand{
		CommandId:         "cmd-vm-kill",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          sessionID,
		Reason:            "VM 端到端验证",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, kill)
	result := app.handleCommand(kill)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("session kill 状态 = %v (%s)", result.Status, result.Reason)
	}
	waitProcessGone(t, clientPID)
	t.Logf("进程 %d 已终止", clientPID)

	records, err := mustBlockStore(t, app).Records()
	if err != nil || len(records) != 1 {
		t.Fatalf("持久阻断记录 = %+v err=%v", records, err)
	}
	t.Logf("持久阻断已写入: %+v", records[0])

	afterKill := runVMSyncHook(t, hookBin, cfgPath, sessionID)
	if !strings.Contains(afterKill, "persistent_block") {
		t.Fatalf("终止后的同步 Hook 未被 persistent_block 拒绝: %s", afterKill)
	}
	t.Logf("终止后 Hook 输出: %s", strings.TrimSpace(afterKill))

	recoverCmd := &agentv1.ControlCommand{
		CommandId:  "cmd-vm-recover",
		Action:     agentv1.ControlAction_CONTROL_ACTION_RECOVER,
		TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:   "ep-vm",
		Parameters: stringDetails(map[string]string{
			"original_action_id": "cmd-vm-kill",
		}),
	}
	signCommandForTest(t, priv, recoverCmd)
	recoverResult := app.handleCommand(recoverCmd)
	if recoverResult.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
		t.Fatalf("recover 状态 = %v (%s)", recoverResult.Status, recoverResult.Reason)
	}
	cleared := recoverResult.Evidence.Details.GetFields()["persistent_blocks_cleared"].GetStringValue()
	if cleared != "1" {
		t.Fatalf("persistent_blocks_cleared = %q", cleared)
	}
	t.Logf("恢复证据: %s", recoverResult.Reason)

	afterRecover := runVMSyncHook(t, hookBin, cfgPath, sessionID)
	if strings.Contains(afterRecover, "persistent_block") {
		t.Fatalf("恢复后同步 Hook 仍被持久阻断: %s", afterRecover)
	}
	t.Logf("恢复后 Hook 输出: %s", strings.TrimSpace(afterRecover))
}

func mustBlockStore(t *testing.T, app *App) *blockStateStore {
	t.Helper()
	store, err := app.persistentBlockStore()
	if err != nil {
		t.Fatalf("persistentBlockStore: %v", err)
	}
	return store
}

func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if process, err := os.FindProcess(pid); err != nil || process.Signal(syscall.Signal(0)) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("进程 %d 在 5s 内未退出", pid)
}

func runVMSyncHook(t *testing.T, hookBin, cfgPath, sessionID string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      sessionID,
		"prompt":          "vm persistent block check",
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(hookBin, "hook", "--config", cfgPath, "--agent", "claude-code", "--event", "UserPromptSubmit")
	cmd.Stdin = strings.NewReader(string(payload))
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook 执行失败: %v stderr=%s", err, stderr.String())
	}
	return stdout.String()
}
