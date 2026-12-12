package app

import (
	"time"

	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
	httptransport "github.com/UzJu/Axivow/backend/internal/transport/http"
)

func newSkillRunnerStatus(cfg *config.Config) httptransport.SkillRunnerStatus {
	socket := cfg.Sandbox.SkillRunnerSocket
	if socket == "" {
		return nil
	}
	return func() protocol.WorkerStatus { return sandbox.ReadRunnerStatus(socket, time.Now()) }
}

// newSandboxManagerClient configures the general Sandbox API and existing Manager deployments.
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

func newSkillEvaluator(cfg *config.Config) (sandbox.Evaluator, error) {
	if cfg.Sandbox.SkillRunnerSocket != "" {
		return sandbox.NewRunnerClient(cfg.Sandbox.SkillRunnerSocket), nil
	}
	manager, err := newSandboxManagerClient(cfg)
	if err != nil || manager == nil {
		return nil, err
	}
	return manager, nil
}
