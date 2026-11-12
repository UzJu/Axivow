package policy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

// lkgEnvelopeVersion stamps the on-disk last-known-good format. Version 1 is a
// JSON envelope holding the exact signed bundle bytes plus the detached
// ed25519 signature, so a restarted gateway can verify the LKG with the same
// public key it uses for live bundles.
const lkgEnvelopeVersion = 1

type lkgEnvelope struct {
	Version   int    `json:"version"`
	Raw       string `json:"raw"`
	Signature string `json:"signature"`
}

type Loader struct {
	baseURL       string
	tokenFile     string
	lkgPath       string
	allowUnsigned bool
	client        *http.Client
	pub           ed25519.PublicKey
	cur           atomic.Pointer[Bundle]
	etag          string
}

func NewLoader(cfg config.Config, pub ed25519.PublicKey) *Loader {
	return &Loader{
		baseURL:       strings.TrimRight(cfg.ControlPlane.BaseURL, "/") + "/api/v1/gateway/bundles",
		tokenFile:     cfg.ControlPlane.BundleTokenFileOrDefault(),
		lkgPath:       cfg.ControlPlane.LKGFile,
		allowUnsigned: cfg.ControlPlane.AllowUnsignedLKG,
		client:        &http.Client{Timeout: 10 * time.Second},
		pub:           pub,
	}
}

func (l *Loader) WithLKGPath(path string) *Loader { l.lkgPath = path; return l }

func (l *Loader) Current() *Bundle { return l.cur.Load() }

// Stale reports whether no bundle is loaded or the current bundle is past its
// ExpiresAt, ignoring the configured staleness grace period.
func (l *Loader) Stale(now time.Time) bool {
	b := l.cur.Load()
	return b == nil || (!b.ExpiresAt.IsZero() && now.After(b.ExpiresAt))
}

// StaleFor reports whether the bundle is unusable for serving traffic: it is
// missing, or it expired more than maxStaleness ago. This is the failure-mode
// decision shared by the request path and /readyz, so the grace period is the
// same in both places.
func (l *Loader) StaleFor(now time.Time, maxStaleness time.Duration) bool {
	if maxStaleness < 0 {
		maxStaleness = 0
	}
	b := l.cur.Load()
	if b == nil {
		return true
	}
	return !b.ExpiresAt.IsZero() && now.After(b.ExpiresAt.Add(maxStaleness))
}

// LoadLastKnownGood loads the local bundle if the control plane is unavailable.
// The bundle must be a signed envelope by default. A legacy unsigned LKG is
// only accepted when controlPlane.allowUnsignedLKG is enabled; Refresh rewrites
// the file in the signed format as soon as the control plane is reachable.
func (l *Loader) LoadLastKnownGood() error {
	data, err := os.ReadFile(l.lkgPath)
	if err != nil {
		return err
	}
	raw, sig, signed := decodeLKG(data)
	if !signed {
		if !l.allowUnsigned {
			return errors.New("LKG 不是有效的签名信封（旧的无签名格式或文件损坏），拒绝加载；确认后可用 controlPlane.allowUnsignedLKG: true 临时兼容")
		}
		raw = data
	} else if err := Verify(raw, sig, l.pub); err != nil {
		return fmt.Errorf("LKG 签名校验失败: %w", err)
	}
	b, err := Parse(raw)
	if err != nil {
		return err
	}
	l.cur.Store(b)
	return nil
}

// decodeLKG distinguishes a signed envelope from a legacy raw bundle. signed is
// false when data is not a well-formed envelope; the caller decides whether a
// legacy bundle may be loaded.
func decodeLKG(data []byte) (raw, sig []byte, signed bool) {
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var env lkgEnvelope
	if err := dec.Decode(&env); err != nil {
		return nil, nil, false // not an envelope; treat as legacy/corrupt
	}
	if env.Version != lkgEnvelopeVersion || env.Raw == "" || env.Signature == "" {
		return nil, nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(env.Raw)
	if err != nil {
		return nil, nil, false
	}
	sig, err = base64.StdEncoding.DecodeString(env.Signature)
	if err != nil {
		return nil, nil, false
	}
	return raw, sig, true
}

// writeLKG persists raw and its detached signature as a signed envelope with
// 0600 permissions. The write is atomic (temp file in the same directory,
// fsync, rename) so a crash never leaves a half-written LKG.
func writeLKG(path string, raw, sig []byte) error {
	env := lkgEnvelope{
		Version:   lkgEnvelopeVersion,
		Raw:       base64.StdEncoding.EncodeToString(raw),
		Signature: base64.StdEncoding.EncodeToString(sig),
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bundle.lkg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func (l *Loader) Refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.baseURL, nil)
	if err != nil {
		return err
	}
	if l.etag != "" {
		req.Header.Set("If-None-Match", l.etag)
	}
	token, err := os.ReadFile(l.tokenFile)
	if err != nil {
		return fmt.Errorf("读取控制面令牌: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bundle 状态码 %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(resp.Header.Get("X-Axivow-Signature"))
	if err != nil {
		return errors.New("签名头无效")
	}
	if err := Verify(raw, sig, l.pub); err != nil {
		return err
	}
	b, err := Parse(raw)
	if err != nil {
		return err
	}
	l.cur.Store(b)
	l.etag = resp.Header.Get("ETag")
	if l.lkgPath == "" {
		return nil
	}
	return writeLKG(l.lkgPath, raw, sig)
}
