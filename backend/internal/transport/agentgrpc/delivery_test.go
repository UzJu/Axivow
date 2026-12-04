package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// KeyID lets the shared test signer (declared in helpers_test.go) satisfy the
// v3 keyIDSigner contract without editing that shared helper file.
func (s *testSigner) KeyID() string {
	sum := sha256.Sum256(s.priv.Public().(ed25519.PublicKey))
	return hex.EncodeToString(sum[:])
}

// deliveryRuntimeStore is a local fake for the delivery gate tests. It is kept
// separate from helpers_test.go so concurrent work on that file cannot change
// these assertions.
type deliveryRuntimeStore struct {
	runtime.Store
	mu        sync.Mutex
	pending   []runtime.Action
	delivered []string
}

func (f *deliveryRuntimeStore) BindUninstallDispatch(_ context.Context, _, _, endpoint, installation, tokenHash string) (bool, error) {
	return endpoint == "ep-1" && installation == endpointInst().InstallationID && tokenHash == "fixture-hash", nil
}

func (f *deliveryRuntimeStore) PendingActionsForEndpoint(_ context.Context, _, _ string) ([]runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]runtime.Action(nil), f.pending...), nil
}

func (f *deliveryRuntimeStore) MarkActionDelivered(_ context.Context, _, actionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, actionID)
	remaining := f.pending[:0]
	for _, a := range f.pending {
		if a.ID != actionID {
			remaining = append(remaining, a)
		}
	}
	f.pending = remaining
	return nil
}

func (f *deliveryRuntimeStore) deliveredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.delivered...)
}

// RemainingBatchActions mirrors the production store: siblings still pending in
// the same batch keep the shared approval grant alive.
func (f *deliveryRuntimeStore) RemainingBatchActions(_ context.Context, _, batchID, excludeActionID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, a := range f.pending {
		if a.ParentBatchID == batchID && a.ID != excludeActionID {
			count++
		}
	}
	return count, nil
}

func (f *deliveryRuntimeStore) stillPending(actionID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.pending {
		if a.ID == actionID {
			return true
		}
	}
	return false
}

// deliveryInventoryStore serves one endpoint's persisted capability matrix.
type deliveryInventoryStore struct {
	inventory.Store
	mu        sync.Mutex
	endpoints map[string]inventory.Endpoint
	lookups   []string
}

func (f *deliveryInventoryStore) GetEndpoint(_ context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = append(f.lookups, orgID+"/"+endpointID)
	ep, ok := f.endpoints[orgID+"/"+endpointID]
	if !ok {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return ep, nil
}

func deliveryTestServer(t *testing.T, actions []runtime.Action, caps []inventory.Capability) (*Server, *deliveryRuntimeStore, *fakeStream) {
	t.Helper()
	return deliveryTestServerWithApprovals(t, actions, caps, nil)
}

func deliveryTestServerWithApprovals(t *testing.T, actions []runtime.Action, caps []inventory.Capability, approvals approval.Service) (*Server, *deliveryRuntimeStore, *fakeStream) {
	t.Helper()
	actions = append([]runtime.Action(nil), actions...)
	store := &deliveryRuntimeStore{pending: actions}
	inv := &deliveryInventoryStore{endpoints: map[string]inventory.Endpoint{
		"org-1/ep-1": {ID: "ep-1", OrganizationID: "org-1", Capabilities: caps},
	}}
	signer, _ := newTestSigner(t)
	opts := []Option{}
	if approvals != nil {
		opts = append(opts, WithApprovals(approvals))
	}
	srv := NewServer(nil, inv, nil, nil, store, signer, opts...)
	stream := &fakeStream{ctx: context.Background()}
	return srv, store, stream
}

func killSwitchAction() runtime.Action {
	return runtime.Action{
		ID:             "cmd-1",
		OrganizationID: "org-1",
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "ep-1",
		Status:         runtime.ActionRequested,
		Parameters:     map[string]string{"product": "claude-code"},
	}
}

func supportedProcessCapability() []inventory.Capability {
	return []inventory.Capability{{
		AgentProduct: "claude-code",
		Capability:   capabilityProcessEnumerate,
		State:        "supported",
	}}
}

func TestDeliverPendingSendsWhenCapabilitySupported(t *testing.T) {
	srv, store, stream := deliveryTestServer(t, []runtime.Action{killSwitchAction()}, supportedProcessCapability())
	out := &sendQueue{stream: stream}
	if err := srv.deliverPending(context.Background(), out, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	cmd := frames[0].GetCommand()
	if cmd == nil {
		t.Fatalf("frame = %+v, want ControlCommand", frames[0])
	}
	if cmd.OrganizationId != "org-1" || cmd.InstallationId != "inst-1" {
		t.Fatalf("organization/installation = %q/%q", cmd.OrganizationId, cmd.InstallationId)
	}
	if cmd.Product != "claude-code" || cmd.RequiredCapability != capabilityProcessEnumerate {
		t.Fatalf("product/required_capability = %q/%q", cmd.Product, cmd.RequiredCapability)
	}
	if cmd.IssuedAtUnixNano <= 0 || cmd.Nonce == "" {
		t.Fatalf("issued_at/nonce = %d/%q", cmd.IssuedAtUnixNano, cmd.Nonce)
	}
	if cmd.KeyId == "" || cmd.KeyId != srv.signer.(*testSigner).KeyID() {
		t.Fatalf("key_id = %q, want signer fingerprint %q", cmd.KeyId, srv.signer.(*testSigner).KeyID())
	}
	if cmd.ParamsHash != commandParamsHash(cmd.Parameters) {
		t.Fatalf("params_hash = %q, want hash of canonical parameters", cmd.ParamsHash)
	}
	if cmd.ApprovalId != "" {
		t.Fatalf("没有审批 grant 时 approval_id 必须为空，got %q", cmd.ApprovalId)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-1" {
		t.Fatalf("delivered = %v, want [cmd-1]", got)
	}
}

func TestDeliverPendingFillsApprovalIDOnlyWhenGrantExists(t *testing.T) {
	action := killSwitchAction()
	action.ApprovalGrantID = "grant-1"
	srv, _, stream := deliveryTestServer(t, []runtime.Action{action}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	cmd := stream.sentFrames()[0].GetCommand()
	if cmd == nil || cmd.ApprovalId != "grant-1" {
		t.Fatalf("approval_id = %+v, want grant-1", cmd)
	}
}

func TestDeliverPendingSignsV3(t *testing.T) {
	srv, _, stream := deliveryTestServer(t, []runtime.Action{killSwitchAction()}, supportedProcessCapability())
	signer := srv.signer.(*testSigner)
	pub := signer.priv.Public().(ed25519.PublicKey)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	cmd := stream.sentFrames()[0].GetCommand()
	if cmd == nil {
		t.Fatal("want ControlCommand")
	}
	payload := commandSignPayload(cmd)
	if !strings.HasPrefix(string(payload), "axivow-command-v3\n") {
		t.Fatalf("设置了 v3 字段的命令必须使用 v3 payload: %q", payload)
	}
	if !ed25519.Verify(pub, payload, cmd.Signature) {
		t.Fatal("v3 签名必须可由对应公钥验证")
	}
}

// keylessSigner implements PolicySigner but cannot publish a key fingerprint.
type keylessSigner struct {
	priv ed25519.PrivateKey
}

func (s *keylessSigner) Sign(data []byte) []byte { return ed25519.Sign(s.priv, data) }
func (s *keylessSigner) PublicKeyPEM() []byte    { return nil }

func TestDeliverPendingWithholdsWhenSignerLacksKeyID(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	store := &deliveryRuntimeStore{pending: []runtime.Action{killSwitchAction()}}
	inv := &deliveryInventoryStore{endpoints: map[string]inventory.Endpoint{
		"org-1/ep-1": {ID: "ep-1", OrganizationID: "org-1", Capabilities: supportedProcessCapability()},
	}}
	srv := NewServer(nil, inv, nil, nil, store, &keylessSigner{priv: priv})
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("无法确定 key_id 时不得签发 v3 命令，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("未签发时不得标记已投递，delivered = %v", delivered)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("动作应保持 pending")
	}
}

func TestDeliverPendingWithholdsWhenCapabilityNotSupported(t *testing.T) {
	cases := []struct {
		name string
		caps []inventory.Capability
	}{
		{name: "unknown state", caps: []inventory.Capability{{AgentProduct: "claude-code", Capability: capabilityProcessEnumerate, State: "unknown"}}},
		{name: "unsupported state", caps: []inventory.Capability{{AgentProduct: "claude-code", Capability: capabilityProcessEnumerate, State: "unsupported"}}},
		{name: "pending review", caps: []inventory.Capability{{AgentProduct: "claude-code", Capability: capabilityProcessEnumerate, State: "pending_review"}}},
		{name: "permission denied", caps: []inventory.Capability{{AgentProduct: "claude-code", Capability: capabilityProcessEnumerate, State: "permission_denied"}}},
		{name: "other product only", caps: []inventory.Capability{{AgentProduct: "codex", Capability: capabilityProcessEnumerate, State: "supported"}}},
		{name: "empty matrix"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, store, stream := deliveryTestServer(t, []runtime.Action{killSwitchAction()}, tc.caps)
			if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if frames := stream.sentFrames(); len(frames) != 0 {
				t.Fatalf("能力不满足时不得发送命令，frames = %+v", frames)
			}
			if delivered := store.deliveredIDs(); len(delivered) != 0 {
				t.Fatalf("能力不满足时不得标记已投递，delivered = %v", delivered)
			}
			if !store.stillPending("cmd-1") {
				t.Fatal("动作应保持 pending，等待能力上报后再投递")
			}
		})
	}
}

func TestCapabilityGateMapping(t *testing.T) {
	cases := []struct {
		action runtime.Action
		want   string
	}{
		{runtime.Action{Type: "kill_switch", TargetType: "endpoint"}, capabilityProcessEnumerate},
		{runtime.Action{Type: "kill_switch", TargetType: "agent"}, capabilityProcessEnumerate},
		{runtime.Action{Type: "kill_switch", TargetType: "session"}, capabilityKillSession},
		{runtime.Action{Type: "uninstall"}, capabilityAgentUninstall},
		{runtime.Action{Type: "scan"}, capabilityAgentScan},
		{runtime.Action{Type: "skill_quarantine"}, capabilitySkillQuarantine},
		{runtime.Action{Type: "skill_delete"}, capabilitySkillDelete},
		{runtime.Action{Type: "skill_restore"}, capabilitySkillRestore},
		{runtime.Action{Type: "upgrade"}, capabilityAgentUpgrade},
		{runtime.Action{Type: "recover"}, ""},
		// An explicit capability stored on the action always wins.
		{runtime.Action{Type: "scan", RequiredCapability: "custom:cap"}, "custom:cap"},
	}
	for _, tc := range cases {
		got, ok := requiredCapabilityFor(tc.action)
		if !ok || got != tc.want {
			t.Fatalf("requiredCapabilityFor(%s/%s) = %q,%v want %q,true", tc.action.Type, tc.action.TargetType, got, ok, tc.want)
		}
	}
	if _, ok := requiredCapabilityFor(runtime.Action{Type: "mystery"}); ok {
		t.Fatal("未知动作类型不应有默认能力映射")
	}
}

func TestCapabilityGateRejectsNonSupportedStates(t *testing.T) {
	gate, ok := newCapabilityGate(killSwitchAction())
	if !ok {
		t.Fatal("kill_switch 应要求能力")
	}
	cases := []struct {
		name string
		caps []inventory.Capability
		want string
	}{
		{
			name: "unknown",
			caps: []inventory.Capability{{AgentProduct: "claude-code", Capability: capabilityProcessEnumerate, State: "unknown", Reason: "未探测"}},
			want: "unknown",
		},
		{
			name: "missing",
			caps: nil,
			want: "未上报",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed, reason := gate.allows(tc.caps)
			if allowed {
				t.Fatal("不应允许")
			}
			if !strings.Contains(reason, tc.want) {
				t.Fatalf("reason = %q, want contains %q", reason, tc.want)
			}
		})
	}
}

func TestDeliverPendingWithholdsUnknownTargetType(t *testing.T) {
	action := killSwitchAction()
	action.TargetType = "device"
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("未知目标类型不得发送，frames = %+v", frames)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("未知目标类型应保持 pending 并记录原因，不得静默丢弃")
	}
}

func supportedSessionCapability(product string) []inventory.Capability {
	return []inventory.Capability{{
		AgentProduct: product,
		Capability:   capabilityKillSession,
		State:        "supported",
	}}
}

func sessionKillAction() runtime.Action {
	return runtime.Action{
		ID:             "cmd-session",
		OrganizationID: "org-1",
		Type:           "kill_switch",
		TargetType:     "session",
		// Persisted target id is the Control Plane's internal session UUID; the
		// Agent must only receive the product-native session id.
		TargetID: "internal-session-uuid",
		Status:   runtime.ActionRequested,
		Parameters: map[string]string{
			"product":           "claude-code",
			"native_session_id": "native-session-123",
		},
	}
}

func TestDeliverPendingSessionTargetUsesNativeSessionAndKillSessionAction(t *testing.T) {
	srv, store, stream := deliveryTestServer(t, []runtime.Action{sessionKillAction()}, supportedSessionCapability("claude-code"))
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	cmd := frames[0].GetCommand()
	if cmd == nil {
		t.Fatalf("frame = %+v, want ControlCommand", frames[0])
	}
	if cmd.Action != agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION {
		t.Fatalf("action = %v, want KILL_SESSION", cmd.Action)
	}
	if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
		t.Fatalf("target_type = %v, want SESSION", cmd.TargetType)
	}
	if cmd.TargetId != "native-session-123" {
		t.Fatalf("target_id = %q, want native session id", cmd.TargetId)
	}
	if cmd.Product != "claude-code" || cmd.RequiredCapability != capabilityKillSession {
		t.Fatalf("product/required_capability = %q/%q", cmd.Product, cmd.RequiredCapability)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-session" {
		t.Fatalf("delivered = %v", got)
	}
}

func TestDeliverPendingSessionTargetWithoutNativeIDStaysPending(t *testing.T) {
	action := sessionKillAction()
	action.Parameters = map[string]string{"product": "claude-code"}
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, supportedSessionCapability("claude-code"))
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("缺少 native_session_id 时不得发送内部 UUID，frames = %+v", frames)
	}
	if !store.stillPending("cmd-session") {
		t.Fatal("缺少 native_session_id 的动作应保持 pending")
	}
}

func agentKillAction() runtime.Action {
	return runtime.Action{
		ID:             "cmd-agent",
		OrganizationID: "org-1",
		Type:           "kill_switch",
		TargetType:     "agent",
		TargetID:       "inst-1",
		Status:         runtime.ActionRequested,
		Parameters:     map[string]string{"product": "claude-code"},
	}
}

func TestDeliverPendingAgentTargetUsesKillAgentAction(t *testing.T) {
	srv, store, stream := deliveryTestServer(t, []runtime.Action{agentKillAction()}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	cmd := frames[0].GetCommand()
	if cmd == nil {
		t.Fatalf("frame = %+v, want ControlCommand", frames[0])
	}
	if cmd.Action != agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT {
		t.Fatalf("action = %v, want KILL_AGENT", cmd.Action)
	}
	if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT || cmd.TargetId != "inst-1" {
		t.Fatalf("target = %v/%q, want AGENT/inst-1", cmd.TargetType, cmd.TargetId)
	}
	if cmd.RequiredCapability != capabilityProcessEnumerate {
		t.Fatalf("required_capability = %q", cmd.RequiredCapability)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-agent" {
		t.Fatalf("delivered = %v", got)
	}
}

func TestDeliverPendingWithholdsUnknownActionType(t *testing.T) {
	action := runtime.Action{ID: "cmd-1", OrganizationID: "org-1", Type: "mystery", TargetType: "endpoint", TargetID: "ep-1"}
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("未知动作类型不得发送，frames = %+v", frames)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("未知动作应保持 pending")
	}
}

func TestDeliverPendingCrossOrganizationIsolation(t *testing.T) {
	action := killSwitchAction()
	action.OrganizationID = "org-2"
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("跨组织动作不得发送，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("跨组织动作不得标记已投递，delivered = %v", delivered)
	}
}

// TestDeliverPendingLegacyInventoryFallsBack pins the compatibility path for
// capability-unaware stores: the legacy delivery behavior is preserved without
// inventing or assuming capabilities.
func TestDeliverPendingLegacyInventoryFallsBack(t *testing.T) {
	store := &deliveryRuntimeStore{pending: []runtime.Action{killSwitchAction()}}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 1 {
		t.Fatalf("旧版库存适配路径应保持既有投递行为，frames = %+v", frames)
	}
}

func TestDeliverPendingStorageErrorKeepsActionPending(t *testing.T) {
	store := &deliveryRuntimeStore{pending: []runtime.Action{killSwitchAction()}}
	srv := NewServer(nil, &errorEndpointStore{}, nil, nil, store, nil)
	stream := &fakeStream{ctx: context.Background()}
	err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64")
	if err == nil {
		t.Fatal("存储错误必须返回，不能静默投递")
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("存储错误时不得发送，frames = %+v", frames)
	}
}

type errorEndpointStore struct {
	inventory.Store
}

func (errorEndpointStore) GetEndpoint(context.Context, string, string) (inventory.Endpoint, error) {
	return inventory.Endpoint{}, errors.New("database unavailable")
}

// TestCommandSignPayloadSelectsVersion protects the compatibility contract:
// commands without v3 fields keep v1/v2, any v3 field switches to v3.
func TestCommandSignPayloadSelectsVersion(t *testing.T) {
	legacy := &agentv1.ControlCommand{
		CommandId:         "cmd-1",
		Action:            agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:        agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:          "ep-1",
		Reason:            "scan",
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	if !strings.HasPrefix(string(commandSignPayload(legacy)), "axivow-command\n") {
		t.Fatalf("无参数且无 v3 字段的命令必须使用 v1 payload：%q", commandSignPayload(legacy))
	}
	legacy.Parameters = actionParametersStruct(map[string]string{"product": "claude-code"})
	v2Payload := commandSignPayload(legacy)
	if !strings.HasPrefix(string(v2Payload), "axivow-command-v2\n") {
		t.Fatalf("带参数的旧命令必须使用 v2 payload：%q", v2Payload)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(priv, v2Payload)
	if !ed25519.Verify(priv.Public().(ed25519.PublicKey), commandSignPayload(legacy), signature) {
		t.Fatal("旧 v2 命令签名必须仍可验证")
	}
	legacy.Nonce = "nonce-1"
	if !strings.HasPrefix(string(commandSignPayload(legacy)), "axivow-command-v3\n") {
		t.Fatalf("任一 v3 字段存在时必须使用 v3 payload：%q", commandSignPayload(legacy))
	}
}

func newDeliveryV3Command(keyID string) *agentv1.ControlCommand {
	params := actionParametersStruct(map[string]string{"b": "2", "a": "1"})
	return &agentv1.ControlCommand{
		CommandId:          "cmd-1",
		Action:             agentv1.ControlAction_CONTROL_ACTION_SCAN,
		TargetType:         agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
		TargetId:           "ep-1",
		Reason:             "scan",
		ExpiresAtUnixNano:  2_000,
		Parameters:         params,
		OrganizationId:     "org-1",
		InstallationId:     "inst-1",
		Product:            "claude-code",
		IssuedAtUnixNano:   1_000,
		Nonce:              "nonce-1",
		ApprovalId:         "grant-1",
		ParamsHash:         commandParamsHash(params),
		RequiredCapability: capabilityAgentScan,
		KeyId:              keyID,
	}
}

// TestCommandPayloadV3BindsEveryField mutates one bound field at a time and
// requires the original signature to fail, so target, scope, validity window,
// approval binding, capability and parameters cannot be swapped independently.
func TestCommandPayloadV3BindsEveryField(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	keyID := hex.EncodeToString(sha256Sum(pub))
	signature := ed25519.Sign(priv, commandSignPayloadV3(newDeliveryV3Command(keyID)))

	mutations := []struct {
		name   string
		mutate func(*agentv1.ControlCommand)
	}{
		{"organization_id", func(c *agentv1.ControlCommand) { c.OrganizationId = "org-2" }},
		{"installation_id", func(c *agentv1.ControlCommand) { c.InstallationId = "inst-2" }},
		{"command_id", func(c *agentv1.ControlCommand) { c.CommandId = "cmd-2" }},
		{"action", func(c *agentv1.ControlCommand) { c.Action = agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH }},
		{"target_type", func(c *agentv1.ControlCommand) { c.TargetType = agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION }},
		{"target_id", func(c *agentv1.ControlCommand) { c.TargetId = "ep-2" }},
		{"product", func(c *agentv1.ControlCommand) { c.Product = "codex" }},
		{"issued_at", func(c *agentv1.ControlCommand) { c.IssuedAtUnixNano++ }},
		{"expires_at", func(c *agentv1.ControlCommand) { c.ExpiresAtUnixNano++ }},
		{"nonce", func(c *agentv1.ControlCommand) { c.Nonce = "nonce-2" }},
		{"approval_id", func(c *agentv1.ControlCommand) { c.ApprovalId = "" }},
		{"params_hash", func(c *agentv1.ControlCommand) { c.ParamsHash = strings.Repeat("0", 64) }},
		{"required_capability", func(c *agentv1.ControlCommand) { c.RequiredCapability = capabilityProcessEnumerate }},
		{"key_id", func(c *agentv1.ControlCommand) { c.KeyId = strings.Repeat("f", 64) }},
		{"reason", func(c *agentv1.ControlCommand) { c.Reason = "other" }},
		{"parameters", func(c *agentv1.ControlCommand) {
			c.Parameters = actionParametersStruct(map[string]string{"b": "2", "a": "x"})
		}},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newDeliveryV3Command(keyID)
			tc.mutate(cmd)
			if ed25519.Verify(pub, commandSignPayloadV3(cmd), signature) {
				t.Fatalf("篡改 %s 后签名仍然通过", tc.name)
			}
		})
	}
}

func sha256Sum(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

func TestCommandParamsHashUsesCanonicalJSON(t *testing.T) {
	params := actionParametersStruct(map[string]string{"z": "last", "a": "first"})
	if got := canonicalCommandParametersJSON(params); got != `{"a":"first","z":"last"}` {
		t.Fatalf("canonical JSON = %q", got)
	}
	sum := sha256.Sum256([]byte(`{"a":"first","z":"last"}`))
	if got, want := commandParamsHash(params), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("params_hash = %q, want %q", got, want)
	}
	if got := canonicalCommandParametersJSON(nil); got != "{}" {
		t.Fatalf("空参数 canonical JSON = %q, want {}", got)
	}
}

func TestCommandNonceStableForSameCommandAndUniqueAcrossCommands(t *testing.T) {
	base := runtime.Action{ID: "cmd-1", IntentHash: "intent-1"}
	if first, second := commandNonce(base), commandNonce(base); first != second || first == "" {
		t.Fatalf("同一命令 nonce 必须稳定：%q vs %q", first, second)
	}
	sameExpiry := base
	deadline := time.Unix(1_700_000_000, 0)
	sameExpiry.ExpiresAt = &deadline
	again := base
	again.ExpiresAt = &deadline
	if commandNonce(sameExpiry) != commandNonce(again) {
		t.Fatal("相同 id/intent/expires_at 的 nonce 必须一致")
	}
	otherID := base
	otherID.ID = "cmd-2"
	otherIntent := base
	otherIntent.IntentHash = "intent-2"
	if commandNonce(otherID) == commandNonce(base) || commandNonce(otherIntent) == commandNonce(base) {
		t.Fatal("不同命令不得共享 nonce")
	}
}

// approvalCall records one ValidateGrant/ConsumeGrant invocation.
type approvalCall struct {
	orgID      string
	grantID    string
	paramsHash string
}

// fakeApprovalService implements just the grant methods the delivery gate
// uses. Errors are injected per test to model expired/revoked/mismatched
// grants without touching a database.
type fakeApprovalService struct {
	approval.Service
	mu           sync.Mutex
	validateErr  error
	consumeErr   error
	validations  []approvalCall
	consumptions []approvalCall
}

func (f *fakeApprovalService) ValidateGrant(_ context.Context, orgID, grantID, paramsHash string) (approval.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.validations = append(f.validations, approvalCall{orgID: orgID, grantID: grantID, paramsHash: paramsHash})
	if f.validateErr != nil {
		return approval.Grant{}, f.validateErr
	}
	return approval.Grant{ID: grantID, OrganizationID: orgID, ParamsHash: paramsHash}, nil
}

func (f *fakeApprovalService) ConsumeGrant(_ context.Context, orgID, grantID, paramsHash string) (approval.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consumptions = append(f.consumptions, approvalCall{orgID: orgID, grantID: grantID, paramsHash: paramsHash})
	if f.consumeErr != nil {
		return approval.Grant{}, f.consumeErr
	}
	return approval.Grant{ID: grantID, OrganizationID: orgID, ParamsHash: paramsHash}, nil
}

func (f *fakeApprovalService) calls() (validations, consumptions []approvalCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]approvalCall(nil), f.validations...), append([]approvalCall(nil), f.consumptions...)
}

func approvalLinkedAction(status runtime.ActionStatus, grantID string) runtime.Action {
	action := killSwitchAction()
	action.Status = status
	action.ApprovalRequestID = "req-1"
	action.ApprovalGrantID = grantID
	return action
}

func TestDeliverPendingWithholdsPendingApprovalAction(t *testing.T) {
	svc := &fakeApprovalService{}
	srv, store, stream := deliveryTestServerWithApprovals(t,
		[]runtime.Action{approvalLinkedAction(runtime.ActionPendingApproval, "grant-1")},
		supportedProcessCapability(), svc)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("pending_approval 动作不得投递，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("pending_approval 动作不得标记已投递，delivered = %v", delivered)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("pending_approval 动作应保持 pending")
	}
	if validations, _ := svc.calls(); len(validations) != 0 {
		t.Fatalf("状态不是 approved 时不应调用 ValidateGrant，got %v", validations)
	}
}

func TestDeliverPendingApprovedGrantDeliversAndConsumes(t *testing.T) {
	action := approvalLinkedAction(runtime.ActionApproved, "grant-1")
	wantHash, err := runtime.ParametersHash(action.Parameters)
	if err != nil {
		t.Fatalf("ParametersHash: %v", err)
	}
	svc := &fakeApprovalService{}
	srv, store, stream := deliveryTestServerWithApprovals(t, []runtime.Action{action}, supportedProcessCapability(), svc)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 || frames[0].GetCommand() == nil {
		t.Fatalf("approved + 有效 grant 应投递一条命令，frames = %+v", frames)
	}
	if got := frames[0].GetCommand().ApprovalId; got != "grant-1" {
		t.Fatalf("approval_id = %q, want grant-1", got)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-1" {
		t.Fatalf("delivered = %v, want [cmd-1]", got)
	}
	validations, consumptions := svc.calls()
	if len(validations) != 1 || validations[0].grantID != "grant-1" || validations[0].orgID != "org-1" || validations[0].paramsHash != wantHash {
		t.Fatalf("ValidateGrant 调用 = %+v，期望 grant-1/org-1/%s", validations, wantHash)
	}
	if len(consumptions) != 1 || consumptions[0].grantID != "grant-1" || consumptions[0].paramsHash != wantHash {
		t.Fatalf("ConsumeGrant 调用 = %+v，期望 grant-1/%s", consumptions, wantHash)
	}
}

func TestDeliverPendingWithholdsApprovalActionWithoutGrantID(t *testing.T) {
	svc := &fakeApprovalService{}
	srv, store, stream := deliveryTestServerWithApprovals(t,
		[]runtime.Action{approvalLinkedAction(runtime.ActionApproved, "")},
		supportedProcessCapability(), svc)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("缺少 grant ID 的审批动作不得投递，frames = %+v", frames)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("缺少 grant ID 的动作应保持 pending")
	}
	if validations, _ := svc.calls(); len(validations) != 0 {
		t.Fatalf("缺少 grant ID 时不应调用 ValidateGrant，got %v", validations)
	}
}

func TestDeliverPendingWithholdsInvalidApprovalGrant(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "params mismatch", err: approval.ErrParamsMismatch},
		{name: "expired", err: approval.ErrGrantExpired},
		{name: "revoked", err: approval.ErrGrantRevoked},
		{name: "consumed", err: approval.ErrGrantConsumed},
		{name: "not found", err: approval.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeApprovalService{validateErr: tc.err}
			srv, store, stream := deliveryTestServerWithApprovals(t,
				[]runtime.Action{approvalLinkedAction(runtime.ActionApproved, "grant-1")},
				supportedProcessCapability(), svc)
			if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if frames := stream.sentFrames(); len(frames) != 0 {
				t.Fatalf("无效 grant 不得投递，frames = %+v", frames)
			}
			if delivered := store.deliveredIDs(); len(delivered) != 0 {
				t.Fatalf("无效 grant 不得标记已投递，delivered = %v", delivered)
			}
			if !store.stillPending("cmd-1") {
				t.Fatal("无效 grant 的动作应保持 pending")
			}
			if _, consumptions := svc.calls(); len(consumptions) != 0 {
				t.Fatalf("校验失败时不得消费 grant，got %v", consumptions)
			}
		})
	}
}

func TestDeliverPendingConsumeFailureKeepsDeliveredState(t *testing.T) {
	svc := &fakeApprovalService{consumeErr: approval.ErrGrantConsumed}
	srv, store, stream := deliveryTestServerWithApprovals(t,
		[]runtime.Action{approvalLinkedAction(runtime.ActionApproved, "grant-1")},
		supportedProcessCapability(), svc)
	err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64")
	if err == nil {
		t.Fatal("消费失败必须返回错误用于告警")
	}
	if frames := stream.sentFrames(); len(frames) != 1 {
		t.Fatalf("命令已发送，消费失败不得回退为未发送，frames = %+v", frames)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-1" {
		t.Fatalf("已发送命令必须保留 delivered 标记，delivered = %v", got)
	}
	if _, consumptions := svc.calls(); len(consumptions) != 1 {
		t.Fatalf("消费失败前必须尝试过消费一次，got %v", consumptions)
	}
}

func TestDeliverPendingNonApprovalActionUnaffectedByApprovalService(t *testing.T) {
	svc := &fakeApprovalService{}
	srv, store, stream := deliveryTestServerWithApprovals(t,
		[]runtime.Action{killSwitchAction()}, supportedProcessCapability(), svc)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 1 {
		t.Fatalf("非审批动作不受 grant 校验影响，frames = %+v", frames)
	}
	if got := store.deliveredIDs(); len(got) != 1 || got[0] != "cmd-1" {
		t.Fatalf("delivered = %v, want [cmd-1]", got)
	}
	if validations, consumptions := svc.calls(); len(validations) != 0 || len(consumptions) != 0 {
		t.Fatalf("非审批动作不应触达 approval service，got %v/%v", validations, consumptions)
	}
}

// TestDeliverPendingBatchConsumesSharedGrantOnce verifies that child actions of
// one batch share a single-use grant: earlier siblings only validate it, and
// the last sibling consumes it exactly once.
func TestDeliverPendingBatchConsumesSharedGrantOnce(t *testing.T) {
	first := approvalLinkedAction(runtime.ActionApproved, "grant-batch")
	first.ID = "batch-child-1"
	first.ParentBatchID = "batch-1"
	second := approvalLinkedAction(runtime.ActionApproved, "grant-batch")
	second.ID = "batch-child-2"
	second.ParentBatchID = "batch-1"

	svc := &fakeApprovalService{}
	srv, store, stream := deliveryTestServerWithApprovals(t,
		[]runtime.Action{first, second}, supportedProcessCapability(), svc)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 2 {
		t.Fatalf("批次两个子动作都应投递，frames = %d", len(frames))
	}
	if got := store.deliveredIDs(); len(got) != 2 {
		t.Fatalf("delivered = %v, want 2 个子动作", got)
	}
	validations, consumptions := svc.calls()
	if len(validations) != 2 {
		t.Fatalf("每个子动作都应校验 grant，validations = %+v", validations)
	}
	if len(consumptions) != 1 || consumptions[0].grantID != "grant-batch" {
		t.Fatalf("共享 grant 只应在最后一个子动作消费一次，consumptions = %+v", consumptions)
	}
}

// TestDeliverPendingWithholdsUnverifiedCapabilityStates pins the evidence gate:
// only an explicit supported capability may leave the Control Plane. The states
// pending_review and static_only are intentionally listed even though the
// current Agent wire enum collapses them into unknown, so a future persisted
// matrix cannot silently regress to delivery.
func TestDeliverPendingWithholdsUnverifiedCapabilityStates(t *testing.T) {
	cases := []struct {
		name  string
		state string
	}{
		{name: "pending_review", state: "pending_review"},
		{name: "static_only", state: "static_only"},
		{name: "unsupported", state: "unsupported"},
		{name: "unknown", state: "unknown"},
		{name: "permission_denied", state: "permission_denied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caps := []inventory.Capability{{
				AgentProduct: "claude-code",
				Capability:   capabilityProcessEnumerate,
				State:        tc.state,
				Reason:       "真实客户端矩阵未验证该阻断能力",
			}}
			srv, store, stream := deliveryTestServer(t, []runtime.Action{killSwitchAction()}, caps)
			if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if frames := stream.sentFrames(); len(frames) != 0 {
				t.Fatalf("状态 %s 不得投递，frames = %+v", tc.state, frames)
			}
			if !store.stillPending("cmd-1") {
				t.Fatalf("状态 %s 的动作应保持 pending", tc.state)
			}
			gate, ok := newCapabilityGate(killSwitchAction())
			if !ok {
				t.Fatal("kill_switch 应要求能力")
			}
			allowed, reason := gate.allows(caps)
			if allowed {
				t.Fatalf("状态 %s 不应通过能力门禁", tc.state)
			}
			if !strings.Contains(reason, tc.state) || !strings.Contains(reason, "未投递") {
				t.Fatalf("状态 %s 的 reason 不够明确：%q", tc.state, reason)
			}
		})
	}
}

// TestDeliverPendingUnknownProductIsWithheld ensures a product name alone is
// not a capability: an endpoint that reports other products must not receive a
// command for a product it never reported.
func TestDeliverPendingUnknownProductIsWithheld(t *testing.T) {
	action := killSwitchAction()
	action.Parameters["product"] = "mystery-agent"
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, supportedProcessCapability())
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("未知产品不得投递，frames = %+v", frames)
	}
	if !store.stillPending("cmd-1") {
		t.Fatal("未知产品的动作应保持 pending")
	}
}

// TestDeliverPendingSessionTargetStillRequiresCapability pins the rule that a
// known product name never bypasses the session capability gate.
func TestDeliverPendingSessionTargetStillRequiresCapability(t *testing.T) {
	caps := []inventory.Capability{{
		AgentProduct: "claude-code",
		Capability:   capabilityKillSession,
		State:        "pending_review",
		Reason:       "真实客户端矩阵未验证 session kill",
	}}
	srv, store, stream := deliveryTestServer(t, []runtime.Action{sessionKillAction()}, caps)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("session 能力未验证时不得投递，frames = %+v", frames)
	}
	if !store.stillPending("cmd-session") {
		t.Fatal("session 动作应保持 pending")
	}
}

// TestDeliverPendingAgentTargetStillRequiresCapability pins the same rule for
// agent targets: the product being known does not satisfy os:process:enumerate.
func TestDeliverPendingAgentTargetStillRequiresCapability(t *testing.T) {
	caps := []inventory.Capability{{
		AgentProduct: "claude-code",
		Capability:   capabilityProcessEnumerate,
		State:        "pending_review",
		Reason:       "OS 进程枚举尚未在真实产品上验证",
	}}
	srv, store, stream := deliveryTestServer(t, []runtime.Action{agentKillAction()}, caps)
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("agent 目标能力未验证时不得投递，frames = %+v", frames)
	}
	if !store.stillPending("cmd-agent") {
		t.Fatal("agent 动作应保持 pending")
	}
}

func TestDeliverUninstallRequiresApprovedGrant(t *testing.T) {
	for _, approved := range []bool{false, true} {
		action := runtime.Action{ID: "uninstall-a", OrganizationID: "org-1", Type: "uninstall", TargetType: "endpoint", TargetID: "ep-1", Status: runtime.ActionRequested}
		if approved {
			action.Status, action.ApprovalRequestID, action.ApprovalGrantID = runtime.ActionApproved, "request-a", "grant-a"
		}
		srv, store, stream := deliveryTestServerWithApprovals(t, []runtime.Action{action}, []inventory.Capability{{Capability: capabilityAgentUninstall, State: "supported"}}, &fakeApprovalService{})
		srv.signer, _ = newTestSigner(t)
		ctx := withAuthContext(context.Background(), authContext{Installation: endpointInst(), TokenHash: "fixture-hash"})
		if err := srv.deliverPending(ctx, &sendQueue{stream: stream}, endpointInst(), "windows", "amd64"); err != nil {
			t.Fatal(err)
		}
		frames := stream.sentFrames()
		if !approved {
			if len(frames) != 0 || len(store.deliveredIDs()) != 0 {
				t.Fatalf("unauthorized uninstall was delivered: %v", frames)
			}
		} else if len(frames) != 1 || frames[0].GetCommand().GetAction() != agentv1.ControlAction_CONTROL_ACTION_UNINSTALL || frames[0].GetCommand().GetApprovalId() != "grant-a" || len(store.deliveredIDs()) != 1 {
			t.Fatalf("authorized uninstall not dispatched: %v", frames)
		}
	}
}
