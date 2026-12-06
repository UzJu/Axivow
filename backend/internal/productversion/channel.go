package productversion

import (
	"context"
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

	"golang.org/x/sync/singleflight"
)

// Channel is a publication observation for a specific distribution.
type Channel struct {
	Product      string     `json:"agent_product"`
	Distribution string     `json:"distribution"`
	Channel      string     `json:"channel"`
	Version      string     `json:"version,omitempty"`
	Status       string     `json:"status"`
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
		{"deepseek-harness", "desktop", "official", "", ""},
		{"antigravity", "cli", "official", "", ""},
		{"antigravity", "desktop", "official", "", ""},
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
		c.mu.Lock()
		c.cache[entry] = item
		c.mu.Unlock()
		return item, nil
	})
	select {
	case <-ctx.Done():
		return unknown
	case value := <-result:
		return withinCacheAge(value.Val.(Channel), c.now().UTC())
	}
}

// Apply the age bound even when singleflight or the retry interval returns a prior result.
func withinCacheAge(item Channel, now time.Time) Channel {
	if item.ConfirmedAt != nil && (now.Before(*item.ConfirmedAt) || now.Sub(*item.ConfirmedAt) > maxCachedAge) {
		item.Status, item.Version = "unknown", ""
	}
	return item
}

var cursorCLIBuild = regexp.MustCompile(`(?m)^DOWNLOAD_URL="https://downloads\.cursor\.com/lab/([0-9.]+-[a-f0-9]+)/`)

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
		return "", fmt.Errorf("upstream status %d", res.StatusCode)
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
	}
	if !versionText(version) {
		return "", errors.New("upstream version missing or malformed")
	}
	return version, nil
}
