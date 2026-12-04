package productversion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// These three files are unmodified public Anthropic release artifacts.
func claudeFixture(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/claude/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSignedClaudeManifest(t *testing.T) {
	key := claudeFixture(t, "claude-code.asc")
	body := claudeFixture(t, "manifest.json")
	sig := claudeFixture(t, "manifest.json.sig")
	now := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	if got, err := verifyClaudeManifest("2.1.329", key, body, sig, now); err != nil || got["darwin-arm64"].Size != 360277120 {
		t.Fatalf("official manifest: %v, %v", got, err)
	}
	changed := []byte(strings.Replace(string(body), "8c172956", "0c172956", 1))
	if _, err := verifyClaudeManifest("2.1.329", key, changed, sig, now); err == nil {
		t.Fatal("accepted modified manifest")
	}
	if _, err := verifyClaudeManifest("2.1.328", key, body, sig, now); err == nil {
		t.Fatal("accepted correctly signed wrong release")
	}
	if _, err := verifyClaudeManifest("2.1.329", sig, body, sig, now); err == nil {
		t.Fatal("accepted missing signing key")
	}
}

type claudeTransport func(*http.Request) (*http.Response, error)

func (f claudeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClaudeNativePlatformDigestAndCache(t *testing.T) {
	files := map[string]string{
		claudeKeyURL: string(claudeFixture(t, "claude-code.asc")),
		claudeReleaseRoot + "2.1.329/manifest.json":     string(claudeFixture(t, "manifest.json")),
		claudeReleaseRoot + "2.1.329/manifest.json.sig": string(claudeFixture(t, "manifest.json.sig")),
	}
	offline, corrupt, requests := false, false, 0
	c := NewCatalog()
	c.client.Transport = claudeTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		body, ok := files[r.URL.String()]
		code := http.StatusOK
		if !ok || offline {
			code = http.StatusServiceUnavailable
		}
		if corrupt && strings.HasSuffix(r.URL.Path, "manifest.json") {
			body += "x"
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t0 := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	now := t0
	c.now = func() time.Time { return now }
	const linux = "30e2724e2aecb1bf5dc9f3130901afb71c5fa229051c190a6d7ad9aff6378d6d"
	const linuxSize = 377545232
	const mac = "8c1729568b19cdadedd0a978bf692f9f279ef554c8a333c4e132b94fd8725550"
	check := func(os, arch, release, digest string, size int64, want bool) {
		t.Helper()
		if got := c.VerifyClaudeNative(context.Background(), os, arch, release, digest, size); got != want {
			t.Fatalf("%s/%s %s: verified %v, want %v", os, arch, release, got, want)
		}
	}
	check("linux", "amd64", "2.1.88", linux, linuxSize, false)
	check("linux", "amd64", "../keys", linux, linuxSize, false)
	if requests != 0 {
		t.Fatal("invalid versions reached vendor")
	}
	check("linux", "amd64", "2.1.329", linux, linuxSize, true)
	check("darwin", "arm64", "2.1.329", mac, 360277120, true)
	check("darwin", "arm64", "2.1.329", linux, linuxSize, false)
	check("linux", "amd64", "2.1.329", "0"+linux[1:], linuxSize, false)
	check("linux", "x64", "2.1.329", "1ad6247ddadb174a78ce065483d860e4287f60710eabeb60ccde8b125dc8ee2f", 363908360, true)
	check("linux", "amd64", "2.1.329", linux, linuxSize-1, false)
	if requests != 3 {
		t.Fatalf("expected one manifest lookup, got %d calls", requests)
	}
	offline, now = true, t0.Add(24*time.Hour-30*time.Second)
	check("linux", "amd64", "2.1.329", linux, linuxSize, true)
	now = t0.Add(24 * time.Hour)
	check("linux", "amd64", "2.1.329", linux, linuxSize, true)
	now = t0.Add(24*time.Hour + time.Second)
	check("linux", "amd64", "2.1.329", linux, linuxSize, false)
	if requests != 4 {
		t.Fatalf("retry cooldown failed: %d requests", requests)
	}
	offline, now = false, now.Add(time.Minute)
	check("linux", "amd64", "2.1.329", linux, linuxSize, true)
	corrupt, now = true, now.Add(time.Hour)
	check("linux", "amd64", "2.1.329", linux, linuxSize, false)
}

// Set both paths to run the offline byte-for-byte release validation.
func TestClaudeNativeReleaseFiles(t *testing.T) {
	linux, mac := os.Getenv("AXIVOW_CLAUDE_LINUX_X64"), os.Getenv("AXIVOW_CLAUDE_DARWIN_ARM64")
	if linux == "" && mac == "" {
		t.Skip("no release binaries supplied")
	}
	key, body, sig := claudeFixture(t, "claude-code.asc"), claudeFixture(t, "manifest.json"), claudeFixture(t, "manifest.json.sig")
	manifest, err := verifyClaudeManifest("2.1.329", key, body, sig, time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for platform, path := range map[string]string{"linux-x64": linux, "darwin-arm64": mac} {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(file, 1<<30))
		file.Close()
		digest, entry := hex.EncodeToString(hash.Sum(nil)), manifest[platform]
		t.Logf("%s bytes=%d sha256=%s", platform, n, digest)
		if err != nil || n != entry.Size || digest != entry.SHA256 {
			t.Errorf("%s differs from signed manifest", platform)
		}
	}
}
