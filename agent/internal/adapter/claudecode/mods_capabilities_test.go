package claudecode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func capabilityState(t *testing.T, caps []adapter.Capability, name string) adapter.CapabilityState {
	t.Helper()
	for _, capability := range caps {
		if capability.Name == name {
			return capability.State
		}
	}
	t.Fatalf("capability %q not found", name)
	return ""
}

func TestModsCapabilitiesReflectInstallStatus(t *testing.T) {
	stateDir := t.TempDir()
	bridgePath := filepath.Join(stateDir, "mods-bridge.json")
	statusPath := ModsStatusPath(bridgePath)

	caps := modsCapabilities(stateDir, "cli", false, "")
	if got := capabilityState(t, caps, "mods.install"); got != adapter.CapabilityUnknown {
		t.Fatalf("mods.install without status = %s", got)
	}
	if got := capabilityState(t, caps, "mods:turn.start"); got != adapter.CapabilityUnknown {
		t.Fatalf("mods:turn.start without status = %s", got)
	}

	if err := WriteModsStatus(statusPath, ModsInstallStatus{State: ModsStateInstalled, Surface: "cli"}); err != nil {
		t.Fatal(err)
	}
	caps = modsCapabilities(stateDir, "cli", false, "")
	if got := capabilityState(t, caps, "mods.install"); got != adapter.CapabilityUnknown {
		t.Fatalf("installed without bridge state = %s, want unknown", got)
	}

	if err := os.WriteFile(bridgePath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	caps = modsCapabilities(stateDir, "cli", false, "")
	if got := capabilityState(t, caps, "mods.install"); got != adapter.CapabilitySupported {
		t.Fatalf("installed with bridge state = %s, want supported", got)
	}
	if got := capabilityState(t, caps, "mods:turn.start"); got != adapter.CapabilitySupported {
		t.Fatalf("mods:turn.start = %s, want supported", got)
	}

	if err := WriteModsStatus(statusPath, ModsInstallStatus{State: ModsStateUnsupported, Reason: "requires 2.1.287+"}); err != nil {
		t.Fatal(err)
	}
	caps = modsCapabilities(stateDir, "cli", false, "")
	if got := capabilityState(t, caps, "mods.install"); got != adapter.CapabilityUnsupported {
		t.Fatalf("unsupported status = %s, want unsupported", got)
	}

	caps = modsCapabilities(stateDir, "cli", true, "disableAllHooks")
	if got := capabilityState(t, caps, "mods.install"); got != adapter.CapabilityUnsupported {
		t.Fatalf("hooks blocked = %s, want unsupported", got)
	}
}
