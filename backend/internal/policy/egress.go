package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// CategoryEgress is the policy category that owns model endpoint egress rules.
// It has its own draft/publish lifecycle so it cannot overwrite the runtime or
// sensitive-data policy documents.
const CategoryEgress = "egress"

// EgressPolicyKind is the YAML kind accepted by the egress policy document.
const EgressPolicyKind = "EgressPolicy"

// egressAPIVersion matches the shared axivow/v1 policy document version.
const egressAPIVersion = "axivow/v1"

const (
	EgressActionAllow   = "allow"
	EgressActionBlock   = "block"
	EgressActionObserve = "observe"

	EgressEnforce = "enforce"
	EgressObserve = "observe"
	EgressOff     = "off"

	EgressFailHold   = "hold"
	EgressFailRevert = "revert"
)

const (
	// MaxEgressRules bounds one policy document.
	MaxEgressRules = 128
	// MaxEgressHostsPerRule bounds one rule's host list.
	MaxEgressHostsPerRule = 256
	// MaxEgressHostEntries bounds the total host entries across all rules.
	MaxEgressHostEntries = 4096
	// MaxEgressNoticeLength bounds one interception notice template in runes.
	MaxEgressNoticeLength = 300
)

var (
	egressIdentifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	egressHostLabel  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	egressAddressSet = map[string]bool{
		"official": true, "aggregator": true, "self_hosted": true,
		"relay": true, "unknown": true, "mixed": true,
	}
	// egressNoticePlaceholders are the only placeholders the endpoint renders
	// in an interception notice. Unknown placeholders are rejected so a typo
	// cannot silently reach terminals.
	egressNoticePlaceholders = map[string]bool{
		"address": true, "host": true, "port": true, "rule": true,
	}
)

// EgressPolicy is the versioned, organization-owned model endpoint egress
// document. It is rendered into the runtime section of the agent bundle only
// for installations that report the egress policy capability.
type EgressPolicy struct {
	Revision           string `yaml:"revision" json:"revision"`
	DefaultAction      string `yaml:"default_action" json:"default_action"`
	UnknownClassAction string `yaml:"unknown_class_action" json:"unknown_class_action"`
	// Notice is optional. Nil keeps the endpoint's built-in interception text
	// and keeps documents that never set one byte-identical.
	Notice      *EgressNotice     `yaml:"notice,omitempty" json:"notice,omitempty"`
	Rules       []EgressRuleSpec  `yaml:"rules" json:"rules"`
	Enforcement EgressEnforcement `yaml:"enforcement" json:"enforcement"`
}

// EgressNotice customizes the message an AI Agent product shows when a
// request is blocked locally. Templates support {address}, {host}, {port} and
// {rule}; {rule} renders as the matched rule ID or "默认动作".
type EgressNotice struct {
	Blocked string `yaml:"blocked,omitempty" json:"blocked,omitempty"`
}

// EgressRuleSpec is one host/port rule. Hosts accept an exact name or a single
// leading "*." wildcard; URLs, paths and ports are rejected.
type EgressRuleSpec struct {
	ID             string   `yaml:"id" json:"id"`
	Action         string   `yaml:"action" json:"action"`
	Hosts          []string `yaml:"hosts" json:"hosts"`
	Ports          []int    `yaml:"ports" json:"ports"`
	AddressClasses []string `yaml:"address_classes,omitempty" json:"address_classes,omitempty"`
	Products       []string `yaml:"products,omitempty" json:"products,omitempty"`
	// Endpoints scopes the rule to specific endpoint installations by
	// installation ID. Empty means every endpoint in the organization; the
	// agent drops rules that do not name its own installation.
	Endpoints []string `yaml:"endpoints,omitempty" json:"endpoints,omitempty"`
	// Processes scopes the rule to the process that opens the connection:
	// an absolute executable path or an executable basename. Rules with
	// processes are enforced by the local proxy only; the DNS and IP layers
	// cannot attribute a connection to a process and skip them.
	Processes []string `yaml:"processes,omitempty" json:"processes,omitempty"`
	Reason    string   `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// EgressEnforcement selects which local enforcement layers may act and how the
// agent behaves when the policy cannot be applied or has expired.
type EgressEnforcement struct {
	Config   string `yaml:"config" json:"config"`
	DNS      string `yaml:"dns" json:"dns"`
	IPRules  string `yaml:"ip_rules" json:"ip_rules"`
	Proxy    string `yaml:"proxy" json:"proxy"`
	FailMode string `yaml:"fail_mode" json:"fail_mode"`
}

type egressPolicyDoc struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Spec       EgressPolicy `yaml:"spec"`
}

// DefaultEgressPolicy is used before an organization publishes anything. It
// blocks nothing and leaves every layer off; it is not dispatched on its own.
func DefaultEgressPolicy() EgressPolicy {
	return EgressPolicy{
		Revision:           "0",
		DefaultAction:      EgressActionAllow,
		UnknownClassAction: EgressActionObserve,
		Rules:              []EgressRuleSpec{},
		Enforcement: EgressEnforcement{
			Config: EgressOff, DNS: EgressOff, IPRules: EgressOff, Proxy: EgressOff,
			FailMode: EgressFailHold,
		},
	}
}

// ParseEgressPolicy strictly decodes an EgressPolicy document. Unknown fields
// are rejected so a typo cannot silently disable an intended rule.
func ParseEgressPolicy(raw string) (EgressPolicy, error) {
	var doc egressPolicyDoc
	dec := yaml.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return EgressPolicy{}, fmt.Errorf("解析出口策略 YAML: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return EgressPolicy{}, errors.New("出口策略只能包含一个 YAML 文档")
	}
	if doc.APIVersion != egressAPIVersion {
		return EgressPolicy{}, fmt.Errorf("apiVersion 必须是 %s", egressAPIVersion)
	}
	if doc.Kind != EgressPolicyKind {
		return EgressPolicy{}, fmt.Errorf("kind 必须是 %s", EgressPolicyKind)
	}
	p := doc.Spec
	if p.Rules == nil {
		p.Rules = []EgressRuleSpec{}
	}
	// 旧修订可能仍带层级 observe。它从未落地任何规则，这里统一归并为 off
	// 后再校验，避免历史文档因枚举收窄而无法解析或下发。
	p = p.Normalize()
	if err := p.Validate(); err != nil {
		return EgressPolicy{}, err
	}
	return p, nil
}

// RenderEgressPolicy serializes a policy into the canonical document form used
// for storage and signing. Field order is fixed by the struct definitions.
func RenderEgressPolicy(p EgressPolicy) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	doc := egressPolicyDoc{APIVersion: egressAPIVersion, Kind: EgressPolicyKind, Spec: p}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("渲染出口策略: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("渲染出口策略: %w", err)
	}
	return buf.String(), nil
}

// Validate enforces field ranges and rejects host syntax the agent cannot
// express (URLs, paths, ports embedded in the host, unbounded wildcards).
func (p EgressPolicy) Validate() error {
	if !egressIdentifier.MatchString(p.Revision) {
		return errors.New("egress.revision 无效")
	}
	if !validEgressAction(p.DefaultAction) {
		return errors.New("egress.default_action 必须是 allow、block 或 observe")
	}
	if !validEgressAction(p.UnknownClassAction) {
		return errors.New("egress.unknown_class_action 必须是 allow、block 或 observe")
	}
	if p.DefaultAction == EgressActionBlock && p.UnknownClassAction == EgressActionAllow {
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
	if len(p.Rules) > MaxEgressRules {
		return fmt.Errorf("egress.rules 最多 %d 条，实际 %d 条", MaxEgressRules, len(p.Rules))
	}
	seen := map[string]bool{}
	totalHosts := 0
	for i, rule := range p.Rules {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("egress.rules[%d]: %w", i, err)
		}
		if seen[rule.ID] {
			return fmt.Errorf("egress.rules[%d].id 重复: %s", i, rule.ID)
		}
		seen[rule.ID] = true
		totalHosts += len(rule.Hosts)
	}
	if totalHosts > MaxEgressHostEntries {
		return fmt.Errorf("egress 主机条目最多 %d 个，实际 %d 个", MaxEgressHostEntries, totalHosts)
	}
	return nil
}

func (e EgressEnforcement) Validate() error {
	for name, value := range map[string]string{
		"config": e.Config, "dns": e.DNS, "ip_rules": e.IPRules, "proxy": e.Proxy,
	} {
		if !validLayerMode(value) {
			return fmt.Errorf("egress.enforcement.%s 必须是 enforce 或 off", name)
		}
	}
	if e.FailMode != EgressFailHold && e.FailMode != EgressFailRevert {
		return errors.New("egress.enforcement.fail_mode 必须是 hold 或 revert")
	}
	return nil
}

// Validate bounds the notice template and rejects placeholders the endpoint
// cannot render, so a typo is caught at draft time instead of on terminals.
func (n EgressNotice) Validate() error {
	return ValidateNoticeText(n.Blocked)
}

// ValidateNoticeText applies the same rules to every notice template.
func ValidateNoticeText(text string) error {
	if len([]rune(text)) > MaxEgressNoticeLength {
		return fmt.Errorf("egress.notice.blocked 最多 %d 个字符", MaxEgressNoticeLength)
	}
	for _, r := range text {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return errors.New("egress.notice.blocked 不能包含换行或控制字符")
		}
	}
	rest := text
	for {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			if strings.ContainsRune(rest, '}') {
				return errors.New("egress.notice.blocked 占位符缺少 {")
			}
			return nil
		}
		closing := strings.IndexByte(rest[open+1:], '}')
		if closing < 0 {
			return errors.New("egress.notice.blocked 占位符缺少 }")
		}
		name := rest[open+1 : open+1+closing]
		if !egressNoticePlaceholders[name] {
			return fmt.Errorf("egress.notice.blocked 不支持的占位符 {%s}；只能使用 {address}、{host}、{port}、{rule}", name)
		}
		rest = rest[open+1+closing+1:]
	}
}

// Validate checks one rule. Hosts are lowercased and normalized before this
// point; validation is intentionally strict about what the agent can enforce.
func (r EgressRuleSpec) Validate() error {
	if !egressIdentifier.MatchString(r.ID) {
		return errors.New("id 无效")
	}
	if !validEgressAction(r.Action) {
		return errors.New("action 必须是 allow、block 或 observe")
	}
	if len(r.Hosts) == 0 {
		return errors.New("hosts 不能为空")
	}
	if len(r.Hosts) > MaxEgressHostsPerRule {
		return fmt.Errorf("hosts 最多 %d 个", MaxEgressHostsPerRule)
	}
	for _, host := range r.Hosts {
		if err := validateEgressHost(host); err != nil {
			return err
		}
	}
	for _, port := range r.Ports {
		if port < 1 || port > 65535 {
			return fmt.Errorf("ports 必须在 1 到 65535 之间，实际 %d", port)
		}
	}
	for _, class := range r.AddressClasses {
		if !egressAddressSet[class] {
			return fmt.Errorf("不支持的 address_class: %s", class)
		}
	}
	if len(r.Products) > 32 {
		return errors.New("products 最多 32 个")
	}
	for _, product := range r.Products {
		if !egressIdentifier.MatchString(product) {
			return fmt.Errorf("product 无效: %s", product)
		}
	}
	if len(r.Endpoints) > 256 {
		return errors.New("endpoints 最多 256 个")
	}
	for _, endpoint := range r.Endpoints {
		if err := validateEgressEndpoint(endpoint); err != nil {
			return err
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
	if len([]rune(r.Reason)) > 200 {
		return errors.New("reason 最多 200 个字符")
	}
	return nil
}

// HasBlock reports whether the document can ever deny traffic. Publishing such
// a document requires the block publish permission and an effective block mode.
func (p EgressPolicy) HasBlock() bool {
	if p.DefaultAction == EgressActionBlock || p.UnknownClassAction == EgressActionBlock {
		return true
	}
	for _, rule := range p.Rules {
		if rule.Action == EgressActionBlock {
			return true
		}
	}
	return false
}

// Clamp downgrades every block action to observe when the effective mode is
// observe. It is applied by the backend on publish and rollback and re-applied
// by the agent so a policy cannot block through a mode mismatch.
func (p EgressPolicy) Clamp(mode Mode) EgressPolicy {
	if mode == ModeBlock {
		return p
	}
	clampAction := func(action string) string {
		if action == EgressActionBlock {
			return EgressActionObserve
		}
		return action
	}
	out := p
	out.DefaultAction = clampAction(p.DefaultAction)
	out.UnknownClassAction = clampAction(p.UnknownClassAction)
	out.Rules = make([]EgressRuleSpec, len(p.Rules))
	for i, rule := range p.Rules {
		rule.Action = clampAction(rule.Action)
		out.Rules[i] = rule
	}
	return out
}

// Normalize lowercases and de-duplicates hosts and sorts rules so the rendered
// document is deterministic regardless of input order.
func (p EgressPolicy) Normalize() EgressPolicy {
	out := p
	out.Enforcement.Config = normalizeLayerMode(p.Enforcement.Config)
	out.Enforcement.DNS = normalizeLayerMode(p.Enforcement.DNS)
	out.Enforcement.IPRules = normalizeLayerMode(p.Enforcement.IPRules)
	out.Enforcement.Proxy = normalizeLayerMode(p.Enforcement.Proxy)
	if p.Notice != nil {
		// An empty template means the built-in text; drop the block entirely so
		// rendered documents stay clean.
		if blocked := strings.TrimSpace(p.Notice.Blocked); blocked != "" {
			out.Notice = &EgressNotice{Blocked: blocked}
		} else {
			out.Notice = nil
		}
	}
	out.Rules = make([]EgressRuleSpec, len(p.Rules))
	for i, rule := range p.Rules {
		hosts := make([]string, 0, len(rule.Hosts))
		seen := map[string]bool{}
		for _, host := range rule.Hosts {
			normalized := normalizeEgressHost(host)
			if normalized == "" || seen[normalized] {
				continue
			}
			seen[normalized] = true
			hosts = append(hosts, normalized)
		}
		rule.Hosts = hosts
		if len(rule.Ports) == 0 {
			rule.Ports = []int{80, 443}
		} else {
			ports := append([]int(nil), rule.Ports...)
			sort.Ints(ports)
			rule.Ports = ports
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

func validEgressAction(value string) bool {
	return value == EgressActionAllow || value == EgressActionBlock || value == EgressActionObserve
}

func validLayerMode(value string) bool {
	// 层级只有“执行”与“关闭”。旧的层级 observe 从不安装规则（Agent 会显式
	// 撤销），没有可保留的语义，由 Normalize 归并为 off。
	return value == EgressEnforce || value == EgressOff
}

// normalizeLayerMode folds the removed layer-level "observe" into "off". The
// agent already treated observe as "revert this layer", so folding keeps old
// revisions parseable without changing what any endpoint does.
func normalizeLayerMode(value string) string {
	if value == EgressObserve {
		return EgressOff
	}
	return value
}

// validateEgressHost accepts exact hostnames and a single leading "*." wildcard.
func validateEgressHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("host 不能为空")
	}
	if strings.ContainsAny(host, "/:@?# ") {
		return fmt.Errorf("host 不能包含 scheme、路径、端口或查询串: %q", host)
	}
	name := host
	if strings.HasPrefix(host, "*.") {
		name = strings.TrimPrefix(host, "*.")
		if name == "" {
			return errors.New("通配 host 缺少域名")
		}
	}
	if strings.Contains(name, "*") {
		return fmt.Errorf("只支持前置 *. 通配: %q", host)
	}
	if len(name) > 253 {
		return fmt.Errorf("host 超过 253 字符: %q", host)
	}
	for _, label := range strings.Split(name, ".") {
		if !egressHostLabel.MatchString(label) {
			return fmt.Errorf("host 标签无效: %q", host)
		}
	}
	return nil
}

func normalizeEgressHost(host string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

// validateEgressEndpoint accepts an endpoint installation ID. IDs are opaque
// enrollment identifiers, so only obvious breakage is rejected.
func validateEgressEndpoint(endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return errors.New("endpoint 不能为空")
	}
	if len(endpoint) > 128 {
		return errors.New("endpoint 最多 128 个字符")
	}
	if strings.ContainsAny(endpoint, " \t\r\n\x00/\\?#") {
		return fmt.Errorf("endpoint 无效: %q", endpoint)
	}
	return nil
}
