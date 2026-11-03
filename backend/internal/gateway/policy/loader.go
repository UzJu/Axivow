package policy

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

type Loader struct {
	baseURL   string
	tokenFile string
	lkgPath   string
	client    *http.Client
	pub       ed25519.PublicKey
	cur       atomic.Pointer[Bundle]
	etag      string
}

func NewLoader(cfg config.Config, pub ed25519.PublicKey) *Loader {
	return &Loader{
		baseURL:   strings.TrimRight(cfg.ControlPlane.BaseURL, "/") + "/api/v1/gateway/bundles",
		tokenFile: cfg.ControlPlane.TokenFile,
		lkgPath:   cfg.ControlPlane.LKGFile,
		client:    &http.Client{Timeout: 10 * time.Second},
		pub:       pub,
	}
}

func (l *Loader) WithLKGPath(path string) *Loader { l.lkgPath = path; return l }

func (l *Loader) Current() *Bundle { return l.cur.Load() }

func (l *Loader) Stale(now time.Time) bool {
	b := l.cur.Load()
	return b == nil || (!b.ExpiresAt.IsZero() && now.After(b.ExpiresAt))
}

// LoadLastKnownGood loads the local bundle if the control plane is unavailable.
func (l *Loader) LoadLastKnownGood() error {
	raw, err := os.ReadFile(l.lkgPath)
	if err != nil {
		return err
	}
	b, err := Parse(raw)
	if err != nil {
		return err
	}
	l.cur.Store(b)
	return nil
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
	return os.WriteFile(l.lkgPath, raw, 0o600)
}
