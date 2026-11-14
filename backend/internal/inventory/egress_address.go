package inventory

import (
	"net/url"
	"strings"
)

// normalizeModelAddress is the backend-side canonical form shared with the
// agent's egress reporter: lowercase scheme and host, default port made
// explicit, trailing slash removed, no userinfo/query/fragment. Making the
// port explicit lets "https://host" and "https://host:443" join the same row.
func normalizeModelAddress(raw string) string {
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

// ModelAddressFromMetadata returns the canonical address carried by a model
// endpoint observation. Discovery products use different keys; the order
// matches the backend's model usage resolution.
func ModelAddressFromMetadata(metadata map[string]any) string {
	for _, key := range []string{"endpoint", "base_url", "base_url_host"} {
		value, ok := metadata[key].(string)
		if !ok {
			continue
		}
		if canonical := normalizeModelAddress(value); canonical != "" {
			return canonical
		}
	}
	return ""
}
