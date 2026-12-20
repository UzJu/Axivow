package app

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// signCommandForTest signs commands with the payload version the Agent will
// require. Legacy commands (no v3 field) keep v1/v2; any v3 field triggers the
// v3 payload, with missing v3 bindings filled in so tests focus on behavior.
func signCommandForTest(t *testing.T, priv ed25519.PrivateKey, cmd *agentv1.ControlCommand) {
	t.Helper()
	if commandHasV3Fields(cmd) {
		now := time.Now()
		if cmd.OrganizationId == "" {
			cmd.OrganizationId = "org-test"
		}
		if cmd.InstallationId == "" {
			cmd.InstallationId = "inst-1"
		}
		if cmd.IssuedAtUnixNano == 0 {
			cmd.IssuedAtUnixNano = now.UnixNano()
		}
		if cmd.ExpiresAtUnixNano == 0 {
			cmd.ExpiresAtUnixNano = now.Add(time.Hour).UnixNano()
		}
		if cmd.Nonce == "" {
			cmd.Nonce = "nonce-" + cmd.CommandId
		}
		cmd.ParamsHash = commandParamsHash(cmd.Parameters)
		cmd.KeyId = commandPublicKeyID(priv.Public().(ed25519.PublicKey))
		cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
		return
	}
	params := canonicalCommandParams(cmd)
	var payload []byte
	if params == "" {
		payload = []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
	} else {
		payload = []byte(fmt.Sprintf("axivow-command-v2\n%s\n%d\n%d\n%s\n%d\n%s\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason, params))
	}
	cmd.Signature = ed25519.Sign(priv, payload)
}

// stubAdapterCapabilities replaces the command-time adapter probe. The map is
// keyed by product ID; products absent from the map are not registered.
func stubAdapterCapabilities(t *testing.T, caps map[string][]adapter.Capability) {
	t.Helper()
	prev := commandAdapterCapabilities
	commandAdapterCapabilities = func(_ *App, product string) ([]adapter.Capability, bool) {
		c, ok := caps[strings.ToLower(product)]
		return c, ok
	}
	t.Cleanup(func() { commandAdapterCapabilities = prev })
}

// stubPlatformProcessCapability overrides the platform probe for one state.
func stubPlatformProcessCapability(t *testing.T, state platform.State) {
	t.Helper()
	prev := platformCapabilitiesForOS
	platformCapabilitiesForOS = func(string) []platform.Capability {
		return []platform.Capability{{Name: platform.CapabilityProcessEnumerate, State: state}}
	}
	t.Cleanup(func() { platformCapabilitiesForOS = prev })
}

func TestHandleCommandRejectsUnregisteredProductAsUnsupported(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "not-a-product"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "not-a-product") {
		t.Fatalf("unsupported_reason = %q, want product id", result.UnsupportedReason)
	}
	if result.Evidence == nil || result.Evidence.EvidenceType != "capability_gate" {
		t.Fatalf("evidence = %+v, want capability_gate", result.Evidence)
	}
	if result.DeliveredStatus != agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED {
		t.Fatalf("delivered_status = %v, want NOT_DELIVERED", result.DeliveredStatus)
	}
	if len(*killed) != 0 {
		t.Fatalf("能力校验失败时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandRejectsUnsupportedPlatformCapability(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateUnsupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, platform.CapabilityProcessEnumerate) {
		t.Fatalf("unsupported_reason = %q, want %s", result.UnsupportedReason, platform.CapabilityProcessEnumerate)
	}
	if len(*killed) != 0 {
		t.Fatalf("平台能力不支持时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandSessionKillHonorsAdapterDeclaration(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "kill:session", State: adapter.CapabilityUnsupported, Reason: "hook 进程无可终止会话"}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "kill:session") {
		t.Fatalf("unsupported_reason = %q, want kill:session", result.UnsupportedReason)
	}
	if len(*killed) != 0 {
		t.Fatalf("adapter 声明不支持时不得终止进程：killed=%v", *killed)
	}
}

func TestHandleCommandKillSwitchSupportedPathStillExecutes(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, map[string][]adapter.Capability{
		"codex": {{Name: "hook:PreToolUse", State: adapter.CapabilitySupported}},
	})
	stubPlatformProcessCapability(t, platform.StateSupported)
	killed := fakeProcessTable(t, []platform.Process{proc(88001001, 1, "codex")})
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Parameters:        stringDetails(map[string]string{"product": "codex"}),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED {
		t.Fatalf("status = %v (%s), want SUCCEEDED", result.Status, result.Reason)
	}
	if !reflect.DeepEqual(*killed, []int{88001001}) {
		t.Fatalf("killed = %v, want [88001001]", *killed)
	}
	if result.Evidence == nil || result.Evidence.EvidenceType != "process_signal" {
		t.Fatalf("evidence = %+v, want process_signal", result.Evidence)
	}
}

func TestHandleCommandDeclaredCapabilityMustBeSupportedLocally(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "test",
		ExpiresAtUnixNano:  time.Now().Add(time.Hour).UnixNano(),
		RequiredCapability: "os:process:kill",
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "os:process:kill") {
		t.Fatalf("unsupported_reason = %q, want os:process:kill", result.UnsupportedReason)
	}
}

// TestKillManagedProcessesAcceptsNewlyRegisteredProducts 验证 Kilo/Cline/
// OpenClaw/WorkBuddy/DeepSeek 等已注册产品不再因为静态列表缺失而报“未知产品”。
func TestKillManagedProcessesAcceptsNewlyRegisteredProducts(t *testing.T) {
	fakeProcessTable(t, []platform.Process{proc(88002001, 1, "codex")})
	for _, product := range []string{"kilocode", "cline", "openclaw", "workbuddy", "deepseek-harness"} {
		count, err := newTestApp().killManagedProcesses([]string{product})
		if err != nil {
			t.Fatalf("产品 %s 不应被当作未知产品报错：%v", product, err)
		}
		if count != 0 {
			t.Fatalf("产品 %s 没有已验证 matcher 时不应终止进程，count=%d", product, count)
		}
	}
}

func TestKillSessionUnverifiedRegisteredProductIsExplicitlyUnsupported(t *testing.T) {
	fakeProcessTable(t, nil)
	_, err := newTestApp().killSessionProcess("openclaw", "sess-1")
	if !errors.Is(err, errProductProcessControlUnsupported) {
		t.Fatalf("err = %v, want errProductProcessControlUnsupported", err)
	}
	if !strings.Contains(err.Error(), "openclaw") {
		t.Fatalf("err = %v, want product id", err)
	}
}

func TestHandleCommandNonKillSessionTargetIsRejected(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateSupported)
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION,
		TargetId:          "sess-1",
		Reason:            "test",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, "端点级目标") {
		t.Fatalf("unsupported_reason = %q, want 端点级目标", result.UnsupportedReason)
	}
}

// TestHandleCommandDeclaredCapabilityDoesNotBypassIntrinsicRequirement 验证命令
// 自带的 required_capability（尚未纳入签名）不能替代动作本身需要的平台能力。
func TestHandleCommandDeclaredCapabilityDoesNotBypassIntrinsicRequirement(t *testing.T) {
	app, priv := newCommandTestApp(t)
	stubAdapterCapabilities(t, nil)
	stubPlatformProcessCapability(t, platform.StateUnsupported)
	killed := fakeProcessTable(t, nil)
	cmd := &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "test",
		ExpiresAtUnixNano:  time.Now().Add(time.Hour).UnixNano(),
		RequiredCapability: localCapabilityAgentUninstall,
	}
	signCommandForTest(t, priv, cmd)

	result := app.handleCommand(cmd)
	if result.Status != agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED {
		t.Fatalf("status = %v, want UNSUPPORTED", result.Status)
	}
	if !strings.Contains(result.UnsupportedReason, platform.CapabilityProcessEnumerate) {
		t.Fatalf("unsupported_reason = %q, want %s", result.UnsupportedReason, platform.CapabilityProcessEnumerate)
	}
	if len(*killed) != 0 {
		t.Fatalf("不得终止进程：killed=%v", *killed)
	}
}

func newV3TestCommand(priv ed25519.PrivateKey, params map[string]string) *agentv1.ControlCommand {
	cmd := &agentv1.ControlCommand{
		CommandId:         "cmd-v3-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_RECOVER,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "test",
		Parameters:        stringDetails(params),
		OrganizationId:    "org-test",
		InstallationId:    "inst-1",
		IssuedAtUnixNano:  time.Now().UnixNano(),
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		Nonce:             "nonce-v3-1",
		KeyId:             commandPublicKeyID(priv.Public().(ed25519.PublicKey)),
	}
	cmd.ParamsHash = commandParamsHash(cmd.Parameters)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	return cmd
}

func TestVerifyCommandSignatureV3AcceptsBoundCommand(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
	if err := app.verifyCommandSignature(cmd); err != nil {
		t.Fatalf("verifyCommandSignature: %v", err)
	}
	if err := app.verifyCommandWindow(cmd); err != nil {
		t.Fatalf("verifyCommandWindow: %v", err)
	}
}

func TestVerifyCommandSignatureV3RejectsTamperedField(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cases := []struct {
		name   string
		mutate func(*agentv1.ControlCommand)
	}{
		{"target", func(c *agentv1.ControlCommand) { c.TargetId = "ep-2" }},
		{"organization", func(c *agentv1.ControlCommand) { c.OrganizationId = "org-other" }},
		{"reason", func(c *agentv1.ControlCommand) { c.Reason = "changed" }},
		{"parameters", func(c *agentv1.ControlCommand) { c.Parameters = stringDetails(map[string]string{"scope": "x"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
			tc.mutate(cmd)
			if err := app.verifyCommandSignature(cmd); err == nil {
				t.Fatalf("篡改 %s 后签名校验必须失败", tc.name)
			}
		})
	}
}

func TestVerifyCommandSignatureV3RejectsParamsHashMismatch(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, map[string]string{"scope": "test"})
	// A correctly signed command whose params_hash does not describe its
	// parameters must still be rejected.
	cmd.ParamsHash = strings.Repeat("0", 64)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "参数哈希") {
		t.Fatalf("err = %v, want 参数哈希不匹配", err)
	}
}

func TestVerifyCommandSignatureV3RejectsUnknownKeyID(t *testing.T) {
	app, priv := newCommandTestApp(t)
	cmd := newV3TestCommand(priv, nil)
	cmd.KeyId = strings.Repeat("f", 64)
	cmd.Signature = ed25519.Sign(priv, commandSignPayloadV3(cmd))
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "key_id") {
		t.Fatalf("err = %v, want key_id 不匹配", err)
	}
}

func TestVerifyCommandSignatureV3RejectsOrganizationMismatch(t *testing.T) {
	app, priv := newCommandTestApp(t)
	if err := os.WriteFile(filepath.Join(app.config.IdentityDirPath(), "organization.id"), []byte("org-local"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newV3TestCommand(priv, nil)
	if err := app.verifyCommandSignature(cmd); err == nil || !strings.Contains(err.Error(), "组织") {
		t.Fatalf("err = %v, want 组织不一致", err)
	}
}

func TestVerifyCommandWindowRejectsExpiredAndFutureCommands(t *testing.T) {
	app, priv := newCommandTestApp(t)

	expired := newV3TestCommand(priv, nil)
	expired.IssuedAtUnixNano = time.Now().Add(-2 * time.Hour).UnixNano()
	expired.ExpiresAtUnixNano = time.Now().Add(-time.Hour).UnixNano()
	expired.Signature = ed25519.Sign(priv, commandSignPayloadV3(expired))
	if err := app.verifyCommandWindow(expired); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("err = %v, want 已过期", err)
	}
	if err := app.verifyCommandSignature(expired); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("verifyCommandSignature err = %v, want 已过期", err)
	}

	future := newV3TestCommand(priv, nil)
	future.IssuedAtUnixNano = time.Now().Add(10 * time.Minute).UnixNano()
	future.ExpiresAtUnixNano = time.Now().Add(time.Hour).UnixNano()
	future.Signature = ed25519.Sign(priv, commandSignPayloadV3(future))
	if err := app.verifyCommandWindow(future); err == nil || !strings.Contains(err.Error(), "未来") {
		t.Fatalf("err = %v, want 签发时间在未来", err)
	}
}
