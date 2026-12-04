package productversion

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

const (
	claudeReleaseRoot = "https://downloads.claude.ai/claude-code-releases/"
	claudeKeyURL      = "https://downloads.claude.ai/keys/claude-code.asc"
	// Primary key fingerprint published in the Claude Code setup documentation.
	claudeKeyFingerprint = "31ddde24ddfab679f42d7bd2baa929ff1a7ecace"
	maxClaudeManifests   = 128
)

var errInvalidClaudeManifest = errors.New("invalid signed Claude release manifest")

var numericRelease = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

func signedClaudeRelease(version string) bool {
	parts := numericRelease.FindStringSubmatch(version)
	if parts == nil {
		return false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	patch, _ := strconv.Atoi(parts[3])
	return major > 2 || (major == 2 && (minor > 1 || minor == 1 && patch >= 89))
}

type claudeManifestEntry struct {
	Binary string `json:"binary"`
	SHA256 string `json:"checksum"`
	Size   int64  `json:"size"`
}

type claudeManifestObservation struct {
	platforms         map[string]claudeManifestEntry
	checked, verified time.Time
}

// VerifyClaudeNative compares a file observation with a signed release for the
// endpoint platform. The version is the only endpoint field in an upstream URL.
func (c *Catalog) VerifyClaudeNative(ctx context.Context, os, arch, version, digest string, size int64) bool {
	switch arch {
	case "amd64", "x86_64":
		arch = "x64"
	case "aarch64":
		arch = "arm64"
	}
	if (os != "darwin" && os != "linux") || (arch != "arm64" && arch != "x64") ||
		!signedClaudeRelease(version) || !sha256Text(digest) || size <= 0 {
		return false
	}
	result := c.refresh.DoChan(claudeReleaseRoot+version, func() (any, error) {
		return c.claudeManifest(version), nil
	})
	select {
	case <-ctx.Done():
		return false
	case value := <-result:
		item := value.Val.(claudeManifestObservation)
		age := c.now().UTC().Sub(item.verified)
		if item.verified.IsZero() || age < 0 || age > maxCachedAge {
			return false
		}
		platform := os + "-" + arch
		matches := func(e claudeManifestEntry) bool {
			return e.Binary == "claude" && e.Size == size && e.SHA256 == digest
		}
		return matches(item.platforms[platform]) || (os == "linux" && matches(item.platforms[platform+"-musl"]))
	}
}

func sha256Text(digest string) bool {
	if len(digest) != 64 || digest != strings.ToLower(digest) {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func (c *Catalog) claudeManifest(version string) claudeManifestObservation {
	now := c.now().UTC()
	c.mu.Lock()
	previous := c.claudeManifests[version]
	interval := retryInterval
	if previous.checked == previous.verified {
		interval = refreshInterval
	}
	if !previous.checked.IsZero() && !now.Before(previous.checked) && now.Sub(previous.checked) < interval {
		c.mu.Unlock()
		return previous
	}
	// Bound simultaneous vendor requests and cached positive/negative entries.
	if c.claudeFetching >= 4 {
		c.mu.Unlock()
		return previous
	}
	c.claudeFetching++
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	platforms, err := c.fetchClaudeManifest(ctx, version)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.claudeFetching--
	previous.checked = c.now().UTC()
	if err == nil {
		previous.platforms, previous.verified = platforms, previous.checked
	} else if errors.Is(err, errInvalidClaudeManifest) {
		previous.platforms, previous.verified = nil, time.Time{}
	}
	if c.claudeManifests == nil {
		c.claudeManifests = make(map[string]claudeManifestObservation)
	}
	if _, exists := c.claudeManifests[version]; !exists && len(c.claudeManifests) >= maxClaudeManifests {
		var oldest string
		for v, item := range c.claudeManifests {
			if oldest == "" || item.checked.Before(c.claudeManifests[oldest].checked) {
				oldest = v
			}
		}
		delete(c.claudeManifests, oldest)
	}
	c.claudeManifests[version] = previous
	return previous
}

func (c *Catalog) fetchClaudeManifest(ctx context.Context, version string) (map[string]claudeManifestEntry, error) {
	url := claudeReleaseRoot + version + "/manifest.json"
	key, err := c.claudeReleaseFile(ctx, claudeKeyURL)
	if err != nil {
		return nil, err
	}
	body, err := c.claudeReleaseFile(ctx, url)
	if err != nil {
		return nil, err
	}
	signature, err := c.claudeReleaseFile(ctx, url+".sig")
	if err != nil {
		return nil, err
	}
	platforms, err := verifyClaudeManifest(version, key, body, signature, c.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalidClaudeManifest, err)
	}
	return platforms, nil
}

func (c *Catalog) claudeReleaseFile(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Claude release HTTP status %d", res.StatusCode)
	}
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, fmt.Errorf("invalid Claude release response size")
	}
	return body, nil
}

func verifyClaudeManifest(version string, key, body, signature []byte, now time.Time) (map[string]claudeManifestEntry, error) {
	keys, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(key))
	if err != nil {
		return nil, err
	}
	var pinned openpgp.EntityList
	for _, entity := range keys {
		if hex.EncodeToString(entity.PrimaryKey.Fingerprint) == claudeKeyFingerprint {
			pinned = append(pinned, entity)
		}
	}
	if len(pinned) != 1 {
		return nil, fmt.Errorf("Claude release key fingerprint mismatch")
	}
	if _, err = openpgp.CheckArmoredDetachedSignature(pinned, bytes.NewReader(body), bytes.NewReader(signature), &packet.Config{Time: func() time.Time { return now }}); err != nil {
		return nil, err
	}
	var manifest struct {
		Version   string                         `json:"version"`
		Platforms map[string]claudeManifestEntry `json:"platforms"`
	}
	if json.Unmarshal(body, &manifest) != nil || manifest.Version != version || len(manifest.Platforms) == 0 {
		return nil, fmt.Errorf("invalid Claude release manifest version or platforms")
	}
	return manifest.Platforms, nil
}
