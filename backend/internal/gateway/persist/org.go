package persist

import (
	"errors"
	"sync/atomic"
)

// ErrOrganizationNotSet is returned when a store operation needs an
// organization but none was configured. Stores never fall back to an
// unfiltered query: cross-organization data must not leak.
var ErrOrganizationNotSet = errors.New("gateway persist: organization id not set")

// ErrOrganizationMismatch is returned when a caller passes an explicit
// organization that differs from the one bound to the store.
var ErrOrganizationMismatch = errors.New("gateway persist: organization id mismatch")

// orgScope is the concurrency-safe organization binding shared by every
// persist store. Stores are configured once at startup but read on every
// ingest/query path, so the value is swapped atomically.
type orgScope struct{ id atomic.Value } // stores string

// Set binds the store to one organization. An empty id unbinds it.
func (o *orgScope) Set(id string) { o.id.Store(id) }

// required returns the bound organization or ErrOrganizationNotSet.
func (o *orgScope) required() (string, error) {
	if id, ok := o.id.Load().(string); ok && id != "" {
		return id, nil
	}
	return "", ErrOrganizationNotSet
}

// resolve picks the organization for a write that also receives an explicit
// orgID. A bound organization always wins and an explicit value that differs
// from it is rejected; when the store is unbound the explicit value is used.
func (o *orgScope) resolve(explicit string) (string, error) {
	bound, err := o.required()
	if err == nil {
		if explicit != "" && explicit != bound {
			return "", ErrOrganizationMismatch
		}
		return bound, nil
	}
	if explicit == "" {
		return "", ErrOrganizationNotSet
	}
	return explicit, nil
}
