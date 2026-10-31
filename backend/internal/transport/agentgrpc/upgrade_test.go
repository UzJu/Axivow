package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func upgradeAction() runtime.Action {
	return runtime.Action{
		ID:         "job-1",
		Type:       "upgrade",
		TargetType: "endpoint",
		TargetID:   "ep-1",
		Status:     runtime.ActionRequested,
		Reason:     "1.2.3",
	}
}

func TestUpgradeOfferMatchesReleaseIndex(t *testing.T) {
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{{
			Version: "1.2.3", OS: "darwin", Arch: "arm64", Artifact: "axivow-agent.tar.gz", FileSHA256: "sha-1.2.3",
		}}, nil
	}
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}
	if err := srv.deliverPending(context.Background(), out, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 {
		t.Fatalf("sent %d frames, want 1", len(frames))
	}
	offer := frames[0].GetUpgradeOffer()
	if offer == nil {
		t.Fatalf("frame = %+v, want UpgradeOffer", frames[0])
	}
	if offer.JobId != "job-1" || offer.Version != "1.2.3" || offer.Os != "darwin" ||
		offer.Architecture != "arm64" || offer.ArtifactSha256 != "sha-1.2.3" {
		t.Fatalf("offer = %+v", offer)
	}
	if offer.DeadlineUnixNano <= time.Now().UnixNano() {
		t.Fatalf("deadline 应晚于当前时间，得到 %d", offer.DeadlineUnixNano)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
		t.Fatalf("delivered = %+v, want [job-1]", delivered)
	}
}

func TestUpgradeOfferWithoutMatchingReleaseStaysPending(t *testing.T) {
	cases := []struct {
		name    string
		osName  string
		arch    string
		release inventory.AgentRelease
	}{
		{
			name: "version not in index", osName: "darwin", arch: "arm64",
			release: inventory.AgentRelease{Version: "9.9.9", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
		{
			name: "os mismatch", osName: "linux", arch: "arm64",
			release: inventory.AgentRelease{Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
		{
			name: "arch mismatch", osName: "darwin", arch: "amd64",
			release: inventory.AgentRelease{Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeActionStore{
				pending: []runtime.Action{upgradeAction()},
				actions: map[string]runtime.Action{"job-1": upgradeAction()},
			}
			srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, nil)
			srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
				return []inventory.AgentRelease{tc.release}, nil
			}
			stream := &fakeStream{ctx: context.Background()}
			if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), tc.osName, tc.arch); err != nil {
				t.Fatalf("deliverPending: %v", err)
			}
			if frames := stream.sentFrames(); len(frames) != 0 {
				t.Fatalf("无匹配制品不应发送 offer，frames = %+v", frames)
			}
			if delivered := store.deliveredIDs(); len(delivered) != 0 {
				t.Fatalf("无匹配制品应保留 pending，delivered = %+v", delivered)
			}
			// The action is still queryable/pending.
			if a, ok := store.actions["job-1"]; !ok || a.Status != runtime.ActionRequested {
				t.Fatalf("action = %+v, want requested", a)
			}
		})
	}
}

func TestConnectOffersAuthorizedUpgrade(t *testing.T) {
	inv := &tokenStore{inst: inventory.AgentInstallation{
		InstallationID: "inst-1", OrganizationID: "org-1", EndpointID: "ep-1",
	}}
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	srv := NewServer(nil, inv, nil, nil, store, nil)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{{
			Version: "1.2.3", OS: "darwin", Arch: "arm64", FileSHA256: "sha-1.2.3",
		}}, nil
	}
	ctx := authenticatedContext(t, srv, "tok-1")
	stream := &fakeStream{ctx: ctx, incoming: []*agentv1.AgentMessage{
		{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
			InstallationId: "inst-1", Os: "darwin", Architecture: "arm64",
		}}},
	}}
	if err := srv.Connect(stream); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	var offered bool
	for _, frame := range stream.sentFrames() {
		if offer := frame.GetUpgradeOffer(); offer != nil && offer.JobId == "job-1" {
			offered = true
		}
	}
	if !offered {
		t.Fatalf("连接建立时应下发 UpgradeOffer，frames = %+v", stream.sentFrames())
	}
	if delivered := store.deliveredIDs(); len(delivered) != 1 || delivered[0] != "job-1" {
		t.Fatalf("delivered = %+v", delivered)
	}
}

func TestUpgradeOfferSignatureVerifiesAndRejectsTampering(t *testing.T) {
	signer, pub := newTestSigner(t)
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	srv := NewServer(nil, &fakeStatusStore{}, nil, nil, store, signer,
		WithUpgradeOfferTTL(2*time.Hour))
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{{
			Version: "1.2.3", OS: "darwin", Arch: "arm64", Artifact: "axivow-agent.tar.gz", FileSHA256: "sha-1.2.3",
		}}, nil
	}
	stream := &fakeStream{ctx: context.Background()}
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	frames := stream.sentFrames()
	if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
		t.Fatalf("frames = %+v, want one UpgradeOffer", frames)
	}
	offer := frames[0].GetUpgradeOffer()

	// deadline 使用配置的 TTL（2h），不是写死的常量。
	wantDeadline := time.Now().Add(2 * time.Hour).UnixNano()
	if delta := offer.DeadlineUnixNano - wantDeadline; delta > int64(time.Minute) || delta < -int64(time.Minute) {
		t.Fatalf("deadline = %d, want about now+2h (%d)", offer.DeadlineUnixNano, wantDeadline)
	}

	payload := upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("UpgradeOffer 签名应能由对应公钥验证")
	}

	tampered := []struct {
		name string
		got  []byte
	}{
		{"version", upgradeOfferSignPayload("9.9.9", offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)},
		{"os", upgradeOfferSignPayload(offer.Version, "linux", offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)},
		{"arch", upgradeOfferSignPayload(offer.Version, offer.Os, "amd64", offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)},
		{"sha256", upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, "sha-other", offer.DeadlineUnixNano, offer.JobId)},
		{"deadline", upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano+1, offer.JobId)},
		{"job_id", upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, "job-2")},
	}
	for _, tc := range tampered {
		if ed25519.Verify(pub, tc.got, offer.Signature) {
			t.Fatalf("篡改 %s 后签名不应通过验证", tc.name)
		}
	}
}
