package agentgrpc

import (
	"context"
	"sync"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeHeartbeatStore 记录服务端收到的端点心跳字段。
type fakeHeartbeatStore struct {
	inventory.Store
	mu       sync.Mutex
	got      inventory.EndpointHeartbeat
	orgID    string
	endpoint string
	called   bool
}

func (f *fakeHeartbeatStore) RecordHeartbeat(_ context.Context, orgID, endpointID string, hb inventory.EndpointHeartbeat) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = hb
	f.orgID = orgID
	f.endpoint = endpointID
	f.called = true
	return nil
}

func TestHeartbeatPersistsReportedPolicyVersionAndSpoolDepth(t *testing.T) {
	inv := &fakeHeartbeatStore{}
	srv := NewServer(nil, inv, nil, nil, nil, nil)
	hello := &agentv1.AgentHello{AgentVersion: "1.2.3"}
	hb := &agentv1.AgentHeartbeat{PolicyVersion: "v7", SpoolDepth: 42}
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), hello, hb); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	if !inv.called {
		t.Fatal("心跳未落库")
	}
	if inv.orgID != "org-1" || inv.endpoint != "ep-1" {
		t.Fatalf("心跳作用域 = (%q, %q)", inv.orgID, inv.endpoint)
	}
	if inv.got.Status != inventory.EndpointOnline {
		t.Fatalf("status = %q, want online", inv.got.Status)
	}
	if inv.got.AgentVersion != "1.2.3" {
		t.Fatalf("agent_version = %q", inv.got.AgentVersion)
	}
	if inv.got.PolicyVersion != "v7" || inv.got.SpoolDepth != 42 {
		t.Fatalf("policy_version/spool_depth = (%q, %d), want (v7, 42)", inv.got.PolicyVersion, inv.got.SpoolDepth)
	}
}

func TestHeartbeatAppliesNormalizedHostname(t *testing.T) {
	inv := &fakeHeartbeatStore{}
	srv := NewServer(nil, inv, nil, nil, nil, nil)
	hb := &agentv1.AgentHeartbeat{Hostname: "  mac\x00-1  ", Status: "ok"}
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), &agentv1.AgentHello{AgentVersion: "0.6.0"}, hb); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	if inv.got.Hostname != "mac-1" {
		t.Fatalf("hostname = %q", inv.got.Hostname)
	}
}
