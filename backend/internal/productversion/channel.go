package productversion

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sync/singleflight"
)

// Channel is a publication observation for a specific distribution.
type Channel struct {
	Product      string     `json:"agent_product"`
	Distribution string     `json:"distribution"`
	Channel      string     `json:"channel"`
	Version      string     `json:"version,omitempty"`
	Status       string     `json:"status"`
	StatusReason string     `json:"status_reason,omitempty"`
	SourceURL    string     `json:"source_url,omitempty"`
	CheckedAt    *time.Time `json:"checked_at,omitempty"`
	ConfirmedAt  *time.Time `json:"confirmed_at,omitempty"`
}

type source struct {
	product, distribution, tag, kind, url string
}

func npm(product, distribution, pkg, tag string) source {
	return source{product, distribution, tag, "npm", "https://registry.npmjs.org/-/package/" + url.PathEscape(pkg) + "/dist-tags"}
}

func github(product, distribution, repo string) source {
	return source{product, distribution, "latest-release", "github", "https://github.com/" + repo + "/releases/latest"}
}

func sources(os, arch string) []source {
	items := []source{
		npm("codex", "cli", "@openai/codex", "latest"),
		npm("claude-code", "cli", "@anthropic-ai/claude-code", "latest"),
		npm("claude-code", "cli", "@anthropic-ai/claude-code", "stable"),
		npm("cline", "cli", "cline", "latest"),
		github("cline", "vs-code", "cline/cline"),
		npm("kilocode", "cli", "@kilocode/cli", "latest"),
		npm("openclaw", "cli", "openclaw", "latest"),
		github("hermes", "cli", "NousResearch/hermes-agent"),
		npm("qoder", "cli", "@qoder-ai/qodercli", "latest"),
		npm("qoder-cn", "cli", "@qodercn-ai/qoderclicn", "latest"),
		npm("deepseek-harness", "cli", "@deepseek-ai/dsh", "latest"),
		desktopHarnessSource(os, arch),
		antigravityCLISource(os, arch),
		{"antigravity", "desktop", "official", "", "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/"},
		{"workbuddy", "desktop", "official", "", "https://www.workbuddy.ai/"},
		{"cursor", "cli", "installer", "cursor-cli", "https://cursor.com/install"},
	}
	switch arch {
	case "amd64", "x86_64":
		arch = "x64"
	case "aarch64":
		arch = "arm64"
	}
	platform := ""
	switch {
	case os == "darwin" && (arch == "x64" || arch == "arm64"):
		platform = "darwin-universal"
	case (os == "windows" || os == "linux") && (arch == "x64" || arch == "arm64"):
		if os == "windows" {
			os = "win32"
		}
		platform = os + "-" + arch
	}
	if platform != "" {
		items = append(items, source{"cursor", "desktop/" + platform, "stable", "cursor-desktop", "https://cursor.com/api/download?platform=" + platform + "&releaseTrack=stable"})
	} else {
		items = append(items, source{"cursor", "desktop", "stable", "", ""})
	}
	return items
}

func antigravityCLISource(os, arch string) source {
	entry := source{"antigravity", "cli", "official", "", ""}
	switch arch {
	case "x64", "x86_64":
		arch = "amd64"
	case "aarch64":
		arch = "arm64"
	}
	if (os == "windows" || os == "darwin" || os == "linux") && (arch == "amd64" || arch == "arm64") {
		entry.kind = "agy-manifest"
		entry.url = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/" + os + "_" + arch + ".json"
	}
	return entry
}

func desktopHarnessSource(os, arch string) source {
	entry := source{"deepseek-harness", "desktop", "official", "", ""}
	if os == "windows" && (arch == "amd64" || arch == "x64" || arch == "x86_64") {
		entry.kind = "electron-manifest"
		entry.url = "https://download.deepseek.com/dsh-desk/feeds/win-x64/stable.yml"
	}
	return entry
}

const refreshInterval = time.Hour
const retryInterval = time.Minute
const maxCachedAge = 24 * time.Hour

// Catalog holds only fixed, vendor-published sources. Endpoint input can select
// an allowlisted platform and product, but cannot choose the upstream host.
type Catalog struct {
	client          *http.Client
	now             func() time.Time
	mu              sync.Mutex
	cache           map[source]Channel
	refresh         singleflight.Group
	claudeManifests map[string]claudeManifestObservation
	claudeFetching  int
}

func NewCatalog() *Catalog {
	return &Catalog{
		client: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		}},
		now:   time.Now,
		cache: make(map[source]Channel),
	}
}

func (c *Catalog) Channels(ctx context.Context, os, arch string, products map[string]bool) []Channel {
	items := make([]source, 0, len(products))
	for _, entry := range sources(os, arch) {
		if products[entry.product] {
			items = append(items, entry)
		}
	}
	channels := make([]Channel, len(items))
	var wg sync.WaitGroup
	for i, entry := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			channels[i] = c.channel(ctx, entry)
		}()
	}
	wg.Wait()
	return channels
}

func (c *Catalog) channel(ctx context.Context, entry source) Channel {
	unknown := Channel{Product: entry.product, Distribution: entry.distribution, Channel: entry.tag, Status: "unknown", SourceURL: entry.url}
	if entry.kind == "" {
		unknown.StatusReason = "no_verified_public_manifest_for_platform"
		if entry.product == "antigravity" && entry.distribution == "desktop" {
			unknown.StatusReason = "desktop_manifest_not_found"
		}
		return unknown
	}
	key := entry.url + "\n" + entry.tag
	result := c.refresh.DoChan(key, func() (any, error) {
		now := c.now().UTC()
		c.mu.Lock()
		previous := c.cache[entry]
		c.mu.Unlock()
		interval := retryInterval
		if previous.Status == "confirmed" {
			interval = refreshInterval
		}
		if previous.CheckedAt != nil && now.Sub(*previous.CheckedAt) < interval {
			return previous, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		version, err := c.fetch(fetchCtx, entry)
		now = c.now().UTC()
		item := unknown
		item.CheckedAt = &now
		item.ConfirmedAt = previous.ConfirmedAt
		switch {
		case err == nil:
			item.Version, item.Status, item.ConfirmedAt = version, "confirmed", &now
		case previous.Version != "" && previous.ConfirmedAt != nil && now.Sub(*previous.ConfirmedAt) <= maxCachedAge:
			item.Version, item.Status = previous.Version, "cached"
		}
		if err != nil {
			item.StatusReason = "upstream_request_failed"
			var status upstreamStatusError
			if errors.As(err, &status) {
				item.StatusReason = fmt.Sprintf("upstream_http_%d", status)
			} else if errors.Is(err, errInvalidManifest) {
				item.StatusReason = "upstream_invalid_manifest"
			}
		}
		c.mu.Lock()
		c.cache[entry] = item
		c.mu.Unlock()
		return item, nil
	})
	select {
	case <-ctx.Done():
		unknown.StatusReason = "request_cancelled"
		return unknown
	case value := <-result:
		return withinCacheAge(value.Val.(Channel), c.now().UTC())
	}
}

// Apply the age bound even when singleflight or the retry interval returns a prior result.
func withinCacheAge(item Channel, now time.Time) Channel {
	if item.ConfirmedAt != nil && (now.Before(*item.ConfirmedAt) || now.Sub(*item.ConfirmedAt) > maxCachedAge) {
		item.Status, item.Version = "unknown", ""
		item.StatusReason = "cached_version_expired"
	}
	return item
}

var cursorCLIBuild = regexp.MustCompile(`(?m)^DOWNLOAD_URL="https://downloads\.cursor\.com/lab/([0-9.]+-[a-f0-9]+)/`)

type upstreamStatusError int

func (e upstreamStatusError) Error() string { return fmt.Sprintf("upstream status %d", e) }

var errInvalidManifest = errors.New("upstream version missing or malformed")

func (c *Catalog) fetch(ctx context.Context, entry source) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, entry.url, nil)
	if err != nil {
		return "", err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", upstreamStatusError(res.StatusCode)
	}
	if entry.kind == "github" {
		prefix := strings.TrimSuffix(req.URL.Path, "/latest") + "/tag/"
		if res.Request.URL.Host == req.URL.Host && strings.HasPrefix(res.Request.URL.Path, prefix) {
			version := strings.TrimPrefix(strings.TrimPrefix(res.Request.URL.Path, prefix), "v")
			if versionText(version) {
				return version, nil
			}
		}
		return "", errors.New("GitHub did not redirect to a release tag")
	}
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit {
		return "", errors.New("invalid release response size")
	}
	var version string
	switch entry.kind {
	case "npm":
		var tags map[string]string
		if json.Unmarshal(body, &tags) == nil {
			version = tags[entry.tag]
		}
	case "cursor-desktop":
		var response struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(body, &response) == nil {
			version = response.Version
		}
	case "cursor-cli":
		if match := cursorCLIBuild.FindSubmatch(body); len(match) == 2 {
			version = string(match[1])
		}
	case "agy-manifest", "electron-manifest":
		version = manifestVersion(entry.kind, body)
	}
	if !versionText(version) {
		return "", errInvalidManifest
	}
	return version, nil
}

func manifestVersion(kind string, body []byte) string {
	var manifest struct {
		Version string `json:"version" yaml:"version"`
		URL     string `json:"url" yaml:"path"`
		SHA512  string `json:"sha512" yaml:"sha512"`
	}
	var digest []byte
	var err error
	if kind == "agy-manifest" {
		if json.Unmarshal(body, &manifest) != nil {
			return ""
		}
		digest, err = hex.DecodeString(manifest.SHA512)
	} else {
		decoder := yaml.NewDecoder(strings.NewReader(string(body)))
		if decoder.Decode(&manifest) != nil || decoder.Decode(new(yaml.Node)) != io.EOF {
			return ""
		}
		digest, err = base64.StdEncoding.DecodeString(manifest.SHA512)
	}
	if err != nil || len(digest) != 64 || manifest.URL == "" {
		return ""
	}
	return manifest.Version
}
