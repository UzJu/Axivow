package egress

import (
	"fmt"
	"sort"
	"strings"
)

// BuildPAC renders a PAC script that sends the blocked names through the local
// filter and everything else DIRECT. Exact names use host equality; wildcards
// use dnsDomainIs so the apex is not matched.
func BuildPAC(proxyAddr string, blocked []string) string {
	var exact, suffix []string
	seenExact := map[string]bool{}
	seenSuffix := map[string]bool{}
	for _, host := range blocked {
		host = NormalizeHost(host)
		if host == "" {
			continue
		}
		if IsWildcard(host) {
			name := strings.TrimPrefix(host, "*.")
			if name != "" && !seenSuffix[name] {
				seenSuffix[name] = true
				suffix = append(suffix, name)
			}
			continue
		}
		if !seenExact[host] {
			seenExact[host] = true
			exact = append(exact, host)
		}
	}
	sort.Strings(exact)
	sort.Strings(suffix)

	var builder strings.Builder
	builder.WriteString("function FindProxyForURL(url, host) {\n")
	builder.WriteString("  host = host.toLowerCase();\n")
	for _, host := range exact {
		fmt.Fprintf(&builder, "  if (host === %q) return \"PROXY %s\";\n", host, proxyAddr)
	}
	for _, name := range suffix {
		fmt.Fprintf(&builder, "  if (dnsDomainIs(host, %q)) return \"PROXY %s\";\n", "."+name, proxyAddr)
	}
	builder.WriteString("  return \"DIRECT\";\n")
	builder.WriteString("}\n")
	return builder.String()
}
