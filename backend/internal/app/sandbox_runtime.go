package app

import (
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// newSandboxManagerClient builds the only execution backend path. A configured
// but invalid Manager fails startup; there is no legacy runner fallback.
func newSandboxManagerClient(cfg *config.Config) (*sandbox.ManagerClient, error) {
	if cfg.Sandbox.Manager.URL == "" {
		return nil, nil
	}
	if err := cfg.Sandbox.Validate(); err != nil {
		return nil, err
	}
	sessionRef, sessionDigest := cfg.Sandbox.EffectiveSessionImage()
	return sandbox.NewManagerClient(sandbox.ManagerClientConfig{
		URL:             cfg.Sandbox.Manager.URL,
		CAFile:          cfg.Sandbox.Manager.CAFile,
		CertFile:        cfg.Sandbox.Manager.CertFile,
		KeyFile:         cfg.Sandbox.Manager.KeyFile,
		Timeout:         cfg.Sandbox.Manager.Timeout(),
		EvalImageRef:    cfg.Sandbox.EvalImageRef,
		EvalImageDigest: cfg.Sandbox.EvalImageDigest,
		SessionImageRef: sessionRef, SessionImageDigest: sessionDigest,
	})
}
