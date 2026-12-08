package agentgrpc

import (
	"context"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// fakeEgressPolicyStore 只实现 GetPolicyByCategory：handleEgressReport 用它判断
// 组织是否已发布 egress 策略。
type fakeEgressPolicyStore struct {
	policy.Store
	pol policy.Policy
	err error
}

func (f *fakeEgressPolicyStore) GetPolicyByCategory(_ context.Context, _, _ string) (policy.Policy, error) {
	if f.err != nil {
		return policy.Policy{}, f.err
	}
	return f.pol, nil
}

// fakeModelEgressStore 捕获入库行，断言服务端派生的 delivery_state。
type fakeModelEgressStore struct {
	inventory.ModelEgressStore
	rows []inventory.ModelEgressRecord
}

func (f *fakeModelEgressStore) UpsertModelEgress(_ context.Context, _ string, rows []inventory.ModelEgressRecord) error {
	f.rows = append(f.rows, rows...)
	return nil
}

func egressReportFrame(hasEgressPolicy bool) *agentv1.EgressReport {
	return &agentv1.EgressReport{
		ReportId:        "report-1",
		SnapshotSeq:     1,
		PolicySource:    "none",
		HasEgressPolicy: hasEgressPolicy,
		Endpoints: []*agentv1.ModelEndpointEgress{{
			AddressKey:   "https://api.deepseek.com:443",
			Host:         "api.deepseek.com",
			Port:         443,
			AgentProduct: "claude-code",
			Expectation:  "block",
		}},
	}
}

func egressTestServer(t *testing.T, caps []inventory.Capability, pol policy.Policy) (*Server, *fakeModelEgressStore) {
	t.Helper()
	inv := &deliveryInventoryStore{endpoints: map[string]inventory.Endpoint{
		"org-1/ep-1": {ID: "ep-1", OrganizationID: "org-1", Capabilities: caps},
	}}
	store := &fakeModelEgressStore{}
	srv := NewServer(nil, inv, nil, &fakeEgressPolicyStore{pol: pol}, nil, nil, WithEgressStore(store))
	return srv, store
}

func egressCapability(state string) []inventory.Capability {
	return []inventory.Capability{{
		AgentProduct: "axivow-agent",
		Surface:      "agent",
		Capability:   "policy:egress:v1",
		State:        state,
	}}
}

func TestEgressReportDeliveryStateWithheldWithoutCapability(t *testing.T) {
	srv, store := egressTestServer(t, egressCapability("unknown"), policy.Policy{
		ID: "eg-1", Category: policy.CategoryEgress, Status: policy.StatusBlockPublished,
	})
	if err := srv.handleEgressReport(context.Background(), endpointInst(), egressReportFrame(false)); err != nil {
		t.Fatalf("handleEgressReport: %v", err)
	}
	if len(store.rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(store.rows))
	}
	if got := store.rows[0].DeliveryState; got != "withheld" {
		t.Fatalf("delivery_state = %q, want withheld", got)
	}
}

func TestEgressReportDeliveryStateDeliveredWithCapability(t *testing.T) {
	srv, store := egressTestServer(t, egressCapability("supported"), policy.Policy{
		ID: "eg-1", Category: policy.CategoryEgress, Status: policy.StatusBlockPublished,
	})
	if err := srv.handleEgressReport(context.Background(), endpointInst(), egressReportFrame(false)); err != nil {
		t.Fatalf("handleEgressReport: %v", err)
	}
	if got := store.rows[0].DeliveryState; got != "delivered" {
		t.Fatalf("delivery_state = %q, want delivered", got)
	}
}

// TestEgressReportDeliveredEvidenceOverridesCapabilityGate 确认终端自报已持有
// egress 策略时不会被能力闸门误判为 withheld：能力只用于决定是否投递。
func TestEgressReportDeliveredEvidenceOverridesCapabilityGate(t *testing.T) {
	srv, store := egressTestServer(t, egressCapability("unknown"), policy.Policy{
		ID: "eg-1", Category: policy.CategoryEgress, Status: policy.StatusBlockPublished,
	})
	if err := srv.handleEgressReport(context.Background(), endpointInst(), egressReportFrame(true)); err != nil {
		t.Fatalf("handleEgressReport: %v", err)
	}
	if got := store.rows[0].DeliveryState; got != "delivered" {
		t.Fatalf("delivery_state = %q, want delivered", got)
	}
}

func TestEgressReportDeliveryStateWithoutPublishedPolicy(t *testing.T) {
	srv, store := egressTestServer(t, egressCapability("supported"), policy.Policy{
		ID: "eg-1", Category: policy.CategoryEgress, Status: policy.StatusDraft,
	})
	if err := srv.handleEgressReport(context.Background(), endpointInst(), egressReportFrame(false)); err != nil {
		t.Fatalf("handleEgressReport: %v", err)
	}
	if got := store.rows[0].DeliveryState; got != "not_applicable" {
		t.Fatalf("delivery_state = %q, want not_applicable", got)
	}
}
