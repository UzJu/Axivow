package inventory

import "strings"

// NormalizeHostname trims a reported device name, drops C0 control characters
// and caps it at 255 runes. Empty means the reporter had no usable name.
func NormalizeHostname(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	n := 0
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if n == 255 {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}
