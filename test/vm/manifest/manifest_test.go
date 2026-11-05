package manifest_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/vm/manifest"
)

func TestLoadExamples(t *testing.T) {
	cases := []struct {
		file       string
		id         string
		os         string
		arch       string
		runner     string
		packageRef string
		layers     []string
	}{
		{
			file:       "macos-15-arm64.yaml",
			id:         "macos-15-arm64",
			os:         "darwin",
			arch:       "arm64",
			runner:     "tart",
			packageRef: "build/axivow-agent-<version>.pkg",
			layers:     []string{"install", "service", "uninstall"},
		},
		{
			file:       "windows-2025-amd64.yaml",
			id:         "windows-2025-amd64",
			os:         "windows",
			arch:       "amd64",
			runner:     "winrm",
			packageRef: "build/axivow-agent-<version>.msi",
			layers:     []string{"install", "upgrade", "service", "uninstall"},
		},
		{
			file:       "ubuntu-24.04-amd64.yaml",
			id:         "ubuntu-24.04-amd64",
			os:         "linux",
			arch:       "amd64",
			runner:     "ssh",
			packageRef: "build/axivow-agent_<version>_amd64.deb",
			layers:     []string{"install", "upgrade", "service", "uninstall", "permissions"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			m, err := manifest.Load(filepath.Join("..", "manifests", tc.file))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			if m.Schema != manifest.SchemaV1 {
				t.Fatalf("Schema = %q, want %q", m.Schema, manifest.SchemaV1)
			}
			if len(m.Targets) != 1 {
				t.Fatalf("len(Targets) = %d, want 1", len(m.Targets))
			}

			target := m.Targets[0]
			if target.ID != tc.id {
				t.Errorf("ID = %q, want %q", target.ID, tc.id)
			}
			if target.OS != tc.os {
				t.Errorf("OS = %q, want %q", target.OS, tc.os)
			}
			if target.Arch != tc.arch {
				t.Errorf("Arch = %q, want %q", target.Arch, tc.arch)
			}
			if target.Runner != tc.runner {
				t.Errorf("Runner = %q, want %q", target.Runner, tc.runner)
			}
			if target.Package != tc.packageRef {
				t.Errorf("Package = %q, want %q", target.Package, tc.packageRef)
			}
			if !slices.Equal(target.Layers, tc.layers) {
				t.Errorf("Layers = %v, want %v", target.Layers, tc.layers)
			}
			if target.Env["AXIVOW_VM_TEST"] != "1" {
				t.Errorf("Env[AXIVOW_VM_TEST] = %q, want %q", target.Env["AXIVOW_VM_TEST"], "1")
			}
		})
	}
}

func TestLoadRejectsUnknownTopLevelField(t *testing.T) {
	path := writeTempManifest(t, `
schema: axivow.vm-matrix/v1
bogus: true
targets:
`)
	_, err := manifest.Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want unknown field error")
	}
	if !strings.Contains(err.Error(), `unknown field "bogus"`) {
		t.Fatalf("Load() error = %v, want unknown field %q", err, "bogus")
	}
}

func TestLoadRejectsUnknownTargetField(t *testing.T) {
	path := writeTempManifest(t, `
schema: axivow.vm-matrix/v1
targets:
  - id: test-target
    os: darwin
    arch: arm64
    runner: tart
    package: build/axivow-agent.pkg
    layers:
      - install
    unexpected: value
`)
	_, err := manifest.Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want unknown field error")
	}
	if !strings.Contains(err.Error(), `unknown field "unexpected"`) {
		t.Fatalf("Load() error = %v, want unknown field %q", err, "unexpected")
	}
}

func TestValidateRejectsDuplicateID(t *testing.T) {
	path := writeTempManifest(t, `
schema: axivow.vm-matrix/v1
targets:
  - id: duplicate
    os: darwin
    arch: arm64
    runner: tart
    package: build/axivow-agent.pkg
    layers:
      - install
  - id: duplicate
    os: linux
    arch: amd64
    runner: ssh
    package: build/axivow-agent.deb
    layers:
      - install
`)
	m, err := manifest.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	err = m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want duplicate id error")
	}
	if !strings.Contains(err.Error(), `duplicate target id "duplicate"`) {
		t.Fatalf("Validate() error = %v, want duplicate id error", err)
	}
}

func TestValidateRejectsInvalidLayer(t *testing.T) {
	path := writeTempManifest(t, `
schema: axivow.vm-matrix/v1
targets:
  - id: test-target
    os: darwin
    arch: arm64
    runner: tart
    package: build/axivow-agent.pkg
    layers:
      - install
      - bogus
`)
	m, err := manifest.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	err = m.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want invalid layer error")
	}
	if !strings.Contains(err.Error(), `invalid layer "bogus"`) {
		t.Fatalf("Validate() error = %v, want invalid layer error", err)
	}
}

func TestPlanFiltersLayers(t *testing.T) {
	m, err := manifest.Load(filepath.Join("..", "manifests", "macos-15-arm64.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	all, err := m.Plan(nil)
	if err != nil {
		t.Fatalf("Plan(nil) error = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("Plan(nil) returned %d jobs, want 3", len(all))
	}

	install, err := m.Plan([]string{"install"})
	if err != nil {
		t.Fatalf("Plan(install) error = %v", err)
	}
	if len(install) != 1 {
		t.Fatalf("Plan(install) returned %d jobs, want 1", len(install))
	}
	if install[0].Target.ID != "macos-15-arm64" || install[0].Layer != "install" {
		t.Fatalf("Plan(install) job = %+v, want macos-15-arm64/install", install[0])
	}

	filtered, err := m.Plan([]string{"install", "uninstall"})
	if err != nil {
		t.Fatalf("Plan(install,uninstall) error = %v", err)
	}
	if len(filtered) != 2 {
		t.Fatalf("Plan(install,uninstall) returned %d jobs, want 2", len(filtered))
	}
	if filtered[0].Layer != "install" || filtered[1].Layer != "uninstall" {
		t.Fatalf("Plan(install,uninstall) layers = [%s %s], want [install uninstall]", filtered[0].Layer, filtered[1].Layer)
	}

	none, err := m.Plan([]string{"upgrade"})
	if err != nil {
		t.Fatalf("Plan(upgrade) error = %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("Plan(upgrade) returned %d jobs, want 0", len(none))
	}
}

func TestPlanRejectsInvalidRequestedLayer(t *testing.T) {
	m, err := manifest.Load(filepath.Join("..", "manifests", "ubuntu-24.04-amd64.yaml"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := m.Plan([]string{"bogus"}); err == nil {
		t.Fatal("Plan(bogus) error = nil, want invalid layer error")
	}
}

func writeTempManifest(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp manifest: %v", err)
	}
	return path
}
