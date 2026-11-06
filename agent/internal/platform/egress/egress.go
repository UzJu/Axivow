// Package egress 把本地 YAML 中的系统层出口规则编译为确定性的执行计划，
// 再由各 OS 适配器（pf / nftables / netsh）原子应用。它只支持 IP/CIDR + 端口，
// 域名规则明确不受支持，不会把域名需求当成已覆盖。
package egress

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"unicode/utf8"
)

// Action 是规则动作。拒绝规则优先于允许规则。
type Action string

const (
	ActionAllow Action = "allow"
	ActionDeny  Action = "deny"
)

// Protocol 是传输层协议；any 表示 TCP 与 UDP（以及未列出的协议）。
type Protocol string

const (
	ProtocolTCP Protocol = "tcp"
	ProtocolUDP Protocol = "udp"
	ProtocolAny Protocol = "any"
)

const (
	// MaxRules 限制单份配置的规则条数，避免生成过大防火墙规则集。
	MaxRules = 256
	// MaxCommentLength 限制注释长度，注释会写入防火墙规则文本。
	MaxCommentLength = 200

	// RuleSetMarker 写入生成规则文件的首行注释，便于识别 Axivow 自有的规则集。
	RuleSetMarker = "axivow-egress-v1"

	// LoopbackComment / ProtectedComment / DefaultDenyComment 标记系统生成的保护规则。
	LoopbackComment    = "axivow:loopback"
	ProtectedComment   = "axivow:protected"
	DefaultDenyComment = "axivow:default-deny"
)

// Rule 是 YAML 中 runtime.egress.rules 的一项。CIDR 同时接受裸 IP。
type Rule struct {
	CIDR     string `yaml:"cidr" json:"cidr"`
	Port     int    `yaml:"port" json:"port"`
	Protocol string `yaml:"protocol" json:"protocol"`
	Action   string `yaml:"action" json:"action"`
	Comment  string `yaml:"comment" json:"comment"`
}

// Spec 是 runtime.egress 的本地策略。它只来自 YAML，不接受环境变量或后端策略。
type Spec struct {
	Enabled       bool
	DefaultAction string
	Rules         []Rule
}

// ProtectedEndpoint 是必须显式放行的端点（loopback 由 Compile 自动加入）。
// 调用方负责在应用前把 backend/模型端点解析为 IP/CIDR；域名规则不受支持。
type ProtectedEndpoint struct {
	CIDR     string
	Port     int
	Protocol string
	Comment  string
}

// CompiledRule 是已归一化、可直接渲染为 OS 命令的规则。Network 为 nil 表示
// 默认拒绝（匹配所有地址族）。
type CompiledRule struct {
	Network  *net.IPNet
	Port     int
	Protocol Protocol
	Action   Action
	Comment  string
}

// Plan 是确定性的执行计划。Rules 已按“保护规则 → 拒绝规则 → 允许规则 →
// 默认拒绝”排序，OS 适配器必须保持该顺序（首条匹配生效的平台上拒绝优先）。
type Plan struct {
	DefaultAction Action
	Rules         []CompiledRule
}

// Result 描述一次 OS 规则应用结果，只用于日志/事件，不代表流量已被验证阻断。
type Result struct {
	OS            string
	Target        string
	RuleCount     int
	DefaultAction Action
}

// Summary 返回不含敏感内容的日志摘要。
func (p Plan) Summary() string {
	return fmt.Sprintf("default_action=%s rules=%d", p.DefaultAction, len(p.Rules))
}

// EffectiveDefaultAction 返回生效的默认动作；空值按 allow 处理，但 enabled=true
// 时空值会在 ValidateSpec 中被拒绝，因此这里只服务禁用状态。
func (s Spec) EffectiveDefaultAction() Action {
	if s.DefaultAction == "" {
		return ActionAllow
	}
	return Action(s.DefaultAction)
}

// ValidateSpec 严格校验本地出口配置。未知字段由 YAML KnownFields 拒绝；这里校验
// CIDR、端口、协议、动作、注释与规则数量。域名/主机名会被明确拒绝并说明不受支持。
func ValidateSpec(spec Spec) error {
	if len(spec.Rules) > MaxRules {
		return fmt.Errorf("runtime.egress.rules 最多 %d 条，实际 %d 条", MaxRules, len(spec.Rules))
	}
	if spec.DefaultAction == "" {
		if spec.Enabled {
			return fmt.Errorf("runtime.egress.default_action 在 enabled=true 时必填（allow|deny）")
		}
	} else if !isValidAction(spec.DefaultAction) {
		return fmt.Errorf("runtime.egress.default_action 必须是 allow 或 deny，实际 %q", spec.DefaultAction)
	}
	for i, rule := range spec.Rules {
		if err := validateRule(i, rule); err != nil {
			return err
		}
	}
	return nil
}

func validateRule(index int, rule Rule) error {
	prefix := fmt.Sprintf("runtime.egress.rules[%d]", index)
	if _, err := parseNetwork(rule.CIDR); err != nil {
		return fmt.Errorf("%s.cidr: %w", prefix, err)
	}
	if rule.Port < 0 || rule.Port > 65535 {
		return fmt.Errorf("%s.port 必须在 0 到 65535 之间（0 表示任意端口），实际 %d", prefix, rule.Port)
	}
	if !isValidProtocol(rule.Protocol) {
		return fmt.Errorf("%s.protocol 必须是 tcp、udp 或 any，实际 %q", prefix, rule.Protocol)
	}
	if !isValidAction(rule.Action) {
		return fmt.Errorf("%s.action 必须是 allow 或 deny，实际 %q", prefix, rule.Action)
	}
	if err := validateComment(rule.Comment); err != nil {
		return fmt.Errorf("%s.comment: %w", prefix, err)
	}
	return nil
}

func validateProtected(index int, endpoint ProtectedEndpoint) error {
	prefix := fmt.Sprintf("runtime.egress.protected[%d]", index)
	if _, err := parseNetwork(endpoint.CIDR); err != nil {
		return fmt.Errorf("%s.cidr: %w", prefix, err)
	}
	if endpoint.Port < 0 || endpoint.Port > 65535 {
		return fmt.Errorf("%s.port 必须在 0 到 65535 之间，实际 %d", prefix, endpoint.Port)
	}
	if endpoint.Protocol != "" && !isValidProtocol(endpoint.Protocol) {
		return fmt.Errorf("%s.protocol 必须是 tcp、udp 或 any，实际 %q", prefix, endpoint.Protocol)
	}
	if err := validateComment(endpoint.Comment); err != nil {
		return fmt.Errorf("%s.comment: %w", prefix, err)
	}
	return nil
}

func isValidAction(value string) bool {
	return value == string(ActionAllow) || value == string(ActionDeny)
}

func isValidProtocol(value string) bool {
	return value == string(ProtocolTCP) || value == string(ProtocolUDP) || value == string(ProtocolAny)
}

func validateComment(comment string) error {
	if utf8.RuneCountInString(comment) > MaxCommentLength {
		return fmt.Errorf("注释最多 %d 个字符", MaxCommentLength)
	}
	for _, r := range comment {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("注释不能包含换行或控制字符")
		}
	}
	return nil
}

// parseNetwork 接受 CIDR 或裸 IP，返回归一化后的网络。域名/主机名返回明确错误。
func parseNetwork(value string) (*net.IPNet, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, fmt.Errorf("cidr 不能为空")
	}
	if strings.Contains(value, "/") {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("无效 CIDR %q（仅支持 IP/CIDR 字面量）", value)
		}
		return network, nil
	}
	ip := net.ParseIP(value)
	if ip == nil {
		return nil, fmt.Errorf("不支持域名或主机名 %q（unsupported）：仅支持 IP/CIDR + 端口", value)
	}
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}, nil
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, nil
}

// Compile 把配置与受保护端点编译为确定性计划。保护规则（loopback、backend、
// 模型端点）始终排在用户规则之前：拒绝规则优先于允许规则，但不能把 Agent
// 自己或控制平面锁死。default_action=deny 时最后追加一条默认拒绝。
func Compile(spec Spec, protected []ProtectedEndpoint) (Plan, error) {
	if err := ValidateSpec(spec); err != nil {
		return Plan{}, err
	}
	plan := Plan{DefaultAction: spec.EffectiveDefaultAction()}
	if !spec.Enabled {
		return plan, nil
	}

	protectedRules := []CompiledRule{
		loopbackRule("127.0.0.0/8"),
		loopbackRule("::1/128"),
	}
	for i, endpoint := range protected {
		if err := validateProtected(i, endpoint); err != nil {
			return Plan{}, err
		}
		network, _ := parseNetwork(endpoint.CIDR)
		protocol := endpoint.Protocol
		if protocol == "" {
			protocol = string(ProtocolAny)
		}
		comment := strings.TrimSpace(endpoint.Comment)
		if comment == "" {
			comment = ProtectedComment
		}
		protectedRules = append(protectedRules, CompiledRule{
			Network:  network,
			Port:     endpoint.Port,
			Protocol: Protocol(protocol),
			Action:   ActionAllow,
			Comment:  comment,
		})
	}
	sortRules(protectedRules)

	userRules := make([]CompiledRule, 0, len(spec.Rules))
	for _, rule := range spec.Rules {
		network, _ := parseNetwork(rule.CIDR)
		userRules = append(userRules, CompiledRule{
			Network:  network,
			Port:     rule.Port,
			Protocol: Protocol(rule.Protocol),
			Action:   Action(rule.Action),
			Comment:  rule.Comment,
		})
	}
	sortRules(userRules)

	plan.Rules = append(plan.Rules, protectedRules...)
	plan.Rules = append(plan.Rules, userRules...)
	if plan.DefaultAction == ActionDeny {
		plan.Rules = append(plan.Rules, CompiledRule{
			Action:   ActionDeny,
			Protocol: ProtocolAny,
			Comment:  DefaultDenyComment,
		})
	}
	plan.Rules = dedupeRules(plan.Rules)
	return plan, nil
}

func loopbackRule(cidr string) CompiledRule {
	network, _ := parseNetwork(cidr)
	return CompiledRule{Network: network, Protocol: ProtocolAny, Action: ActionAllow, Comment: LoopbackComment}
}

// sortRules 保证生成结果与输入顺序无关：拒绝优先，其次地址族、网络、端口、
// 协议与注释。
func sortRules(rules []CompiledRule) {
	sort.SliceStable(rules, func(i, j int) bool {
		a, b := rules[i], rules[j]
		if actionRank(a.Action) != actionRank(b.Action) {
			return actionRank(a.Action) < actionRank(b.Action)
		}
		if familyRank(a.Network) != familyRank(b.Network) {
			return familyRank(a.Network) < familyRank(b.Network)
		}
		if cmp := compareNetworks(a.Network, b.Network); cmp != 0 {
			return cmp < 0
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if protocolRank(a.Protocol) != protocolRank(b.Protocol) {
			return protocolRank(a.Protocol) < protocolRank(b.Protocol)
		}
		return a.Comment < b.Comment
	})
}

func actionRank(action Action) int {
	if action == ActionDeny {
		return 0
	}
	return 1
}

func familyRank(network *net.IPNet) int {
	if network == nil {
		return 0
	}
	if network.IP.To4() != nil {
		return 0
	}
	return 1
}

func compareNetworks(a, b *net.IPNet) int {
	if a == nil || b == nil {
		if a == nil && b == nil {
			return 0
		}
		if a == nil {
			return -1
		}
		return 1
	}
	aIP, bIP := a.IP, b.IP
	if a.IP.To4() != nil {
		aIP = a.IP.To4()
	}
	if b.IP.To4() != nil {
		bIP = b.IP.To4()
	}
	for i := 0; i < len(aIP) && i < len(bIP); i++ {
		if aIP[i] != bIP[i] {
			if aIP[i] < bIP[i] {
				return -1
			}
			return 1
		}
	}
	if len(aIP) != len(bIP) {
		return len(aIP) - len(bIP)
	}
	aOnes, aBits := a.Mask.Size()
	bOnes, bBits := b.Mask.Size()
	if aBits != bBits {
		return aBits - bBits
	}
	return aOnes - bOnes
}

func protocolRank(protocol Protocol) int {
	switch protocol {
	case ProtocolTCP:
		return 0
	case ProtocolUDP:
		return 1
	default:
		return 2
	}
}

func dedupeRules(rules []CompiledRule) []CompiledRule {
	seen := make(map[string]bool, len(rules))
	out := rules[:0]
	for _, rule := range rules {
		key := ruleKey(rule)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, rule)
	}
	return out
}

func ruleKey(rule CompiledRule) string {
	network := ""
	if rule.Network != nil {
		network = rule.Network.String()
	}
	return fmt.Sprintf("%s|%d|%s|%s", network, rule.Port, rule.Protocol, rule.Action)
}
