package inventory

import (
	"net"
	"net/url"
	"strings"
)

// EndpointAddressClass describes who operates a model endpoint address. It is
// derived from the host only: the platform never calls the address or checks a
// certificate, so the result answers "whose domain is this", not "is this
// service trustworthy".
type EndpointAddressClass string

const (
	// EndpointClassOfficial is the model vendor's own API host or a
	// first-party cloud platform that hosts the model (Azure OpenAI, Bedrock,
	// Vertex, DashScope, Volcengine Ark).
	EndpointClassOfficial EndpointAddressClass = "official"
	// EndpointClassAggregator is a known third-party inference or aggregator
	// platform (OpenRouter, SiliconFlow, Together, Groq, ...).
	EndpointClassAggregator EndpointAddressClass = "aggregator"
	// EndpointClassSelfHosted is loopback, a private address, a local domain
	// or a single-label host name.
	EndpointClassSelfHosted EndpointAddressClass = "self_hosted"
	// EndpointClassRelay is any other public host: a third-party relay or
	// proxy. The class states the address is neither an official host nor a
	// known aggregator; it does not assert intent.
	EndpointClassRelay EndpointAddressClass = "relay"
	// EndpointClassUnknown means no address evidence was reported.
	EndpointClassUnknown EndpointAddressClass = "unknown"
	// EndpointClassMixed means one model identity is observed through more
	// than one address class.
	EndpointClassMixed EndpointAddressClass = "mixed"
)

// EndpointClassCount is how many distinct addresses fall into one class.
type EndpointClassCount struct {
	Class EndpointAddressClass `json:"class"`
	Count int                  `json:"count"`
}

// EndpointAddressProfile summarizes the distinct addresses behind one model
// identity. Class is the single class when every address agrees, mixed when
// they do not, and unknown when there is no address evidence.
type EndpointAddressProfile struct {
	Class   EndpointAddressClass `json:"class"`
	Classes []EndpointClassCount `json:"classes"`
}

type endpointClassRule struct {
	class    EndpointAddressClass
	hosts    []string
	suffixes []string
	match    func(host string) bool
}

// endpointClassRules is the static registry behind endpoint classification.
// It is intentionally offline and versioned with the Agent-bound backend so
// classification is deterministic; unknown vendors fall through to relay
// rather than being silently treated as trusted.
var endpointClassRules = []endpointClassRule{
	{
		class: EndpointClassOfficial,
		hosts: []string{
			"api.anthropic.com",
			"api.openai.com",
			"generativelanguage.googleapis.com",
			"api.x.ai",
			"api.mistral.ai",
			"api.cohere.com",
			"api.cohere.ai",
			"api.deepseek.com",
			"api.moonshot.cn",
			"api.moonshot.ai",
			"open.bigmodel.cn",
			"api.z.ai",
			"api.minimax.chat",
			"api.minimaxi.com",
			"api.minimax.io",
			"api.minimax.cn",
			"qianfan.baidubce.com",
			"api.hunyuan.cloud.tencent.com",
			"hunyuan.tencentcloudapi.com",
			"api.stepfun.com",
			"api.baichuan-ai.com",
			"api.lingyiwanwu.com",
			"spark-api-open.xf-yun.com",
			"spark-api.xf-yun.com",
			"api.perplexity.ai",
		},
	},
	{
		class: EndpointClassOfficial,
		suffixes: []string{
			"openai.azure.com",
			"services.ai.azure.com",
			"cognitiveservices.azure.com",
		},
	},
	{class: EndpointClassOfficial, match: matchDashScope},
	{class: EndpointClassOfficial, match: matchBedrockRuntime},
	{class: EndpointClassOfficial, match: matchVertexAIPlatform},
	{class: EndpointClassOfficial, match: matchVolcengineArk},
	{
		class: EndpointClassAggregator,
		hosts: []string{
			"api.siliconflow.cn",
			"api.siliconflow.com",
			"api.together.xyz",
			"api.together.ai",
			"api.groq.com",
			"api.fireworks.ai",
			"api.deepinfra.com",
			"api.novita.ai",
			"api.ppio.com",
			"api.302.ai",
			"api-inference.modelscope.cn",
			"api-inference.huggingface.co",
			"router.huggingface.co",
		},
		suffixes: []string{"openrouter.ai"},
	},
}

func matchDashScope(host string) bool {
	return strings.HasPrefix(host, "dashscope") && strings.HasSuffix(host, ".aliyuncs.com")
}

func matchBedrockRuntime(host string) bool {
	const domain = ".amazonaws.com"
	if !strings.HasSuffix(host, domain) {
		return false
	}
	label := strings.TrimSuffix(host, domain)
	return strings.HasPrefix(label, "bedrock-runtime.") ||
		strings.HasPrefix(label, "bedrock-runtime-fips.")
}

func matchVertexAIPlatform(host string) bool {
	return host == "aiplatform.googleapis.com" ||
		strings.HasSuffix(host, "-aiplatform.googleapis.com")
}

func matchVolcengineArk(host string) bool {
	return strings.HasPrefix(host, "ark.") && strings.HasSuffix(host, ".volces.com")
}

// ClassifyEndpoint classifies one reported address. It accepts a full URL, a
// bare host, or a host with a path, and ignores user info, port, query and
// fragment. Unparseable or empty input is unknown.
func ClassifyEndpoint(raw string) EndpointAddressClass {
	host := hostOfEndpoint(raw)
	if host == "" {
		return EndpointClassUnknown
	}
	if isSelfHostedHost(host) {
		return EndpointClassSelfHosted
	}
	for _, rule := range endpointClassRules {
		if rule.matches(host) {
			return rule.class
		}
	}
	return EndpointClassRelay
}

// ClassifyEndpointMetadata reads the endpoint evidence an Agent adapter
// reports (endpoint or base_url) and classifies it.
func ClassifyEndpointMetadata(metadata map[string]any) EndpointAddressClass {
	for _, key := range []string{"endpoint", "base_url"} {
		raw, ok := metadata[key].(string)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		return ClassifyEndpoint(raw)
	}
	return EndpointClassUnknown
}

// ValidEndpointAddressClass reports whether value can be used as a filter.
func ValidEndpointAddressClass(value EndpointAddressClass) bool {
	switch value {
	case EndpointClassOfficial,
		EndpointClassAggregator,
		EndpointClassSelfHosted,
		EndpointClassRelay,
		EndpointClassUnknown,
		EndpointClassMixed:
		return true
	}
	return false
}

// ClassifyAddresses summarizes the distinct addresses behind one model
// identity. Duplicate and blank entries are ignored; classes are ordered from
// the most concerning to the most expected so consumers can render a stable
// breakdown.
func ClassifyAddresses(addresses []string) EndpointAddressProfile {
	seen := make(map[string]struct{}, len(addresses))
	counts := make(map[EndpointAddressClass]int)
	for _, raw := range addresses {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if _, duplicate := seen[raw]; duplicate {
			continue
		}
		seen[raw] = struct{}{}
		counts[ClassifyEndpoint(raw)]++
	}
	classes := make([]EndpointClassCount, 0, len(counts))
	for _, class := range endpointClassOrder {
		if count := counts[class]; count > 0 {
			classes = append(classes, EndpointClassCount{Class: class, Count: count})
		}
	}
	switch len(classes) {
	case 0:
		return EndpointAddressProfile{Class: EndpointClassUnknown, Classes: []EndpointClassCount{}}
	case 1:
		return EndpointAddressProfile{Class: classes[0].Class, Classes: classes}
	default:
		return EndpointAddressProfile{Class: EndpointClassMixed, Classes: classes}
	}
}

var endpointClassOrder = []EndpointAddressClass{
	EndpointClassRelay,
	EndpointClassMixed,
	EndpointClassAggregator,
	EndpointClassSelfHosted,
	EndpointClassOfficial,
	EndpointClassUnknown,
}

func (rule endpointClassRule) matches(host string) bool {
	if rule.match != nil && rule.match(host) {
		return true
	}
	for _, exact := range rule.hosts {
		if host == exact {
			return true
		}
	}
	for _, suffix := range rule.suffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

// hostOfEndpoint extracts a lowercase host without port or trailing dot.
func hostOfEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidates := []string{raw}
	if !strings.Contains(raw, "://") {
		candidates = append(candidates, "//"+raw)
	}
	for _, candidate := range candidates {
		parsed, err := url.Parse(candidate)
		if err != nil {
			continue
		}
		host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
		if host != "" {
			return host
		}
	}
	return ""
}

func isSelfHostedHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
	}
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".local", ".internal", ".lan", ".home", ".corp"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
