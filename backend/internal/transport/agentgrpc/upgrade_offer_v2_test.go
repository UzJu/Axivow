package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func rolloutUpgradeAction(rolloutID string, rollback bool) runtime.Action {
	a := upgradeAction()
	a.Reason = "0.5.0"
	a.Parameters = map[string]string{"rollout_id": rolloutID}
	if rollback {
		a.Parameters["rollback"] = "true"
	}
	return a
}

func upgradeOfferV2Capabilities() []inventory.Capability {
	return []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "supported"}}
}

func releaseWithMinSource() []inventory.AgentRelease {
	return []inventory.AgentRelease{{
		Version: "0.5.0", OS: "darwin", Arch: "arm64",
		Artifact: "axivow-agent-0.5.0-darwin-arm64.tar.gz", FileSHA256: "sha-0.5.0",
		MinSourceVersion: "0.4.0",
	}}
}

func deliverOneUpgradeOffer(t *testing.T, action runtime.Action, caps []inventory.Capability) (*Server, *deliveryRuntimeStore, []*agentv1.BackendMessage) {
	t.Helper()
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, caps)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) { return releaseWithMinSource(), nil }
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	return srv, store, stream.sentFrames()
}

func publicKeyOf(t *testing.T, srv *Server) ed25519.PublicKey {
	t.Helper()
	signer, ok := srv.signer.(*testSigner)
	if !ok {
		t.Fatal("测试服务器必须使用 testSigner")
	}
	return signer.priv.Public().(ed25519.PublicKey)
}

func TestUpgradeOfferV1StaysByteIdentical(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", false), nil)
	if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
		t.Fatalf("frames = %+v, want one UpgradeOffer", frames)
	}
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "" || offer.RolloutId != "" || offer.Rollback {
		t.Fatalf("v1 offer 不得携带 v2 字段: %+v", offer)
	}
	payload := upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)
	if !strings.HasPrefix(string(payload), "axivow-upgrade\n0.5.0\ndarwin\narm64\nsha-0.5.0\n") {
		t.Fatalf("v1 payload 字节必须保持不变: %q", payload)
	}
	if !ed25519.Verify(publicKeyOf(t, srv), payload, offer.Signature) {
		t.Fatal("v1 offer 签名必须由 v1 payload 验证通过")
	}
}

func TestUpgradeOfferV2IncludesRolloutFields(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", false), upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "0.4.0" || offer.RolloutId != "ro-1" || offer.Rollback {
		t.Fatalf("v2 offer 字段 = %+v, want min_source_version=0.4.0 rollout_id=ro-1 rollback=false", offer)
	}
	payload := upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, offer.Rollback)
	if !strings.HasPrefix(string(payload), "axivow-upgrade-v2\n0.5.0\ndarwin\narm64\nsha-0.5.0\n") {
		t.Fatalf("v2 payload 首行/字段顺序错误: %q", payload)
	}
	pub := publicKeyOf(t, srv)
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("v2 offer 签名必须由 v2 payload 验证通过")
	}
	if ed25519.Verify(pub, upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture,
		offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId), offer.Signature) {
		t.Fatal("v2 offer 不得被 v1 payload 验证通过")
	}
}

func TestUpgradeOfferV2WithoutRolloutKeepsEmptyFields(t *testing.T) {
	action := upgradeAction()
	action.Reason = "0.5.0"
	_, _, frames := deliverOneUpgradeOffer(t, action, upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "0.4.0" {
		t.Fatalf("v2 仍应携带 min_source_version，got %q", offer.MinSourceVersion)
	}
	if offer.RolloutId != "" || offer.Rollback {
		t.Fatalf("单端点动作无 rollout 字段，got %+v", offer)
	}
	if !strings.HasPrefix(string(upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture,
		offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
		offer.RolloutId, offer.Rollback)), "axivow-upgrade-v2\n") {
		t.Fatal("支持 v2 的端点应始终使用 v2 payload")
	}
}

func TestRollbackOfferRequiresV2Capability(t *testing.T) {
	_, store, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", true), nil)
	if len(frames) != 0 {
		t.Fatalf("无 v2 能力时回滚 offer 不得投递，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("未投递不得标记 delivered: %v", delivered)
	}
	if !store.stillPending("job-1") {
		t.Fatal("回滚动作应保持 pending")
	}
}

func TestUpgradeOfferV2PayloadBindsNewFields(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", true), upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if !offer.Rollback {
		t.Fatal("回滚 offer 必须携带 rollback=true")
	}
	payload := upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, offer.Rollback)
	pub := publicKeyOf(t, srv)
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("基准 v2 签名应验证通过")
	}
	tampered := map[string][]byte{
		"min_source_version": upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, "0.3.0", offer.RolloutId, offer.Rollback),
		"rollout_id":         upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, "ro-2", offer.Rollback),
		"rollback":           upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, false),
	}
	for name, mutated := range tampered {
		if ed25519.Verify(pub, mutated, offer.Signature) {
			t.Fatalf("篡改 %s 后签名不应通过验证", name)
		}
	}
}

func TestEndpointSupportsCapabilityRequiresSupported(t *testing.T) {
	cases := []struct {
		name string
		caps []inventory.Capability
		want bool
	}{
		{"supported", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "supported"}}, true},
		{"pending_review", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "pending_review"}}, false},
		{"unsupported", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "unsupported"}}, false},
		{"unknown", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "unknown"}}, false},
		{"missing", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := endpointSupportsCapability(tc.caps, capabilityAgentUpgradeOfferV2); got != tc.want {
				t.Fatalf("endpointSupportsCapability = %v, want %v", got, tc.want)
			}
		})
	}
}

// rolloutGuardStore adds the optional rollout lookup facet the delivery-time
// abort-race guard type-asserts on the runtime store.
type rolloutGuardStore struct {
	*deliveryRuntimeStore
	rollout    inventory.AgentRollout
	rolloutErr error
	target     inventory.RolloutTarget
	targetErr  error
}

func (f *rolloutGuardStore) GetRollout(context.Context, string, string) (inventory.AgentRollout, error) {
	return f.rollout, f.rolloutErr
}

func (f *rolloutGuardStore) GetRolloutTarget(context.Context, string, string, string) (inventory.RolloutTarget, error) {
	return f.target, f.targetErr
}

// deliverOneUpgradeOfferWithRollout delivers one upgrade action through a
// server whose runtime store can answer rollout state.
func deliverOneUpgradeOfferWithRollout(t *testing.T, action runtime.Action, caps []inventory.Capability, rollout inventory.AgentRollout, target inventory.RolloutTarget) (*deliveryRuntimeStore, []*agentv1.BackendMessage, error) {
	t.Helper()
	store := &deliveryRuntimeStore{pending: []runtime.Action{action}}
	guard := &rolloutGuardStore{deliveryRuntimeStore: store, rollout: rollout, target: target}
	inv := &deliveryInventoryStore{endpoints: map[string]inventory.Endpoint{
		"org-1/ep-1": {ID: "ep-1", OrganizationID: "org-1", Capabilities: caps},
	}}
	signer, _ := newTestSigner(t)
	srv := NewServer(nil, inv, nil, nil, guard, signer)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) { return releaseWithMinSource(), nil }
	stream := &fakeStream{ctx: context.Background()}
	err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64")
	return store, stream.sentFrames(), err
}

func TestRolloutOfferGuardWithholdsForAbortedRollout(t *testing.T) {
	store, frames, err := deliverOneUpgradeOfferWithRollout(t, rolloutUpgradeAction("ro-1", false),
		upgradeOfferV2Capabilities(),
		inventory.AgentRollout{ID: "ro-1", Status: inventory.RolloutAborted},
		inventory.RolloutTarget{ID: "target-1", RolloutID: "ro-1", EndpointID: "ep-1", Status: inventory.RolloutTargetPending})
	if err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if len(frames) != 0 {
		t.Fatalf("已中止计划的 offer 不得投递，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("未投递不得标记 delivered: %v", delivered)
	}
	if !store.stillPending("job-1") {
		t.Fatal("被中止计划的 action 应保持 pending")
	}
}

func TestRolloutOfferGuardWithholdsForTerminalOrSkippedTarget(t *testing.T) {
	for _, status := range []inventory.RolloutTargetStatus{
		inventory.RolloutTargetVerified,
		inventory.RolloutTargetFailed,
		inventory.RolloutTargetRolledBack,
		inventory.RolloutTargetSkipped,
	} {
		t.Run(string(status), func(t *testing.T) {
			store, frames, err := deliverOneUpgradeOfferWithRollout(t, rolloutUpgradeAction("ro-1", false),
				upgradeOfferV2Capabilities(),
				inventory.AgentRollout{ID: "ro-1", Status: inventory.RolloutActive},
				inventory.RolloutTarget{ID: "target-1", RolloutID: "ro-1", EndpointID: "ep-1", Status: status})
			if err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if len(frames) != 0 {
				t.Fatalf("target 状态 %s 时不得投递，frames = %+v", status, frames)
			}
			if !store.stillPending("job-1") {
				t.Fatal("action 应保持 pending")
			}
		})
	}
}

func TestRolloutOfferGuardSendsForActiveOrPausedRollout(t *testing.T) {
	for _, status := range []inventory.RolloutStatus{inventory.RolloutActive, inventory.RolloutPaused} {
		t.Run(string(status), func(t *testing.T) {
			store, frames, err := deliverOneUpgradeOfferWithRollout(t, rolloutUpgradeAction("ro-1", false),
				upgradeOfferV2Capabilities(),
				inventory.AgentRollout{ID: "ro-1", Status: status},
				inventory.RolloutTarget{ID: "target-1", RolloutID: "ro-1", EndpointID: "ep-1", Status: inventory.RolloutTargetPending})
			if err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
				t.Fatalf("计划状态 %s 应投递 offer，frames = %+v", status, frames)
			}
			if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
				t.Fatalf("delivered = %v, want [job-1]", delivered)
			}
		})
	}
}

func TestRolloutOfferGuardLookupErrorKeepsPending(t *testing.T) {
	store := &deliveryRuntimeStore{pending: []runtime.Action{rolloutUpgradeAction("ro-1", false)}}
	guard := &rolloutGuardStore{deliveryRuntimeStore: store, rolloutErr: inventory.ErrNotFound}
	inv := &deliveryInventoryStore{endpoints: map[string]inventory.Endpoint{
		"org-1/ep-1": {ID: "ep-1", OrganizationID: "org-1", Capabilities: upgradeOfferV2Capabilities()},
	}}
	signer, _ := newTestSigner(t)
	srv := NewServer(nil, inv, nil, nil, guard, signer)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) { return releaseWithMinSource(), nil }
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err == nil {
		t.Fatal("计划回查失败应返回错误并保持 pending")
	}
	if frames := stream.sentFrames(); len(frames) != 0 {
		t.Fatalf("计划回查失败不得投递，frames = %+v", frames)
	}
	if !store.stillPending("job-1") {
		t.Fatal("action 应保持 pending")
	}
}

func TestRolloutOfferGuardSkipsLegacyActionsWithoutRolloutID(t *testing.T) {
	// A store able to answer rollout state must not be consulted for
	// single-endpoint actions that carry no rollout_id.
	action := upgradeAction()
	action.Reason = "0.5.0"
	store, frames, err := deliverOneUpgradeOfferWithRollout(t, action,
		upgradeOfferV2Capabilities(),
		inventory.AgentRollout{ID: "ro-1", Status: inventory.RolloutAborted},
		inventory.RolloutTarget{ID: "target-1", RolloutID: "ro-1", EndpointID: "ep-1", Status: inventory.RolloutTargetSkipped})
	if err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
		t.Fatalf("无 rollout_id 的动作应保持旧行为，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
		t.Fatalf("delivered = %v, want [job-1]", delivered)
	}
}
