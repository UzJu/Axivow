package platform

import (
	"strings"
	"sync"
	"time"
)

const hostnameCacheTTL = 60 * time.Second

var (
	hostnameMu      sync.Mutex
	hostnameValue   string
	hostnameFetched time.Time
	rawHostnameHook func() string
)

// Hostname returns the user-visible device name, cached for a minute so a
// 30-second heartbeat does not spawn scutil on every tick.
func Hostname() string {
	hostnameMu.Lock()
	defer hostnameMu.Unlock()
	if time.Since(hostnameFetched) < hostnameCacheTTL {
		return hostnameValue
	}
	fetch := rawHostnameHook
	if fetch == nil {
		fetch = rawHostname
	}
	hostnameValue = normalizeDeviceName(fetch())
	hostnameFetched = time.Now()
	return hostnameValue
}

// normalizeDeviceName trims, drops C0 control characters and caps the name at
// 255 runes. The control plane applies the same bound but must not rely on it.
func normalizeDeviceName(name string) string {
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

// Test hooks; unexported so production code cannot inject a fixed name.
func resetHostnameCacheForTest() {
	hostnameMu.Lock()
	hostnameFetched = time.Time{}
	hostnameMu.Unlock()
}

func setRawHostnameForTest(f func() string) {
	hostnameMu.Lock()
	rawHostnameHook = f
	hostnameMu.Unlock()
}
