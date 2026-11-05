// Package policy loads the signed gateway bundle from the control plane.
package policy

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/url"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

type Provider struct {
	ID            string `yaml:"id" json:"id"`
	BaseURL       string `yaml:"baseURL" json:"base_url"`
	AuthHeader    string `yaml:"authHeader,omitempty" json:"auth_header,omitempty"`
	CredentialRef string `yaml:"credentialRef,omitempty" json:"credential_ref,omitempty"`
}

type Key struct {
	KeyID         string    `yaml:"keyID" json:"key_id"`
	TenantID      string    `yaml:"tenantID" json:"tenant_id"`
	AppID         string    `yaml:"appID" json:"app_id"`
	Name          string    `yaml:"name,omitempty" json:"name,omitempty"`
	Group         string    `yaml:"group,omitempty" json:"group,omitempty"`
	SecretHash    string    `yaml:"secretHash" json:"-"`
	AllowedModels []string  `yaml:"allowedModels,omitempty" json:"allowed_models,omitempty"`
	Disabled      bool      `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	ExpiresAt     time.Time `yaml:"expiresAt,omitempty" json:"expires_at,omitempty"`
}

type Bundle struct {
	Version   string          `yaml:"version"`
	ExpiresAt time.Time       `yaml:"expiresAt"`
	Routes    []routing.Route `yaml:"routes"`
	Providers []Provider      `yaml:"providers"`
	Detectors []dlp.Detector  `yaml:"detectors"`
	Rules     []inspect.Rule  `yaml:"rules"`
	Keys      []Key           `yaml:"keys"`
}

func (b *Bundle) Validate() error {
	if b.Version == "" {
		return errors.New("bundle.version 必填")
	}
	seen := map[string]bool{}
	for _, p := range b.Providers {
		if p.ID == "" {
			return errors.New("provider.id 必填")
		}
		if seen[p.ID] {
			return fmt.Errorf("provider.id 重复: %s", p.ID)
		}
		seen[p.ID] = true
		u, err := url.Parse(p.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("provider %s 的 baseURL 无效", p.ID)
		}
	}
	if _, err := routing.New(b.Routes); err != nil {
		return fmt.Errorf("routes 无效: %w", err)
	}
	if len(b.Rules) > 0 {
		if _, err := inspect.Compile(b.Detectors, b.Rules); err != nil {
			return fmt.Errorf("rules 无效: %w", err)
		}
	}
	return nil
}

func Parse(raw []byte) (*Bundle, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var b Bundle
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("解析 bundle: %w", err)
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	return &b, nil
}

func Verify(raw, sig []byte, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("bundle 公钥无效")
	}
	if len(sig) != ed25519.SignatureSize {
		return errors.New("bundle 签名无效")
	}
	if !ed25519.Verify(pub, raw, sig) {
		return errors.New("bundle 签名校验失败")
	}
	return nil
}
