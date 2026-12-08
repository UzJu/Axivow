package modelprovider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// TestRecord is the persisted outcome of the most recent reachability test for
// one profile. It never contains prompts, responses, credentials or provider
// response bodies.
type TestRecord struct {
	ProfileID    string    `json:"profile_id"`
	Status       string    `json:"status"`
	LatencyMS    int64     `json:"latency_ms"`
	InputTokens  int       `json:"input_tokens"`
	OutputTokens int       `json:"output_tokens"`
	ErrorCode    string    `json:"error_code,omitempty"`
	ErrorMessage string    `json:"error_message,omitempty"`
	Fingerprint  string    `json:"fingerprint"`
	TestedAt     time.Time `json:"tested_at"`
}

const (
	TestStatusPassed = "passed"
	TestStatusFailed = "failed"
)

// fingerprintInput captures every configuration value that shapes the upstream
// request. A change to any of them invalidates a stored test result.
type fingerprintInput struct {
	ProviderID      string `json:"provider_id"`
	Protocol        string `json:"protocol"`
	BaseURL         string `json:"base_url"`
	SecretFile      string `json:"secret_file"`
	MaxTokensField  string `json:"max_tokens_field"`
	Model           string `json:"model"`
	Kind            string `json:"kind"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	MaxOutputTokens int    `json:"max_output_tokens"`
}

// Fingerprint returns the request-shaping identity of a configured profile.
// The second result is false when the profile is not currently configured.
func (s *Service) Fingerprint(id string) (string, bool) {
	if s == nil {
		return "", false
	}
	p := s.profiles[id]
	if p == nil {
		return "", false
	}
	kind := p.profile.Kind
	if kind == "" {
		kind = "text"
	}
	encoded, err := json.Marshal(fingerprintInput{
		ProviderID:      p.provider.ID,
		Protocol:        p.provider.Protocol,
		BaseURL:         p.provider.BaseURL,
		SecretFile:      p.provider.SecretFile,
		MaxTokensField:  p.provider.MaxTokensField,
		Model:           p.profile.Model,
		Kind:            kind,
		TimeoutSeconds:  p.profile.TimeoutSeconds,
		MaxOutputTokens: p.profile.MaxOutputTokens,
	})
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), true
}

// UpstreamHTTPStatus exposes the provider HTTP status recorded by Generate so
// callers can classify rate limiting, credential rejection and upstream
// failures without parsing the response body.
func UpstreamHTTPStatus(err error) int {
	var target *upstreamStatusError
	if errors.As(err, &target) {
		return target.status
	}
	return 0
}

// restrictionMarkers are phrases providers use when a request is denied by
// access control (IP allowlists, key restrictions) rather than by an invalid
// or expired credential.
var restrictionMarkers = []string{
	"ip access denied",
	"ip whitelist",
	"ip_whitelist",
	"ip restriction",
	"whitelist",
	"access_denied",
	"accessdenied",
	"not allowed from",
	"白名单",
}

// UpstreamRestriction reports whether the provider rejected the request
// because of an access restriction (typically an IP allowlist on the API key)
// instead of bad credentials. Callers use it only to choose a clearer error
// message; the raw body is never surfaced.
func UpstreamRestriction(err error) bool {
	var target *upstreamStatusError
	if !errors.As(err, &target) {
		return false
	}
	for _, marker := range restrictionMarkers {
		if strings.Contains(target.detail, marker) {
			return true
		}
	}
	return false
}

// UpstreamNonAPIResponse reports whether a non-2xx response is a web page
// (HTML/WAF block) instead of a provider API error document. A Base URL that
// points at a console or marketing site often returns such pages, and the WAF
// status must not be explained as provider rate limiting.
func UpstreamNonAPIResponse(err error) bool {
	var target *upstreamStatusError
	if !errors.As(err, &target) {
		return false
	}
	ct := target.contentType
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	body := strings.TrimSpace(target.detail)
	return strings.HasPrefix(body, "<!doctype html") || strings.HasPrefix(body, "<html")
}
