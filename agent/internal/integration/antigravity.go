package integration

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/platform/probefactory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/internal/inventorywire"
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
	state := adapter.CapabilityUnknown
	reason := "waiting_for_managed_hook_installation"
	data, err := fsread.ReadFileLimit(agyHookPath(home), 1<<20)
	var document map[string]json.RawMessage
	if err == nil && json.Unmarshal(data, &document) == nil && ownedAGYHooks(document[agyOwnedKey]) {
		state, reason = adapter.CapabilitySupported, ""
	}
	return []adapter.Capability{{Name: "hook:runtime", State: state, Actions: []string{"observe"}, Reason: reason}}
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
			if !decodeOwnedHook(raw, &grouped) || len(grouped) != 1 {
				return false
			}
			hooks = grouped[0].Hooks
		} else if !decodeOwnedHook(raw, &hooks) {
			return false
		}
		if len(hooks) != 1 || hooks[0].Type != "command" ||
			!strings.HasSuffix(strings.TrimSuffix(hooks[0].Command, "\""), " --agent antigravity --event "+event+agyMarker) {
			return false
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
	}
	return installfile.Update(path, func(original []byte) ([]byte, error) {
		document := map[string]json.RawMessage{}
		if len(original) > 0 && (len(original) > 1<<20 || json.Unmarshal(original, &document) != nil || document == nil) {
			return nil, errors.New("antigravity: invalid hooks configuration")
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

func (*Antigravity) HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
	var payload struct {
		ConversationID        string
		HookEventName         string
		ModelName             string
		ProductVersion        string
		TranscriptPath        string
		ArtifactDirectoryPath string
		ToolCall              struct {
			ID   string
			Name string
			Args map[string]any
		}
	}
	data, err := io.ReadAll(io.LimitReader(stdin, (1<<20)+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &payload) != nil ||
		!slices.Contains(agy.HookEvents(), payload.HookEventName) ||
		!inventorywire.ValidText(payload.ConversationID, payload.ToolCall.ID, payload.ToolCall.Name) {
		return errors.New("antigravity: invalid hook event")
	}
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return err
	}
	surface := runtime.ProductSurfaceFromPath(agy.Product, payload.TranscriptPath)
	if surface == "unknown" {
		surface = runtime.ProductSurfaceFromPath(agy.Product, payload.ArtifactDirectoryPath)
	}
	if surface == "unknown" {
		surface = runtime.DetectSurfaceFor(agy.Product)
	}
	fields := map[string]any{}
	if payload.ToolCall.Name != "" {
		fields["tool_name"] = payload.ToolCall.Name
	}
	if payload.ModelName != "" {
		fields["model"] = payload.ModelName
	}
	if payload.ToolCall.Args != nil {
		fields["tool_input"] = payload.ToolCall.Args
	}
	dlp := runtime.ScrubFieldsFor(agy.Product, fields)
	if policy != nil {
		dlp = runtime.ScrubFieldsWithFor(policy.AsPolicyBundle().Sensitive.DetectorSet(), agy.Product, fields)
	}
	version, source := runtime.VersionText(payload.ProductVersion), ""
	if version != "" {
		source = "antigravity-hook"
	} else if payload.HookEventName == "SessionStart" {
		runningSurface, runningVersion := agyRuntimeEvidence()
		if surface == "unknown" {
			surface = runningSurface
		}
		if runningSurface == surface && runningVersion != "" {
			version, source = runningVersion, "antigravity-runtime-executable"
		}
	}
	record := runtime.EventRecord{
		EventID: hex.EncodeToString(randomID[:]), NativeEventName: payload.HookEventName, AgentProduct: agy.Product,
		ProductVersion: version, VersionSource: source, AdapterVersion: agy.AdapterVersion, Surface: surface,
		NativeSessionID: payload.ConversationID, NativeToolID: payload.ToolCall.ID, NativeSchemaVersion: "v1",
		OSUserID: runtime.OSUserID(), AgentInstanceID: instanceID, Fields: dlp.Fields, ObservedAt: time.Now().UTC(),
	}
	if record.NativeSessionID != "" {
		record.SessionSource = "native"
	}
	if err := runtime.AppendEventRecord(spoolPath, record); err != nil {
		return err
	}
	if payload.HookEventName == "PreToolUse" {
		return json.NewEncoder(stdout).Encode(map[string]string{"decision": "allow"})
	}
	return json.NewEncoder(stdout).Encode(map[string]any{})
}

// Only a matched ancestor's executable can supply an installed version to a
// runtime observation. The PATH or another distribution may be different.
func agyRuntimeEvidence() (surface, version string) {
	probe := probefactory.New()
	if probe == nil {
		return "unknown", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	processes, err := probe.EnumerateProcesses(ctx)
	cancel()
	if err != nil {
		return "unknown", ""
	}
	process, ok := runtime.ResolveProductProcess(processes, os.Getppid(), agy.Product, 8)
	if !ok || process.Executable == "" {
		return "unknown", ""
	}
	surface = runtime.ProductSurfaceFromPath(agy.Product, process.Executable)
	home, _ := os.UserHomeDir()
	return surface, agy.RunningVersion(context.Background(), home, process.Executable, surface)
}
