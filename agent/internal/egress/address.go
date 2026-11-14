package egress

import (
	"net/url"
	"strings"
)

// CanonicalAddress is the address key shared with the backend: lowercase
// scheme and host, explicit default port, trailing slash removed, no
// userinfo/query/fragment.
func CanonicalAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	return scheme + "://" + host + ":" + port + path
}

// HostFromAddress extracts the hostname from a canonical address, or from a
// bare hostname.
func HostFromAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		return NormalizeHost(strings.Split(raw, "/")[0])
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return NormalizeHost(u.Hostname())
}

// AddressFromMetadata returns the canonical address carried by a discovered
// model endpoint asset.
func AddressFromMetadata(metadata map[string]any) string {
	for _, key := range []string{"endpoint", "base_url", "base_url_host"} {
		value, ok := metadata[key].(string)
		if !ok {
			continue
		}
		if canonical := CanonicalAddress(value); canonical != "" {
			return canonical
		}
	}
	return ""
}
