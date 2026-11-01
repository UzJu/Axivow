package codex

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// IntegrationState is the Axivow-owned record of a Codex integration. It never
// stores Codex's own trust material: trusted_hash is written only by Codex when
// the user reviews hooks, so trust_required stays true until that happens.
type IntegrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	TrustRequired  bool      `json:"trust_required"`
	HooksHash      string    `json:"hooks_hash,omitempty"`
	Integrity      string    `json:"integrity,omitempty"`
	InstalledAt    time.Time `json:"installed_at"`
}

// NewIntegrationState builds the state written after a successful hooks.json
// install. hooksHash is the expected managed-command fingerprint produced by
// ExpectedHooksHash.
func NewIntegrationState(home, hooksHash string) IntegrationState {
	return IntegrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "hooks",
		TrustRequired:  true,
		HooksHash:      hooksHash,
		Integrity:      "ok",
		InstalledAt:    time.Now().UTC(),
	}
}

// WriteIntegrationState writes (or refreshes) the Axivow-owned state file with
// 0600 permissions via a same-directory temp file and rename. It also mirrors
// the install evidence into the Codex home runtime state
// (.axivow-hook-state.json) because Capabilities(home) cannot read the Agent
// state directory.
func WriteIntegrationState(path string, state IntegrationState) error {
	if err := writeJSONState(path, state); err != nil {
		return err
	}
	return mirrorRuntimeState(state)
}

// mirrorRuntimeState records hooks_hash and trust_required where capability
// reporting can see them. A changed hooks fingerprint means the trusted
// definition changed, so the previous last_hook_event_at is cleared to return
// the runtime capability to pending_review.
func mirrorRuntimeState(state IntegrationState) error {
	if state.Home == "" {
		return nil
	}
	home := state.Home
	runtimeState, err := ReadRuntimeState(home)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// 损坏的状态文件只影响运行证据，不让已成功的 hooks 安装失败。
		runtimeState = RuntimeState{}
	}
	if runtimeState.HooksHash != state.HooksHash {
		runtimeState.LastHookEventAt = nil
	}
	runtimeState.HooksHash = state.HooksHash
	runtimeState.TrustRequired = state.TrustRequired
	return WriteRuntimeState(home, runtimeState)
}

// RemoveIntegrationState removes only the Axivow-owned state file.
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
