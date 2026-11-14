package egress

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strings"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

// HostTarget is one blocked host with the ports the policy covers.
type HostTarget struct {
	Host  string
	Ports []int
}

// HostResolution records what the IP-rule layer could resolve for one host.
type HostResolution struct {
	Host      string
	Addresses []netip.Addr
	State     string // resolved, unresolved, wildcard
	Reason    string
}

// ApplyIPRules resolves the blocked hosts and installs explicit deny rules in
// the platform firewall. Wildcards cannot be enumerated and are reported, not
// silently dropped.
func ApplyIPRules(ctx context.Context, targets []HostTarget, resolver *Resolver, protected []platformegress.ProtectedEndpoint) (LayerResult, []HostResolution, error) {
	plan, result, resolutions, err := buildIPRules(ctx, targets, resolver, protected)
	if err != nil || len(plan.Rules) == 0 {
		return result, resolutions, err
	}
	if _, err := platformegress.Apply(ctx, plan); err != nil {
		result.State = StateFailed
		result.Reason = clipReason(err.Error())
		return result, resolutions, err
	}
	return result, resolutions, nil
}

// buildIPRules 负责解析与编译，不直接写入防火墙；协调器路径和旧平台直调
// 共用同一份结果，避免两套逻辑漂移。
func buildIPRules(ctx context.Context, targets []HostTarget, resolver *Resolver, protected []platformegress.ProtectedEndpoint) (platformegress.Plan, LayerResult, []HostResolution, error) {
	result := LayerResult{Layer: "ip_rules"}
	protNets := protectedNetworks(protected)
	rules := make([]platformegress.Rule, 0, len(targets)*4)
	resolutions := make([]HostResolution, 0, len(targets))
	conflicts := 0
	unresolved := 0
	for _, target := range targets {
		host := NormalizeHost(target.Host)
		if IsWildcard(host) {
			resolutions = append(resolutions, HostResolution{Host: host, State: "wildcard", Reason: "通配主机无法展开为 IP 规则"})
			unresolved++
			continue
		}
		addrs, err := resolver.Resolve(ctx, host)
		if err != nil || len(addrs) == 0 {
			resolutions = append(resolutions, HostResolution{Host: host, State: "unresolved", Reason: "解析失败"})
			unresolved++
			continue
		}
		resolutions = append(resolutions, HostResolution{Host: host, Addresses: addrs, State: "resolved"})
		ports := target.Ports
		if len(ports) == 0 {
			ports = []int{80, 443}
		}
		for _, addr := range addrs {
			for _, port := range ports {
				if intersectsProtected(addr, port, protNets) {
					conflicts++
					if runtime.GOOS == "windows" {
						// Windows block rules win over allow rules, so a deny that
						// overlaps the control plane would lock the agent out.
						resolutions[len(resolutions)-1].Reason = "safety_conflict"
						continue
					}
				}
				rules = append(rules, platformegress.Rule{
					CIDR:     addr.String(),
					Port:     port,
					Protocol: string(platformegress.ProtocolAny),
					Action:   string(platformegress.ActionDeny),
					Comment:  "axivow:model-egress",
				})
			}
		}
	}
	if len(rules) == 0 {
		result.State = StateOff
		if unresolved > 0 {
			result.State = StateUnsupported
			result.Reason = "没有可用的 IP 规则（主机未解析或为通配）"
		}
		return platformegress.Plan{}, result, resolutions, nil
	}
	spec := platformegress.Spec{
		Enabled:       true,
		DefaultAction: string(platformegress.ActionAllow),
		Rules:         rules,
	}
	plan, err := platformegress.Compile(spec, protected)
	if err != nil {
		result.State = StateFailed
		result.Reason = "生成出口规则失败"
		return platformegress.Plan{}, result, resolutions, err
	}
	result.State = StateApplied
	if unresolved > 0 || conflicts > 0 {
		result.State = StatePartial
		result.Reason = fmt.Sprintf("%d 个主机未解析或为通配，%d 条规则与保护地址冲突", unresolved, conflicts)
	}
	return plan, result, resolutions, nil
}

// RevertIPRules removes the Axivow firewall rules.
func RevertIPRules(ctx context.Context) (LayerResult, error) {
	result := LayerResult{Layer: "ip_rules"}
	if err := platformegress.Restore(ctx); err != nil {
		result.State = StateFailed
		result.Reason = clipReason(err.Error())
		return result, err
	}
	result.State = StateReverted
	return result, nil
}

type protectedNetwork struct {
	network *net.IPNet
	port    int
}

func protectedNetworks(endpoints []platformegress.ProtectedEndpoint) []protectedNetwork {
	out := make([]protectedNetwork, 0, len(endpoints))
	for _, endpoint := range endpoints {
		_, network, err := net.ParseCIDR(endpoint.CIDR)
		if err != nil {
			continue
		}
		out = append(out, protectedNetwork{network: network, port: endpoint.Port})
	}
	return out
}

func intersectsProtected(addr netip.Addr, port int, protected []protectedNetwork) bool {
	ip := net.IP(addr.AsSlice())
	for _, item := range protected {
		if !item.network.Contains(ip) {
			continue
		}
		if item.port == 0 || item.port == port {
			return true
		}
	}
	return false
}

func clipReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if len(reason) > 200 {
		return reason[:200]
	}
	return reason
}
