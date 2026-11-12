package admin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

// ErrInvalidConfig reports a route/provider document that fails validation.
// HTTP callers map it to 400; persistence failures stay 500.
var ErrInvalidConfig = errors.New("invalid gateway config")

// UpdateRoutes validates the route table, persists the complete current
// document (routes + providers) and only then swaps the in-memory state. A
// validation or save failure leaves memory untouched.
func (s *Store) UpdateRoutes(ctx context.Context, routes []routing.Route) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if _, err := routing.New(routes); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	s.mu.RLock()
	providers := append([]policy.Provider(nil), s.providers...)
	s.mu.RUnlock()
	return s.saveConfigAndSwap(ctx, routes, providers)
}

// UpdateProviders validates the provider table (including credential
// references), persists the complete current document and only then swaps the
// in-memory state. A validation or save failure leaves memory untouched.
func (s *Store) UpdateProviders(ctx context.Context, providers []policy.Provider) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if err := validateProviders(providers); err != nil {
		return err
	}
	for _, p := range providers {
		if p.CredentialRef == "" {
			continue
		}
		ok, err := s.credentialExists(ctx, p.CredentialRef)
		if err != nil {
			return fmt.Errorf("检查 provider %s 的 credential_ref: %w", p.ID, err)
		}
		if !ok {
			return fmt.Errorf("%w: provider %s 的 credential_ref %q 不存在", ErrInvalidConfig, p.ID, p.CredentialRef)
		}
	}
	s.mu.RLock()
	routes := append([]routing.Route(nil), s.routes...)
	s.mu.RUnlock()
	return s.saveConfigAndSwap(ctx, routes, providers)
}

// saveConfigAndSwap persists the whole route/provider document and applies it
// in memory only after the save succeeded. In memory-only mode (no PostgreSQL)
// the document is applied directly.
func (s *Store) saveConfigAndSwap(ctx context.Context, routes []routing.Route, providers []policy.Provider) error {
	if s.pg != nil {
		if err := s.pg.SaveConfig(ctx, routes, providers); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.routes, s.providers = routes, providers
	s.dirty = true
	s.mu.Unlock()
	return nil
}

// validateProviders enforces the provider invariants the bundle depends on:
// a non-empty unique id and an absolute http/https base_url.
func validateProviders(providers []policy.Provider) error {
	seen := make(map[string]bool, len(providers))
	for _, p := range providers {
		id := strings.TrimSpace(p.ID)
		if id == "" {
			return fmt.Errorf("%w: provider.id 必填", ErrInvalidConfig)
		}
		if seen[id] {
			return fmt.Errorf("%w: provider.id 重复: %s", ErrInvalidConfig, id)
		}
		seen[id] = true
		u, err := url.Parse(strings.TrimSpace(p.BaseURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%w: provider %s 的 base_url 必须是 http/https URL", ErrInvalidConfig, id)
		}
	}
	return nil
}

// credentialExists reports whether a provider credential reference can be
// resolved. PostgreSQL is the authority when configured; otherwise a
// registered credential store is consulted and an absent store skips the
// check (in-memory test mode).
func (s *Store) credentialExists(ctx context.Context, providerID string) (bool, error) {
	if s.pg != nil {
		return s.pg.CredentialExists(ctx, providerID)
	}
	if s.creds == nil {
		return true, nil
	}
	_, err := s.creds.GetCredential(ctx, providerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
