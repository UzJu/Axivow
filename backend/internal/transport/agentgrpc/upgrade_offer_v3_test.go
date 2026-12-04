package agentgrpc

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func upgradeOfferV3Capabilities() []inventory.Capability {
	return []inventory.Capability{
		{Capability: capabilityAgentUpgradeOfferV2, State: "supported"},
		{Capability: capabilityAgentUpgradeOfferV3, State: "supported"},
	}
}

func v3PayloadFor(offer *agentv1.UpgradeOffer, installationID, endpointID string) []byte {
	return upgradeOfferSignPayloadV3(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId,
		offer.Rollback, installationID, endpointID)
}

func TestUpgradeOfferV3BindsEnrollmentIdentity(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", false), upgradeOfferV3Capabilities())
	if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
		t.Fatalf("frames = %+v, want one UpgradeOffer", frames)
	}
	offer := frames[0].GetUpgradeOffer()
	pub := publicKeyOf(t, srv)
	// 控制面使用 authenticated enrollment 的 installation/endpoint 绑定签名。
	if !ed25519.Verify(pub, v3PayloadFor(offer, "inst-1", "ep-1"), offer.Signature) {
		t.Fatal("v3 offer 必须由 installation_id/endpoint_id 绑定载荷验证通过")
	}
	// 其他端点用同一 offer 重算必须失败：这正是 v3 要阻止的重放。
	if ed25519.Verify(pub, v3PayloadFor(offer, "inst-1", "ep-2"), offer.Signature) {
		t.Fatal("换 endpoint_id 后 v3 签名不得通过")
	}
	if ed25519.Verify(pub, v3PayloadFor(offer, "inst-2", "ep-1"), offer.Signature) {
		t.Fatal("换 installation_id 后 v3 签名不得通过")
	}
	// v2 载荷不包含绑定字段，也不能验证 v3 签名。
	if ed25519.Verify(pub, upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture,
		offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
		offer.RolloutId, offer.Rollback), offer.Signature) {
		t.Fatal("v3 offer 不得被 v2 载荷验证通过")
	}
	if !strings.HasPrefix(string(v3PayloadFor(offer, "inst-1", "ep-1")), "axivow-upgrade-v3\n") {
		t.Fatal("v3 载荷首行错误")
	}
}

func TestUpgradeOfferV3IncludesRollbackBinding(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", true), upgradeOfferV3Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if !offer.Rollback {
		t.Fatal("v3 回滚 offer 必须携带 rollback=true")
	}
	if !ed25519.Verify(publicKeyOf(t, srv), v3PayloadFor(offer, "inst-1", "ep-1"), offer.Signature) {
		t.Fatal("v3 回滚 offer 应验证通过")
	}
	if ed25519.Verify(publicKeyOf(t, srv), v3PayloadFor(offer, "inst-1", "ep-9"), offer.Signature) {
		t.Fatal("篡改 endpoint_id 后回滚 offer 不得通过")
	}
}

// A v3-capable endpoint whose enrollment binding is missing (should not happen
// for a connected Agent) falls back to v2 instead of emitting an unverifiable
// payload.
func TestUpgradeOfferV3FallsBackToV2WithoutBinding(t *testing.T) {
	srv, store, stream := deliveryTestServer(t, []runtime.Action{rolloutUpgradeAction("ro-1", false)}, upgradeOfferV3Capabilities())
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) { return releaseWithMinSource(), nil }
	inst := endpointInst()
	inst.InstallationID = ""
	if err := srv.deliverPending(t.Context(), &sendQueue{stream: stream}, inst, "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("frames = %+v, want one UpgradeOffer", frames)
	}
	offer := frames[0].GetUpgradeOffer()
	if !ed25519.Verify(publicKeyOf(t, srv), upgradeOfferSignPayloadV2(offer.Version, offer.Os,
		offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId,
		offer.MinSourceVersion, offer.RolloutId, offer.Rollback), offer.Signature) {
		t.Fatal("缺少 enrollment 绑定时应回退 v2 签名")
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 {
		t.Fatalf("delivered = %v, want one action", delivered)
	}
}

// Offer deadline must not outlive the action's persisted expires_at.
func TestUpgradeOfferDeadlineBoundedByActionExpiry(t *testing.T) {
	action := rolloutUpgradeAction("ro-1", false)
	expiresAt := time.Now().Add(30 * time.Minute)
	action.ExpiresAt = &expiresAt
	_, _, frames := deliverOneUpgradeOffer(t, action, upgradeOfferV2Capabilities())
	if len(frames) != 1 {
		t.Fatalf("frames = %+v", frames)
	}
	deadline := time.Unix(0, frames[0].GetUpgradeOffer().DeadlineUnixNano)
	if deadline.After(expiresAt.Add(time.Second)) {
		t.Fatalf("offer deadline %s 晚于 action expires_at %s", deadline, expiresAt)
	}
	if deadline.Before(time.Now().Add(25 * time.Minute)) {
		t.Fatalf("offer deadline %s 过早，未取 min(now+TTL, expires_at)", deadline)
	}
}
