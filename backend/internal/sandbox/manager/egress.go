package manager

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func (s *Service) CreateEgressPolicy(ctx context.Context, orgID, name string, rules []protocol.EgressRule) (protocol.EgressPolicy, error) {
	p := protocol.EgressPolicy{OrganizationID: orgID, Name: name, Rules: rules}
	if err := protocol.ValidateEgressPolicy(p); err != nil {
		return protocol.EgressPolicy{}, err
	}
	return s.store.CreateEgressPolicy(ctx, p)
}

func (s *Service) UpdateEgressPolicy(ctx context.Context, orgID, id, name string, rules []protocol.EgressRule) (protocol.EgressPolicy, error) {
	p := protocol.EgressPolicy{ID: id, OrganizationID: orgID, Name: name, Rules: rules}
	if err := protocol.ValidateEgressPolicy(p); err != nil {
		return protocol.EgressPolicy{}, err
	}
	return s.store.UpdateEgressPolicy(ctx, p)
}

func (s *Service) DeleteEgressPolicy(ctx context.Context, orgID, id string) error {
	return s.store.DeleteEgressPolicy(ctx, orgID, id)
}

func (s *Service) EgressPolicies(ctx context.Context, orgID string) ([]protocol.EgressPolicy, error) {
	return s.store.ListEgressPolicies(ctx, orgID)
}

func (s *Service) EgressPolicy(ctx context.Context, orgID, id string) (protocol.EgressPolicy, error) {
	return s.store.GetEgressPolicy(ctx, orgID, id)
}

// ResolveEgress 供受 mTLS 保护的 Gateway 查询某个沙箱允许的目标。未绑定
// 策略的沙箱返回空规则，Gateway 必须按默认拒绝处理，而不是放行全部。
func (s *Service) ResolveEgress(ctx context.Context, sandboxID string) (protocol.SandboxEgress, error) {
	sb, err := s.store.GetSandboxByID(ctx, sandboxID)
	if err != nil {
		return protocol.SandboxEgress{}, err
	}
	out := protocol.SandboxEgress{SandboxID: sb.ID, OrganizationID: sb.OrganizationID, PolicyID: sb.NetworkPolicy}
	if sb.NetworkPolicy == "" {
		return out, nil
	}
	p, err := s.store.GetEgressPolicy(ctx, sb.OrganizationID, sb.NetworkPolicy)
	if err != nil {
		if errors.Is(err, protocol.ErrEgressPolicyNotFound) {
			// 策略被删除或引用了不存在的 ID 时不能回退为默认放行。
			return out, protocol.ErrEgressPolicyNotFound
		}
		return protocol.SandboxEgress{}, err
	}
	out.Rules = p.Rules
	return out, nil
}

// RecordNetworkEventBySandbox 由受 mTLS 保护的 Egress Gateway 上报单次
// 决策；组织归属由 Manager 从沙箱记录解析，Gateway 不能指定其他租户。
func (s *Service) RecordNetworkEventBySandbox(ctx context.Context, sandboxID string, ev protocol.NetworkEvent) error {
	sb, err := s.store.GetSandboxByID(ctx, sandboxID)
	if err != nil {
		return err
	}
	ev.OrganizationID = sb.OrganizationID
	ev.SandboxID = sb.ID
	if ev.Direction == "" {
		ev.Direction = "egress"
	}
	if ev.Protocol == "" {
		ev.Protocol = "tcp"
	}
	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = s.now()
	}
	if ev.Decision != "allow" && ev.Decision != "deny" {
		return errors.New("network decision 必须是 allow 或 deny")
	}
	return s.store.AddNetworkEvent(ctx, ev)
}
