package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// TestCountEndpointEgressReadiness 验证控制台发布前的终端可接收性统计：只有
// supported 能收到 egress 段，其余状态分别计入待验证/不支持，吊销端点不计入。
func TestCountEndpointEgressReadiness(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	create := func(hostname string, status inventory.EndpointStatus) inventory.Endpoint {
		endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
			Hostname: hostname, OS: "linux", Architecture: "amd64", Status: status,
		})
		if err != nil {
			t.Fatalf("CreateEndpoint %s: %v", hostname, err)
		}
		return endpoint
	}
	setCapability := func(endpoint inventory.Endpoint, state string) {
		if state == "" {
			return
		}
		err := store.SetEndpointCapabilities(ctx, orgID, endpoint.ID, []inventory.Capability{{
			AgentProduct: "axivow-agent", Surface: "agent",
			Capability: "policy:egress:v1", State: state,
		}})
		if err != nil {
			t.Fatalf("SetEndpointCapabilities %s: %v", endpoint.Hostname, err)
		}
	}

	supported := create("egress-supported", inventory.EndpointOnline)
	setCapability(supported, "supported")
	pending := create("egress-pending", inventory.EndpointOnline)
	setCapability(pending, "unknown")
	unsupported := create("egress-unsupported", inventory.EndpointOnline)
	setCapability(unsupported, "unsupported")
	create("egress-missing", inventory.EndpointOnline)
	revoked := create("egress-revoked", inventory.EndpointRevoked)
	setCapability(revoked, "supported")

	readiness, err := store.CountEndpointEgressReadiness(ctx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	want := inventory.EndpointEgressReadiness{Total: 4, Supported: 1, PendingReview: 2, Unsupported: 1}
	if readiness != want {
		t.Fatalf("readiness = %+v, want %+v", readiness, want)
	}
}
