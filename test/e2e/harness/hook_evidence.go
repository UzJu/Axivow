package harness

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// HookAudit summarizes test-owned settings and event spools without logging
// prompts, tool inputs, or hook payloads.
type HookAudit struct {
	Product    string         `json:"product"`
	Version    string         `json:"version"`
	Scenario   string         `json:"scenario"`
	Scope      string         `json:"scope"`
	Registered []string       `json:"registered,omitempty"`
	Upstream   map[string]int `json:"upstream,omitempty"`
	Observed   map[string]int `json:"observed"`
}

func HookAuditEnabled() bool { return os.Getenv("AXIVOW_TEST_HOOK_EVIDENCE") == "1" }

func (audit *HookAudit) CaptureSettings(t *testing.T, path string) {
	t.Helper()
	var settings struct {
		Hooks map[string]any `yaml:"hooks"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &settings); err != nil {
		t.Fatalf("decode test hook settings: %v", err)
	}
	for event := range settings.Hooks {
		audit.Registered = append(audit.Registered, event)
	}
	slices.Sort(audit.Registered)
}

func (audit *HookAudit) LogOnCleanup(t *testing.T, spool, upstream string) {
	t.Helper()
	if audit.Scope == "" {
		audit.Scope = "real_client"
	}
	t.Cleanup(func() {
		audit.Observed = make(map[string]int)
		file, err := os.Open(spool)
		if err == nil {
			defer file.Close()
			scanner := bufio.NewScanner(file)
			scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
			for scanner.Scan() {
				var event struct {
					Product string `json:"agent_product"`
					Name    string `json:"native_event_name"`
				}
				if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
					t.Errorf("decode test spool event: %v", err)
					continue
				}
				if event.Product == audit.Product && event.Name != "" {
					audit.Observed[event.Name]++
				}
			}
			if err := scanner.Err(); err != nil {
				t.Errorf("read test spool: %v", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("open test spool: %v", err)
		}
		if upstream != "" {
			data, err := os.ReadFile(upstream)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("read native hook evidence: %v", err)
			}
			audit.Upstream = make(map[string]int)
			for _, name := range strings.Fields(string(data)) {
				audit.Upstream[name]++
			}
		}
		data, err := json.Marshal(audit)
		if err != nil {
			t.Error(err)
			return
		}
		t.Logf("AXIVOW_HOOK_EVIDENCE %s", data)
	})
}
