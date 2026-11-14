package app

import (
	"sync"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
)

// identityHolder owns the enrollment identity and hot-updates it. Re-running
// `axivow-agent enroll` while the daemon is running replaces the token and
// installation id on disk; a revoked token therefore becomes recoverable
// without a restart.
type identityHolder struct {
	mu  sync.RWMutex
	dir string
	id  enrollment.Identity
}

func loadIdentityHolder(dir string) (*identityHolder, error) {
	id, err := enrollment.LoadIdentity(dir)
	if err != nil {
		return nil, err
	}
	// 注意：不调用 enrollment.ValidateIdentity：LoadIdentity 不填 EndpointID，
	// 而 ValidateIdentity 要求 EndpointID 非空，会对合法身份误报。LoadIdentity
	// 已校验 token 与 installation id。
	return &identityHolder{dir: dir, id: id}, nil
}

// Token returns the current agent token. It is the gRPC credential source; the
// value never enters logs or events.
func (h *identityHolder) Token() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id.AgentToken
}

// InstallationID returns the current installation id.
func (h *identityHolder) InstallationID() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id.InstallationID
}

// Snapshot returns a copy of the current identity.
func (h *identityHolder) Snapshot() enrollment.Identity {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id
}

// Reload re-reads the identity directory. It returns changed=true when the
// token or installation id differs from the loaded value.
func (h *identityHolder) Reload() (bool, error) {
	id, err := enrollment.LoadIdentity(h.dir)
	if err != nil {
		return false, err
	}
	h.mu.Lock()
	changed := id.AgentToken != h.id.AgentToken || id.InstallationID != h.id.InstallationID
	h.id = id
	h.mu.Unlock()
	return changed, nil
}

// ReloadAndApply reloads the identity and publishes it to the App and the
// control stream (Hello installation id). It is the supervisor's recovery hook
// for Unauthenticated/PermissionDenied.
func (h *identityHolder) ReloadAndApply(a *App) (bool, error) {
	changed, err := h.Reload()
	if err != nil {
		return false, err
	}
	a.applyIdentity(h.Snapshot())
	return changed, nil
}

// applyIdentity updates the App's in-memory identity snapshot and the
// installation id used in the next AgentHello.
func (a *App) applyIdentity(id enrollment.Identity) {
	a.identMu.Lock()
	a.installationID = id.InstallationID
	a.organizationID = id.OrganizationID
	a.agentToken = id.AgentToken
	a.endpointID = id.EndpointID
	a.identMu.Unlock()
	if a.client != nil {
		a.client.SetInstallationID(id.InstallationID)
	}
}

// identitySnapshot returns a consistent copy of the identity fields. All read
// sites (judge/authorize, uploads, audit, kill switch) use it so a concurrent
// re-enroll cannot race with them.
func (a *App) identitySnapshot() enrollment.Identity {
	a.identMu.RLock()
	defer a.identMu.RUnlock()
	return enrollment.Identity{
		InstallationID: a.installationID,
		OrganizationID: a.organizationID,
		AgentToken:     a.agentToken,
		EndpointID:     a.endpointID,
	}
}

func (a *App) currentInstallationID() string {
	a.identMu.RLock()
	defer a.identMu.RUnlock()
	return a.installationID
}

func (a *App) currentOrganizationID() string {
	a.identMu.RLock()
	defer a.identMu.RUnlock()
	return a.organizationID
}

func (a *App) currentAgentToken() string {
	a.identMu.RLock()
	defer a.identMu.RUnlock()
	return a.agentToken
}

func (a *App) currentEndpointID() string {
	a.identMu.RLock()
	defer a.identMu.RUnlock()
	return a.endpointID
}
