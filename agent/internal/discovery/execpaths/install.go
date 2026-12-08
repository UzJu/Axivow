package execpaths

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// CanonicalFile returns the physical file and a case-normalized identity.
func CanonicalFile(path string) (string, string) {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, "\\\\") {
		return "", ""
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ""
	}
	key := path
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return path, key
}

// URLOrigin projects only an HTTP endpoint's scheme and authority. Paths,
// queries, fragments and user info can carry credentials.
func URLOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

// DesktopCandidate carries a registry installation and its reported version.
type DesktopCandidate struct {
	Path    string
	Version string
}
