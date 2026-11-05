package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

func fakeRecoverHomes(t *testing.T, homes ...string) {
	t.Helper()
	previous := recoverHomes
	recoverHomes = func(*App) []string { return homes }
	t.Cleanup(func() { recoverHomes = previous })
}

func recoverCommand(params map[string]string) *agentv1.ControlCommand {
	fields := make(map[string]*structpb.Value, len(params))
	for key, value := range params {
		fields[key] = structpb.NewStringValue(value)
	}
	return &agentv1.ControlCommand{
		CommandId:  "cmd-recover-1",
		Action:     agentv1.ControlAction_CONTROL_ACTION_RECOVER,
		TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:   "ep-1",
		Parameters: &structpb.Struct{Fields: fields},
	}
}

func writeJudgmentRiskCache(t *testing.T, home string) string {
	t.Helper()
	dir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, judgmentRiskCacheName)
	if err := os.WriteFile(path, []byte(`{"scores":{"s-risk":90}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRecoverCommandMissingOriginalActionIDFails(t *testing.T) {
	fakeRecoverHomes(t, t.TempDir())
	app := newTestApp()
	result := app.executeCommand(recoverCommand(nil), &agentv1.ActionResult{})
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_FAILED {
		t.Fatalf("status = %v，期望 FAILED", result.Status)
	}
	if !strings.Contains(result.Reason, "original_action_id") {
		t.Fatalf("reason = %q", result.Reason)
	}
	if result.Status == agentv1.ActionStatus_ACTION_STATUS_RECOVERED {
		t.Fatal("缺少参数不得返回 RECOVERED")
	}
}

func TestRecoverCommandClearsSoftStateAndReportsPartial(t *testing.T) {
	home := t.TempDir()
	fakeRecoverHomes(t, home)
	cachePath := writeJudgmentRiskCache(t, home)
	otherHome := t.TempDir()

	app := newTestApp()
	result := app.executeCommand(recoverCommand(map[string]string{
		"original_action_id":   "act-orig",
		"original_target_type": "endpoint",
		"original_target_id":   "ep-1",
	}), &agentv1.ActionResult{})

	if result.Status == agentv1.ActionStatus_ACTION_STATUS_RECOVERED {
		t.Fatal("Agent 不得直接返回 RECOVERED")
	}
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_PARTIAL || !result.Partial {
		t.Fatalf("status = %v partial=%v，期望 PARTIAL", result.Status, result.Partial)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("judgment-risk.json 未清理: %v", err)
	}
	if !strings.Contains(result.Reason, "需用户重启") || !strings.Contains(result.Reason, "未宣称完整恢复") {
		t.Fatalf("reason = %q，必须明确进程需用户重启", result.Reason)
	}
	if result.EffectStatus != agentv1.EffectStatus_EFFECT_STATUS_PARTIAL {
		t.Fatalf("effect = %v，期望 PARTIAL", result.EffectStatus)
	}
	if result.Evidence == nil || result.Evidence.Verified {
		t.Fatalf("evidence = %+v，verified 必须为 false", result.Evidence)
	}
	details := result.Evidence.Details.GetFields()
	if details["recovery_scope"].GetStringValue() != "soft_state" {
		t.Fatalf("recovery_scope = %q", details["recovery_scope"].GetStringValue())
	}
	if details["original_action_id"].GetStringValue() != "act-orig" {
		t.Fatalf("original_action_id = %q", details["original_action_id"].GetStringValue())
	}
	if details["risk_cache_cleared"].GetStringValue() != "1" {
		t.Fatalf("risk_cache_cleared = %q", details["risk_cache_cleared"].GetStringValue())
	}
	if details["verified"].GetStringValue() != "false" {
		t.Fatalf("verified detail = %q", details["verified"].GetStringValue())
	}
	if _, err := os.Stat(filepath.Join(otherHome, ".axivow")); !os.IsNotExist(err) {
		t.Fatalf("不应在其他 home 创建目录: %v", err)
	}
}

func TestRecoverCommandWithoutRecoverableStateIsUnsupported(t *testing.T) {
	fakeRecoverHomes(t, t.TempDir(), t.TempDir())
	app := newTestApp()
	result := app.executeCommand(recoverCommand(map[string]string{
		"original_action_id": "act-orig",
	}), &agentv1.ActionResult{})

	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v，期望 UNSUPPORTED", result.Status)
	}
	if strings.TrimSpace(result.UnsupportedReason) == "" {
		t.Fatal("UNSUPPORTED 必须给出 unsupported_reason")
	}
	if result.EffectStatus == agentv1.EffectStatus_EFFECT_STATUS_EXECUTED_UNVERIFIED {
		t.Fatal("无可恢复状态不得声称已执行")
	}
	if result.Evidence == nil || result.Evidence.Details.GetFields()["risk_cache_cleared"].GetStringValue() != "0" {
		t.Fatalf("evidence = %+v", result.Evidence)
	}
	if result.Status == agentv1.ActionStatus_ACTION_STATUS_RECOVERED {
		t.Fatal("不得返回假 RECOVERED")
	}
}

func TestRecoverCommandKeepsCommandJournalForIdempotency(t *testing.T) {
	home := t.TempDir()
	fakeRecoverHomes(t, home)
	writeJudgmentRiskCache(t, home)
	// The journal lives under the policy cache directory; a recover command
	// must not delete it, otherwise a duplicate command could re-execute.
	app := newTestApp()
	journalPath := filepath.Join(t.TempDir(), "commands.json")
	app.config.State.PolicyCacheFile = journalPath
	if err := os.WriteFile(journalPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	app.executeCommand(recoverCommand(map[string]string{"original_action_id": "act-orig"}), &agentv1.ActionResult{})
	if _, err := os.Stat(journalPath); err != nil {
		t.Fatalf("命令日志不应被恢复命令删除: %v", err)
	}
}
