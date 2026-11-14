package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/policy"
)

// fakePolicyStore 提供可变的 PublishedPolicyBundle 结果，用于验证版本变化
// 触发重发。
type fakePolicyStore struct {
	policy.Store
	mu      sync.Mutex
	yaml    string
	version string
	ok      bool
}

func (f *fakePolicyStore) PublishedPolicyBundle(_ context.Context, _ string) (string, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.yaml, f.version, f.ok, nil
}

// PublishedPolicyBundleVariant mirrors PublishedPolicyBundle; the fake does not
// model capability variants.
func (f *fakePolicyStore) PublishedPolicyBundleVariant(_ context.Context, _ string, _ bool) (string, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.yaml, f.version, f.ok, nil
}

func (f *fakePolicyStore) set(version, yamlText string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = version
	f.yaml = yamlText
	f.ok = true
}

func TestPolicyVersionChangeResendsSignedSnapshot(t *testing.T) {
	signer, pub := newTestSigner(t)
	pol := &fakePolicyStore{}
	pol.set("v1", "apiVersion: axivow/v1\n")
	srv := NewServer(nil, &fakeStatusStore{}, nil, pol, nil, signer)
	stream := &fakeStream{ctx: context.Background()}
	out := &sendQueue{stream: stream}
	ctx := context.Background()

	version, err := srv.deliverPolicy(ctx, out, endpointInst())
	if err != nil {
		t.Fatalf("deliverPolicy: %v", err)
	}
	if version != "v1" {
		t.Fatalf("delivered version = %q, want v1", version)
	}
	if frames := stream.sentFrames(); len(frames) != 1 || frames[0].GetPolicy() == nil {
		t.Fatalf("frames = %+v, want one PolicySnapshot", frames)
	}

	// 版本未变化时不重复发送。
	version, err = srv.deliverPolicyIfChanged(ctx, out, endpointInst(), version)
	if err != nil {
		t.Fatalf("deliverPolicyIfChanged(unchanged): %v", err)
	}
	if frames := stream.sentFrames(); len(frames) != 1 {
		t.Fatalf("版本未变化不应重发，frames = %d", len(frames))
	}

	// 发布新版本后必须重新下发。
	pol.set("v2", "apiVersion: axivow/v1\nrules: []\n")
	version, err = srv.deliverPolicyIfChanged(ctx, out, endpointInst(), version)
	if err != nil {
		t.Fatalf("deliverPolicyIfChanged(changed): %v", err)
	}
	if version != "v2" {
		t.Fatalf("delivered version = %q, want v2", version)
	}
	frames := stream.sentFrames()
	if len(frames) != 2 {
		t.Fatalf("版本变化应重发，frames = %d", len(frames))
	}
	snap := frames[1].GetPolicy()
	if snap == nil || snap.PolicyVersion != "v2" || string(snap.PolicyYaml) != "apiVersion: axivow/v1\nrules: []\n" {
		t.Fatalf("snapshot = %+v", snap)
	}
	// 签名 payload 必须与 Agent 的 "axivow-policy\n<version>\n<expiry>\n<yaml>" 一致。
	payload := []byte(fmt.Sprintf("axivow-policy\n%s\n%d\n", snap.PolicyVersion, snap.ExpiresAtUnixNano) + string(snap.PolicyYaml))
	if !ed25519.Verify(pub, payload, snap.Signature) {
		t.Fatal("策略快照签名应能由对应公钥验证")
	}
	tampered := []byte(fmt.Sprintf("axivow-policy\n%s\n%d\n", snap.PolicyVersion, snap.ExpiresAtUnixNano) + "apiVersion: axivow/v1\nrules: [evil]\n")
	if ed25519.Verify(pub, tampered, snap.Signature) {
		t.Fatal("篡改 YAML 后策略签名不应通过验证")
	}
}
