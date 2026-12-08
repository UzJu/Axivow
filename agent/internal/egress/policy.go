// Package egress applies the platform model-endpoint egress policy on the
// endpoint and reports what each layer actually did. It never claims a block
// without an applied layer or an observed decision.
package egress

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const (
	ActionAllow   = "allow"
	ActionBlock   = "block"
	ActionObserve = "observe"

	LayerModeEnforce = "enforce"
	LayerModeObserve = "observe"
	LayerModeOff     = "off"

	FailHold   = "hold"
	FailRevert = "revert"

	maxRules        = 128
	maxHostsPerRule = 256
	maxHostEntries  = 4096
	maxDriftItems   = 16
	maxReasonLength = 200
)

// Policy is the agent-side view of spec.runtime.egress. It mirrors the
// backend document but is deliberately independent of the backend package.
type Policy struct {
	Revision string `yaml:"revision" json:"revision"`
	// Mode 是后端发布 egress 策略时记录的生效模式（block/observe）。旧后端
	// 不下发该字段；调用方应回退到 bundle 的 runtime mode。
	Mode               string `yaml:"mode,omitempty" json:"mode,omitempty"`
	DefaultAction      string `yaml:"default_action" json:"default_action"`
	UnknownClassAction string `yaml:"unknown_class_action" json:"unknown_class_action"`
	// Notice is an optional custom interception message. Nil keeps the
	// built-in text and old bundles unchanged.
	Notice      *Notice     `yaml:"notice,omitempty" json:"notice,omitempty"`
	Rules       []Rule      `yaml:"rules" json:"rules"`
	Enforcement Enforcement `yaml:"enforcement" json:"enforcement"`
}

// PublishMode 返回后端发布该策略时的生效模式；缺失或非法时使用 fallback。
func (p Policy) PublishMode(fallback string) string {
	switch p.Mode {
	case "block", "observe":
		return p.Mode
	default:
		return fallback
	}
}

type Rule struct {
	ID             string   `yaml:"id" json:"id"`
	Action         string   `yaml:"action" json:"action"`
	Hosts          []string `yaml:"hosts" json:"hosts"`
	Ports          []int    `yaml:"ports" json:"ports"`
	AddressClasses []string `yaml:"address_classes,omitempty" json:"address_classes,omitempty"`
	Products       []string `yaml:"products,omitempty" json:"products,omitempty"`
	// Endpoints scopes the rule to endpoint installations. Empty means every
	// endpoint; a rule that names other installations is dropped before the
	// policy is applied.
	Endpoints []string `yaml:"endpoints,omitempty" json:"endpoints,omitempty"`
	// Processes scopes the rule to an executable path or basename. Only the
	// proxy can attribute a connection to a process; DNS/IP layers skip these
	// rules rather than block every process.
	Processes []string `yaml:"processes,omitempty" json:"processes,omitempty"`
	Reason    string   `yaml:"reason,omitempty" json:"reason,omitempty"`
}

type Enforcement struct {
	Config   string `yaml:"config" json:"config"`
	DNS      string `yaml:"dns" json:"dns"`
	IPRules  string `yaml:"ip_rules" json:"ip_rules"`
	Proxy    string `yaml:"proxy" json:"proxy"`
	FailMode string `yaml:"fail_mode" json:"fail_mode"`
}

// DefaultPolicy blocks nothing and leaves every layer off.
func DefaultPolicy() Policy {
	return Policy{
		Revision:           "0",
		DefaultAction:      ActionAllow,
		UnknownClassAction: ActionObserve,
		Rules:              []Rule{},
		Enforcement: Enforcement{
			Config: LayerModeOff, DNS: LayerModeOff, IPRules: LayerModeOff, Proxy: LayerModeOff,
			FailMode: FailHold,
		},
	}
}

// Validate enforces the same bounds as the backend so a hand-edited or
// downgraded policy cannot expand into unbounded local rules.
func (p Policy) Validate() error {
	if strings.TrimSpace(p.Revision) == "" {
		return errors.New("egress.revision 不能为空")
	}
	if !validAction(p.DefaultAction) || !validAction(p.UnknownClassAction) {
		return errors.New("egress 默认动作必须是 allow、block 或 observe")
	}
	if p.DefaultAction == ActionBlock && p.UnknownClassAction == ActionAllow {
		return errors.New("default_action=block 时 unknown_class_action 不能是 allow")
	}
	if p.Notice != nil {
		if err := p.Notice.Validate(); err != nil {
			return err
		}
	}
	if err := p.Enforcement.Validate(); err != nil {
		return err
	}
	if len(p.Rules) > maxRules {
		return fmt.Errorf("egress.rules 超过 %d 条", maxRules)
	}
	seen := map[string]bool{}
	total := 0
	for i, rule := range p.Rules {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("egress.rules[%d]: %w", i, err)
		}
		if seen[rule.ID] {
			return fmt.Errorf("egress.rules[%d].id 重复", i)
		}
		seen[rule.ID] = true
		total += len(rule.Hosts)
	}
	if total > maxHostEntries {
		return fmt.Errorf("egress 主机条目超过 %d 个", maxHostEntries)
	}
	return nil
}

func (e Enforcement) Validate() error {
	for name, value := range map[string]string{
		"config": e.Config, "dns": e.DNS, "ip_rules": e.IPRules, "proxy": e.Proxy,
	} {
		if value != LayerModeEnforce && value != LayerModeObserve && value != LayerModeOff {
			return fmt.Errorf("egress.enforcement.%s 必须是 enforce、observe 或 off", name)
		}
	}
	if e.FailMode != FailHold && e.FailMode != FailRevert {
		return errors.New("egress.enforcement.fail_mode 必须是 hold 或 revert")
	}
	return nil
}

func (r Rule) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return errors.New("id 不能为空")
	}
	if !validAction(r.Action) {
		return errors.New("action 必须是 allow、block 或 observe")
	}
	if len(r.Hosts) == 0 || len(r.Hosts) > maxHostsPerRule {
		return fmt.Errorf("hosts 必须为 1 到 %d 个", maxHostsPerRule)
	}
	for _, host := range r.Hosts {
		if err := ValidateHost(host); err != nil {
			return err
		}
	}
	for _, port := range r.Ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("port 无效: %d", port)
		}
	}
	if len(r.Processes) > 16 {
		return errors.New("processes 最多 16 个")
	}
	for _, process := range r.Processes {
		process = strings.TrimSpace(process)
		if process == "" || len(process) > 512 || strings.ContainsAny(process, "\x00\n\r") {
			return fmt.Errorf("process 无效: %q", process)
		}
	}
	if len(r.Endpoints) > 256 {
		return errors.New("endpoints 最多 256 个")
	}
	for _, endpoint := range r.Endpoints {
		endpoint = strings.TrimSpace(endpoint)
		if endpoint == "" || len(endpoint) > 128 || strings.ContainsAny(endpoint, " \t\r\n\x00/\\?#") {
			return fmt.Errorf("endpoint 无效: %q", endpoint)
		}
	}
	if len([]rune(r.Reason)) > maxReasonLength {
		return errors.New("reason 过长")
	}
	return nil
}

// ValidateHost accepts an exact hostname or a single leading "*." wildcard.
func ValidateHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("host 不能为空")
	}
	if strings.ContainsAny(host, "/:@?# ") {
		return fmt.Errorf("host 不能包含 scheme、路径、端口或查询串: %q", host)
	}
	name := strings.TrimPrefix(host, "*.")
	if name == "" {
		return errors.New("通配 host 缺少域名")
	}
	if strings.Contains(name, "*") {
		return fmt.Errorf("只支持前置 *. 通配: %q", host)
	}
	if len(name) > 253 {
		return errors.New("host 过长")
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("host 标签无效: %q", host)
		}
		for i, r := range label {
			ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
			if !ok {
				return fmt.Errorf("host 标签无效: %q", host)
			}
			if (i == 0 || i == len(label)-1) && r == '-' {
				return fmt.Errorf("host 标签无效: %q", host)
			}
		}
	}
	return nil
}

// Clamp downgrades block actions to observe when the effective mode is not
// block. The agent re-applies this so a backend mode mismatch cannot block.
func (p Policy) Clamp(mode string) Policy {
	if mode == "block" {
		return p
	}
	clamp := func(action string) string {
		if action == ActionBlock {
			return ActionObserve
		}
		return action
	}
	out := p
	out.DefaultAction = clamp(p.DefaultAction)
	out.UnknownClassAction = clamp(p.UnknownClassAction)
	out.Rules = make([]Rule, len(p.Rules))
	for i, rule := range p.Rules {
		rule.Action = clamp(rule.Action)
		out.Rules[i] = rule
	}
	return out
}

// Normalize lowercases and de-duplicates hosts and sorts rules.
func (p Policy) Normalize() Policy {
	out := p
	if p.Notice != nil {
		// 空模板等价于内置文案；丢弃空块，保持策略副本干净。
		if blocked := strings.TrimSpace(p.Notice.Blocked); blocked != "" {
			out.Notice = &Notice{Blocked: blocked}
		} else {
			out.Notice = nil
		}
	}
	out.Rules = make([]Rule, len(p.Rules))
	for i, rule := range p.Rules {
		seen := map[string]bool{}
		hosts := make([]string, 0, len(rule.Hosts))
		for _, host := range rule.Hosts {
			h := NormalizeHost(host)
			if h == "" || seen[h] {
				continue
			}
			seen[h] = true
			hosts = append(hosts, h)
		}
		rule.Hosts = hosts
		if len(rule.Ports) == 0 {
			rule.Ports = []int{80, 443}
		}
		if len(rule.Endpoints) > 0 {
			seenEndpoints := map[string]bool{}
			endpoints := make([]string, 0, len(rule.Endpoints))
			for _, endpoint := range rule.Endpoints {
				endpoint = strings.TrimSpace(endpoint)
				if endpoint == "" || seenEndpoints[endpoint] {
					continue
				}
				seenEndpoints[endpoint] = true
				endpoints = append(endpoints, endpoint)
			}
			sort.Strings(endpoints)
			rule.Endpoints = endpoints
		}
		out.Rules[i] = rule
	}
	sort.SliceStable(out.Rules, func(i, j int) bool { return out.Rules[i].ID < out.Rules[j].ID })
	return out
}

// ForInstallation drops rules scoped to other endpoints. An empty endpoints
// list means the rule applies to every installation.
func (p Policy) ForInstallation(installationID string) Policy {
	out := p
	out.Rules = make([]Rule, 0, len(p.Rules))
	for _, rule := range p.Rules {
		if len(rule.Endpoints) == 0 || slices.Contains(rule.Endpoints, installationID) {
			out.Rules = append(out.Rules, rule)
		}
	}
	return out
}

// HasBlock reports whether any action can deny traffic.
func (p Policy) HasBlock() bool {
	if p.DefaultAction == ActionBlock || p.UnknownClassAction == ActionBlock {
		return true
	}
	for _, rule := range p.Rules {
		if rule.Action == ActionBlock {
			return true
		}
	}
	return false
}

// Decision is the policy outcome for one (host, product) pair.
type Decision struct {
	Expectation string
	RuleID      string
	Reason      string
	Matched     bool
}

// Decide matches one host against the policy without process attribution.
// Process-scoped rules do not apply: the DNS/IP layers cannot attribute a
// connection, so they must use the proxy.
func (p Policy) Decide(host, product string) Decision {
	return p.DecideForProcess(host, product, "")
}

// DecideForProcess matches one host for a specific process path/basename.
// Rules without processes apply to every process; rules with processes only
// apply when the supplied process matches. An empty process therefore skips
// every process-scoped rule.
func (p Policy) DecideForProcess(host, product, process string) Decision {
	host = NormalizeHost(host)
	process = strings.TrimSpace(process)
	best := Decision{Expectation: p.DefaultAction}
	if best.Expectation == "" {
		best.Expectation = ActionAllow
	}
	rank := func(action string) int {
		switch action {
		case ActionBlock:
			return 2
		case ActionObserve:
			return 1
		default:
			return 0
		}
	}
	for _, rule := range p.Rules {
		if !ruleAppliesToProduct(rule, product) ||
			!ruleAppliesToProcess(rule, process) ||
			!ruleMatchesHost(rule, host) {
			continue
		}
		if rank(rule.Action) > rank(best.Expectation) {
			best = Decision{Expectation: rule.Action, RuleID: rule.ID, Reason: rule.Reason, Matched: true}
		}
	}
	return best
}

func ruleAppliesToProcess(rule Rule, process string) bool {
	if len(rule.Processes) == 0 {
		return true
	}
	if process == "" {
		return false
	}
	base := filepath.Base(process)
	for _, candidate := range rule.Processes {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == process || candidate == base {
			return true
		}
		if filepath.Base(candidate) == base {
			return true
		}
	}
	return false
}

func ruleAppliesToProduct(rule Rule, product string) bool {
	if len(rule.Products) == 0 {
		return true
	}
	for _, candidate := range rule.Products {
		if strings.EqualFold(candidate, product) {
			return true
		}
	}
	return false
}

func ruleMatchesHost(rule Rule, host string) bool {
	for _, pattern := range rule.Hosts {
		if hostMatches(pattern, host) {
			return true
		}
	}
	return false
}

func hostMatches(pattern, host string) bool {
	pattern = NormalizeHost(pattern)
	if pattern == host {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := strings.TrimPrefix(pattern, "*.")
		return strings.HasSuffix(host, "."+suffix)
	}
	return false
}

// BlocksHost reports whether any host-scoped block rule matches regardless of
// product. Process-scoped rules are skipped: the DNS layer cannot attribute.
func (p Policy) BlocksHost(host string) bool {
	host = NormalizeHost(host)
	for _, rule := range p.Rules {
		if rule.Action != ActionBlock || len(rule.Processes) > 0 || len(rule.Products) > 0 {
			continue
		}
		if ruleMatchesHost(rule, host) {
			return true
		}
	}
	return false
}

// NormalizeHost lowercases and strips the trailing dot.
func NormalizeHost(host string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

// IsWildcard reports whether the pattern needs a DNS-layer wildcard match.
func IsWildcard(host string) bool {
	return strings.HasPrefix(host, "*.")
}

func validAction(value string) bool {
	return value == ActionAllow || value == ActionBlock || value == ActionObserve
}
