// Package modelprovider provides bounded, explicitly configured model calls.
// It never executes model output or accepts endpoints from request bodies.
package modelprovider

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Config struct {
	Revision       string     `yaml:"revision" json:"revision"`
	Providers      []Provider `yaml:"providers" json:"-"`
	Profiles       []Profile  `yaml:"profiles" json:"profiles"`
	DefaultProfile string     `yaml:"default_profile" json:"default_profile,omitempty"`
}

type Provider struct {
	Name       string `yaml:"name,omitempty" json:"name"`
	ID         string `yaml:"id" json:"id"`
	Protocol   string `yaml:"protocol" json:"protocol"`
	BaseURL    string `yaml:"base_url" json:"base_url"`
	SecretFile string `yaml:"secret_file" json:"secret_file"`
	// MaxTokensField selects the output-cap request field for OpenAI-compatible
	// providers: max_tokens (broad compatibility, default) or
	// max_completion_tokens (newer OpenAI reasoning models).
	MaxTokensField string `yaml:"max_tokens_field,omitempty" json:"max_tokens_field,omitempty"`
	Secret         string `yaml:"-" json:"-"`
	// Private models require deployment approval of precise IP ranges. Link-local,
	// multicast, unspecified and metadata ranges are never implicitly enabled.
	AllowedPrivateCIDRs []string `yaml:"allowed_private_cidrs" json:"allowed_private_cidrs,omitempty"`
}

type Profile struct {
	Name             string `yaml:"name,omitempty" json:"name"`
	DailyTokenBudget int64  `yaml:"daily_token_budget,omitempty" json:"daily_token_budget"`
	ID               string `yaml:"id" json:"id"`
	Provider         string `yaml:"provider" json:"provider"`
	Model            string `yaml:"model" json:"model"`
	// Kind is "text" (default) or "embedding". Embedding profiles use the
	// OpenAI-compatible /embeddings route and may omit max_output_tokens.
	Kind            string `yaml:"kind,omitempty" json:"kind,omitempty"`
	TimeoutSeconds  int    `yaml:"timeout_seconds" json:"timeout_seconds"`
	MaxOutputTokens int    `yaml:"max_output_tokens" json:"max_output_tokens"`
	// ContextWindow is the model's total input+output capacity in tokens.
	// Zero means unknown; known DeepSeek families are inferred below.
	ContextWindow int `yaml:"context_window,omitempty" json:"context_window,omitempty"`
	// MaxInputTokens is an independent provider/catalog input cap. It is not
	// the total context window: a model can have a smaller per-request input
	// limit than its full window. Zero means unknown.
	MaxInputTokens int `yaml:"max_input_tokens,omitempty" json:"max_input_tokens,omitempty"`
	MaxConcurrency int `yaml:"max_concurrency" json:"max_concurrency"`
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (c Config) Validate() error {
	if len(c.Providers) == 0 && len(c.Profiles) == 0 && c.DefaultProfile == "" {
		return nil
	}
	if !identifier.MatchString(c.Revision) {
		return errors.New("models.revision 无效")
	}
	providers := map[string]bool{}
	for _, p := range c.Providers {
		if len([]rune(p.Name)) > 100 {
			return errors.New("供应商名称超过 100 字符")
		}
		if !identifier.MatchString(p.ID) || providers[p.ID] {
			return errors.New("模型 Provider ID 无效或重复")
		}
		providers[p.ID] = true
		if p.Protocol != "openai_compatible" && p.Protocol != "anthropic" {
			return errors.New("不支持的模型协议")
		}
		if p.MaxTokensField != "" && p.MaxTokensField != "max_tokens" && p.MaxTokensField != "max_completion_tokens" {
			return errors.New("模型 max_tokens_field 必须是 max_tokens 或 max_completion_tokens")
		}
		u, err := url.Parse(p.BaseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
			return errors.New("模型 base_url 必须是无凭据、无查询参数的 HTTPS 地址")
		}
		if strings.TrimSpace(p.SecretFile) == "" {
			return errors.New("模型 Provider 缺少 secret_file")
		}
		for _, cidr := range p.AllowedPrivateCIDRs {
			ip, block, err := net.ParseCIDR(cidr)
			// Narrow exceptions only for private/loopback model deployments.
			if err != nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
				return errors.New("模型私网 CIDR 无效")
			}
			ones, bits := block.Mask.Size()
			if ones == 0 || (bits == 32 && ones < 8) || (bits == 128 && ones < 7) {
				return errors.New("模型私网 CIDR 范围过大")
			}
		}
	}
	profiles := map[string]bool{}
	for _, p := range c.Profiles {
		if len([]rune(p.Name)) > 100 {
			return errors.New("模型名称超过 100 字符")
		}
		if !identifier.MatchString(p.ID) || profiles[p.ID] || !providers[p.Provider] {
			return errors.New("模型 Profile ID 或 Provider 引用无效")
		}
		profiles[p.ID] = true
		if p.DailyTokenBudget < 0 {
			return errors.New("模型每日 token 预算不能为负数")
		}
		kind := p.Kind
		if kind == "" {
			kind = "text"
		}
		if kind != "text" && kind != "embedding" {
			return errors.New("模型 Profile kind 必须是 text 或 embedding")
		}
		if kind == "text" && p.MaxOutputTokens < 1 {
			return errors.New("文本模型 Profile 必须设置 max_output_tokens")
		}
		if strings.TrimSpace(p.Model) == "" || len(p.Model) > 256 || p.TimeoutSeconds < 1 || p.TimeoutSeconds > 120 || p.MaxOutputTokens < 0 || p.MaxOutputTokens > 16384 || p.MaxConcurrency < 1 || p.MaxConcurrency > 32 {
			return errors.New("模型 Profile 的模型、超时、输出或并发限制无效")
		}
		if p.ContextWindow < 0 || p.ContextWindow > 8_388_608 ||
			(p.ContextWindow > 0 && p.ContextWindow <= p.MaxOutputTokens+1024) {
			return errors.New("模型 Profile 的 context_window 无效")
		}
	}
	if c.DefaultProfile != "" {
		for _, p := range c.Profiles {
			if p.ID == c.DefaultProfile && p.Kind == "embedding" {
				return errors.New("default_profile 不能是 embedding Profile")
			}
		}
		if !profiles[c.DefaultProfile] {
			return errors.New("default_profile 引用不存在")
		}
	}
	return nil
}

func (p Profile) Timeout() time.Duration { return time.Duration(p.TimeoutSeconds) * time.Second }

// EffectiveContextWindow returns the explicitly configured context window.
// Provider-discovered metadata is merged into Profile.ContextWindow by
// ResolveProfile; zero means unknown and callers keep the legacy input bound.
func EffectiveContextWindow(p Profile) int {
	return p.ContextWindow
}

// EffectiveInputLimit is the explicit per-request input cap when the catalog
// or profile declares one. Zero means only the total window constrains input.
func EffectiveInputLimit(p Profile) int {
	return p.MaxInputTokens
}

// modelInputByteLimit bounds the request body before a provider call. Unknown
// models keep the legacy 128 KiB transport guard; a known window or explicit
// input cap narrows the bound instead of being overridden by a 128 KiB floor.
// This is a transport bound, not a token budget: callers that need a strict
// token guarantee must use their own budget (for example the case review
// compiler).
func modelInputByteLimit(p Profile, outputLimit int) int {
	const legacy = 128 << 10
	window := EffectiveContextWindow(p)
	inputLimit := EffectiveInputLimit(p)
	tokens := 0
	if window > 0 {
		tokens = window - outputLimit
	}
	if inputLimit > 0 && (tokens <= 0 || inputLimit < tokens) {
		tokens = inputLimit
	}
	if tokens <= 0 {
		return legacy
	}
	if tokens < 256 {
		tokens = 256
	}
	return tokens * 4
}
