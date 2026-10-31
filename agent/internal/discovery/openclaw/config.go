package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	adapteropenclaw "github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
)

const (
	configTimeout     = 5 * time.Second
	configErrorSample = 160
)

// errPathAbsent means OpenClaw has no value at that config path. It is a normal
// empty result, not a failed scan.
var errPathAbsent = errors.New("openclaw config path absent")

type agentsConfig struct {
	Defaults struct {
		Workspace string `json:"workspace"`
		Model     string `json:"model"`
		Cwd       string `json:"cwd"`
	} `json:"defaults"`
	Entries map[string]agentEntry `json:"entries"`
}

type agentEntry struct {
	Workspace string `json:"workspace"`
	Model     any    `json:"model"`
}

type channelEntry struct {
	Enabled  *bool                      `json:"enabled"`
	Accounts map[string]json.RawMessage `json:"accounts"`
}

type pluginsConfig struct {
	Enabled *bool                  `json:"enabled"`
	Allow   []string               `json:"allow"`
	Deny    []string               `json:"deny"`
	Load    pluginLoad             `json:"load"`
	Entries map[string]pluginEntry `json:"entries"`
}

type pluginLoad struct {
	Paths []string `json:"paths"`
}

type pluginEntry struct {
	Enabled *bool `json:"enabled"`
	Hooks   struct {
		AllowConversationAccess *bool `json:"allowConversationAccess"`
		AllowPromptInjection    *bool `json:"allowPromptInjection"`
	} `json:"hooks"`
}

type mcpConfig struct {
	Servers map[string]mcpServer `json:"servers"`
}

type mcpServer struct {
	Command    string          `json:"command"`
	URL        string          `json:"url"`
	Transport  string          `json:"transport"`
	ToolFilter json.RawMessage `json:"toolFilter"`
}

type skillsConfig struct {
	AllowBundled *bool                 `json:"allowBundled"`
	Entries      map[string]skillEntry `json:"entries"`
	Load         struct {
		ExtraDirs []string `json:"extraDirs"`
	} `json:"load"`
}

type skillEntry struct {
	Enabled *bool `json:"enabled"`
}

type modelsConfig struct {
	Mode      string                   `json:"mode"`
	Providers map[string]modelProvider `json:"providers"`
}

type modelProvider struct {
	BaseURL string       `json:"baseUrl"`
	API     string       `json:"api"`
	Models  []modelEntry `json:"models"`
}

type modelEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type hooksConfig struct {
	Enabled  *bool `json:"enabled"`
	Internal struct {
		Enabled *bool                `json:"enabled"`
		Entries map[string]hookEntry `json:"entries"`
	} `json:"internal"`
}

type hookEntry struct {
	Enabled *bool `json:"enabled"`
}

// productConfig is the read-only subset of OpenClaw configuration used for
// asset discovery. Credentials (apiKey, tokens, headers, env) are never decoded
// into discovery structs.
type productConfig struct {
	Agents   agentsConfig
	Channels map[string]channelEntry
	Plugins  pluginsConfig
	MCP      mcpConfig
	Skills   skillsConfig
	Models   modelsConfig
	Hooks    hooksConfig
	// present records which config paths were readable.
	present map[string]bool
}

// readConfigPath runs `openclaw config get <path> --json` for the target home.
// The environment overrides are OpenClaw's own configuration contract, not
// Axivow settings.
func readConfigPath(ctx context.Context, exe, home, path string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, configTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, "config", "get", path, "--json")
	cmd.Env = append(os.Environ(),
		"OPENCLAW_CONFIG_PATH="+adapteropenclaw.ConfigPath(home),
		"OPENCLAW_STATE_DIR="+adapteropenclaw.OpenClawHome(home),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("openclaw config get %s: %w (%s)", path, err, truncate(stderr.String(), configErrorSample))
	}
	out := stdout.Bytes()
	if errorEnvelope(out) {
		return nil, errPathAbsent
	}
	return out, nil
}

// errorEnvelope detects OpenClaw's `{"ok":false,"error":...}` CLI response for
// a missing or unreadable path.
func errorEnvelope(data []byte) bool {
	var probe struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || probe.OK == nil {
		return false
	}
	return !*probe.OK
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// loadProductConfig reads each discovery path independently. A missing path is
// an empty, complete result; an execution or parse failure marks the scan
// incomplete so Backend never tombstones assets on a failed read.
func loadProductConfig(ctx context.Context, exe, home string, read func(context.Context, string, string, string) ([]byte, error)) (productConfig, bool) {
	cfg := productConfig{present: map[string]bool{}}
	if read == nil {
		read = readConfigPath
	}
	complete := true
	steps := []struct {
		path   string
		target any
	}{
		{"agents", &cfg.Agents},
		{"channels", &cfg.Channels},
		{"plugins", &cfg.Plugins},
		{"mcp", &cfg.MCP},
		{"skills", &cfg.Skills},
		{"models", &cfg.Models},
		{"hooks", &cfg.Hooks},
	}
	for _, step := range steps {
		data, err := read(ctx, exe, home, step.path)
		if errors.Is(err, errPathAbsent) {
			cfg.present[step.path] = true
			continue
		}
		if err != nil {
			complete = false
			continue
		}
		if err := json.Unmarshal(data, step.target); err != nil {
			complete = false
			continue
		}
		cfg.present[step.path] = true
	}
	return cfg, complete
}

// baseURLHost returns only scheme + host from a provider base URL, dropping
// userinfo, path, query and fragment. Invalid URLs yield an empty string.
func baseURLHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
