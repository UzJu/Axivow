package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	bridge "github.com/UzJu/Axivow/agent/internal/adapter/antigravity"
	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

type Antigravity struct{}

var _ HookHandler = (*Antigravity)(nil)

func (*Antigravity) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: agy.Product, DisplayName: "Antigravity", Lifecycle: adapter.LifecyclePreview, Version: agy.AdapterVersion}
}

func (*Antigravity) InstanceID(home string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(home)))
	return agy.Product + "-" + hex.EncodeToString(sum[:8])
}

func (*Antigravity) ProjectRoots(home string) []string { return agy.ProjectRoots(home) }

func (*Antigravity) Discover(ctx context.Context, home string, workspaces []string) inventory.Snapshot {
	return agy.Discover(ctx, home, workspaces)
}

func (*Antigravity) Capabilities(home string) []adapter.Capability {
	const waiting = "waiting_for_managed_hook_installation"
	observe := adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Actions: []string{"observe"}, Reason: waiting}
	control := adapter.Capability{Name: "hook:sync:PreToolUse", State: adapter.CapabilityUnknown, Actions: []string{"block"}, Reason: waiting}
	data, err := fsread.ReadFileLimit(agyHookPath(home), 1<<20)
	if err == nil {
		document, decodeErr := parseAGYDocument(data)
		if decodeErr == nil && ownedAGYHooks(document[agyOwnedKey]) {
			observe.State, observe.Reason = adapter.CapabilitySupported, ""
			var events map[string]json.RawMessage
			if json.Unmarshal(document[agyOwnedKey], &events) == nil && len(events["PreToolUse"]) != 0 {
				control.State, control.Reason = adapter.CapabilitySupported, ""
			}
		}
	}
	return []adapter.Capability{observe, control}
}

func agyHookPath(home string) string { return filepath.Join(home, ".gemini", "config", "hooks.json") }

func (*Antigravity) Paths(home, _ string) InstallPaths {
	return InstallPaths{SettingsPath: agyHookPath(home)}
}

const agyOwnedKey = "axivow-agent"
const agyMarker = " --managed-by axivow"

type agyHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}
type agyHookGroup struct {
	Hooks []agyHook `json:"hooks"`
}

func (a *Antigravity) Install(opts InstallOptions) error {
	if !opts.Hooks.Enabled {
		return nil
	}
	if !filepath.IsAbs(opts.ExePath) || !filepath.IsAbs(opts.AxivowConfigPath) ||
		strings.ContainsAny(opts.ExePath+opts.AxivowConfigPath, "\x00\r\n") {
		return errors.New("antigravity: hook executable and config require absolute paths")
	}
	if _, err := os.Stat(filepath.Join(opts.Home, ".gemini", "config")); err != nil {
		if os.IsNotExist(err) {
			return adapter.ErrProductNotInstalled
		}
		return err
	}
	path := firstNonEmpty(opts.SettingsPath, agyHookPath(opts.Home))
	prefix := hookcmd.ShellQuote(opts.ExePath) + " hook --config " + hookcmd.ShellQuote(opts.AxivowConfigPath)
	if goruntime.GOOS == "windows" {
		if strings.ContainsAny(opts.ExePath+opts.AxivowConfigPath, "\"%!^&|<>") {
			return errors.New("antigravity: unsupported cmd path characters")
		}
		// cmd strips an outer quote pair before running an executable whose
		// own path and arguments are quoted.
		prefix = "\"\"" + opts.ExePath + "\" hook --config \"" + opts.AxivowConfigPath + "\""
	}
	groups := map[string]any{}
	timeout := opts.Hooks.TimeoutSeconds
	if timeout <= 0 {
		timeout = 10
	}
	for _, event := range agy.HookEvents() {
		command := prefix + " --agent antigravity --event " + event + agyMarker
		if goruntime.GOOS == "windows" {
			command += "\""
		}
		hook := agyHook{Type: "command", Command: command, Timeout: timeout}
		if event == "PreToolUse" || event == "PostToolUse" {
			groups[event] = []agyHookGroup{{Hooks: []agyHook{hook}}}
		} else {
			groups[event] = []agyHook{hook}
		}
	}
	value, err := json.Marshal(groups)
	if err != nil {
		return err
	}
	return updateAGYHooks(path, value)
}

func (*Antigravity) Uninstall(opts UninstallOptions) error {
	path := firstNonEmpty(opts.SettingsPath, agyHookPath(opts.Home))
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	return updateAGYHooks(path, nil)
}

func ownedAGYHooks(value json.RawMessage) bool {
	var events map[string]json.RawMessage
	if json.Unmarshal(value, &events) != nil || len(events) == 0 {
		return false
	}
	for event, raw := range events {
		if !slices.Contains(agy.HookEvents(), event) {
			return false
		}
		var hooks []agyHook
		if event == "PreToolUse" || event == "PostToolUse" {
			var grouped []agyHookGroup
			if !decodeOwnedHook(raw, &grouped) || len(grouped) == 0 {
				return false
			}
			for _, group := range grouped {
				if len(group.Hooks) == 0 {
					return false
				}
				hooks = append(hooks, group.Hooks...)
			}
		} else if !decodeOwnedHook(raw, &hooks) {
			return false
		}
		if len(hooks) == 0 {
			return false
		}
		for _, hook := range hooks {
			if hook.Type != "command" ||
				!strings.HasSuffix(strings.TrimSuffix(hook.Command, "\""), " --agent antigravity --event "+event+agyMarker) {
				return false
			}
		}
	}
	return true
}

func decodeOwnedHook(data []byte, out any) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(out) == nil
}

func updateAGYHooks(path string, value json.RawMessage) error {
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || info.Size() > 1<<20) {
		return errors.New("antigravity: hooks file is not a bounded regular file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return installfile.Update(path, func(original []byte) ([]byte, error) {
		document, err := parseAGYDocument(original)
		if err != nil {
			return nil, err
		}
		if existing, ok := document[agyOwnedKey]; ok {
			if !ownedAGYHooks(existing) {
				if value == nil {
					return nil, nil
				}
				return nil, errors.New("antigravity: another hook owns the axivow-agent name")
			}
		} else if value == nil {
			return nil, nil
		}
		if value == nil {
			delete(document, agyOwnedKey)
		} else {
			document[agyOwnedKey] = value
		}
		return json.MarshalIndent(document, "", "  ")
	})
}

func parseAGYDocument(data []byte) (map[string]json.RawMessage, error) {
	document := map[string]json.RawMessage{}
	if len(data) == 0 {
		return document, nil
	}
	invalid := errors.New("antigravity: invalid or duplicate hook configuration keys")
	if len(data) > 1<<20 || !json.Valid(data) {
		return nil, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if _, exists := document[key]; err != nil || !ok || exists {
			return nil, invalid
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, invalid
		}
		document[key] = value
	}
	return document, nil
}

func (*Antigravity) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	return bridge.HandleHook(stdin, stdout, policy, spoolPath, instanceID)
}
