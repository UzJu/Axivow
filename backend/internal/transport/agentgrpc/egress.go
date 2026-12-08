package agentgrpc

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

const (
	maxEgressEndpointsPerReport = 2000
	maxEgressDriftItems         = 16
	maxEgressDriftLength        = 64
	maxEgressLayerItems         = 16
	maxEgressTextLength         = 256
)

// handleEgressReport stores one endpoint's model-egress state. It is
// deliberately tolerant: an unusable row is skipped, never allowed to fail the
// whole stream, but the report size is bounded so a hostile agent cannot grow
// the table without limit.
func (s *Server) handleEgressReport(ctx context.Context, inst inventory.AgentInstallation, report *agentv1.EgressReport) error {
	if s.egress == nil || report == nil {
		return nil
	}
	endpoints := report.GetEndpoints()
	if len(endpoints) > maxEgressEndpointsPerReport {
		return status.Error(codes.InvalidArgument, "出口状态报告超过单条上限")
	}
	policyVersion := clipText(report.GetPolicyVersion())
	policyRevision := clipText(report.GetPolicyRevision())
	policySource := clipText(report.GetPolicySource())
	if policySource == "" {
		policySource = "none"
	}
	deliveryState := s.egressDeliveryState(ctx, inst, report)
	observedAt := report.GetObservedAtUnixNano()
	if observedAt <= 0 {
		observedAt = 0
	}
	rows := make([]inventory.ModelEgressRecord, 0, len(endpoints))
	for _, ep := range endpoints {
		key := inventory.NormalizeModelAddress(ep.GetAddressKey())
		if key == "" && ep.GetHost() != "" {
			scheme := "https"
			port := ep.GetPort()
			if port <= 0 {
				port = 443
			}
			key = inventory.NormalizeModelAddress(scheme + "://" + ep.GetHost() + ":" + strconv.Itoa(int(port)))
		}
		if key == "" {
			continue
		}
		enforcement, err := json.Marshal(sanitizeLayerResults(ep.GetEnforcement()))
		if err != nil {
			continue
		}
		observed, err := json.Marshal(sanitizeObserved(ep.GetObserved()))
		if err != nil {
			continue
		}
		rows = append(rows, inventory.ModelEgressRecord{
			EndpointID:      inst.EndpointID,
			AgentProduct:    clipText(ep.GetAgentProduct()),
			AddressKey:      key,
			Host:            clipText(ep.GetHost()),
			Port:            int(ep.GetPort()),
			PolicyVersion:   policyVersion,
			PolicyRevision:  policyRevision,
			PolicySource:    policySource,
			DeliveryState:   deliveryState,
			Expectation:     clipText(ep.GetExpectation()),
			EffectiveAction: clipText(ep.GetEffectiveAction()),
			Enforcement:     enforcement,
			Observed:        observed,
			Drift:           sanitizeDrift(ep.GetDrift()),
			SnapshotSeq:     int64(report.GetSnapshotSeq()),
			ObservedAt:      timeFromUnixNano(observedAt),
		})
	}
	return s.egress.UpsertModelEgress(ctx, inst.OrganizationID, rows)
}

// egressDeliveryState 由服务端派生 delivery_state，而不是直接采用 Agent 的
// has_egress_policy。组织已发布 egress 策略、但该端点没有声明
// policy:egress:v1=supported 时，后端会整段剔除 egress；此时必须记为
// withheld，否则控制台只看到"未上报"，无法区分"策略被扣下"和"还没有证据"。
func (s *Server) egressDeliveryState(ctx context.Context, inst inventory.AgentInstallation, report *agentv1.EgressReport) string {
	delivered := report.GetHasEgressPolicy()
	if s.policies == nil || s.inventory == nil {
		// 无法查询策略或端点能力时保留报告语义；测试/旧部署走这条路径。
		if delivered {
			return "delivered"
		}
		return "not_applicable"
	}
	pol, err := s.policies.GetPolicyByCategory(ctx, inst.OrganizationID, policy.CategoryEgress)
	if err != nil || !egressPolicyPublished(pol.Status) {
		return "not_applicable"
	}
	if delivered || s.includeEgressPolicy(ctx, inst) {
		return "delivered"
	}
	return "withheld"
}

func egressPolicyPublished(status policy.Status) bool {
	return status == policy.StatusObservePublished || status == policy.StatusBlockPublished
}

func sanitizeLayerResults(items []*agentv1.LayerResult) []map[string]string {
	out := make([]map[string]string, 0, len(items))
	for i, item := range items {
		if i >= maxEgressLayerItems {
			break
		}
		out = append(out, map[string]string{
			"layer":  clipText(item.GetLayer()),
			"state":  clipText(item.GetState()),
			"reason": clipText(item.GetReason()),
		})
	}
	return out
}

func sanitizeObserved(ev *agentv1.ObservedEvidence) map[string]any {
	if ev == nil {
		return map[string]any{}
	}
	return map[string]any{
		"state":           clipText(ev.GetState()),
		"evidence_source": clipText(ev.GetEvidenceSource()),
		"at_unix_nano":    ev.GetAtUnixNano(),
	}
}

func sanitizeDrift(items []string) []string {
	out := make([]string, 0, len(items))
	for i, item := range items {
		if i >= maxEgressDriftItems {
			break
		}
		if clipped := clipText(item); clipped != "" {
			out = append(out, clipped)
		}
	}
	return out
}

func clipText(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > maxEgressTextLength {
		return value[:maxEgressTextLength]
	}
	return value
}

func timeFromUnixNano(value int64) time.Time {
	if value <= 0 {
		return time.Now().UTC()
	}
	return time.Unix(0, value).UTC()
}
