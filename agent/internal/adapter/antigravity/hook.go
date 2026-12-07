// Package antigravity bridges native lifecycle hooks to Axivow runtime events.
package antigravity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/platform/probefactory"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/internal/inventorywire"
)

func JudgeDeny(event, reason string) []byte {
	if event != "PreToolUse" {
		return nil
	}
	data, _ := json.Marshal(map[string]string{"decision": "deny", "reason": runtime.BrandReason(reason)})
	return append(data, '\n')
}

func HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.PolicySource, spoolPath, instanceID string) error {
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
		_ = runtime.RecordCoverageGap(spoolPath, agy.Product, agy.AdapterVersion, instanceID, "invalid_hook_event", "Invalid Antigravity hook input")
		return errors.New("antigravity: invalid hook event")
	}
	surface := HookSurface(payload.TranscriptPath, payload.ArtifactDirectoryPath)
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
	bundle := runtime.DefaultObserveBundle()
	if policy != nil {
		bundle = policy.AsPolicyBundle()
	}
	decision, deny := runtime.SynchronousDecision(adapter.RuntimeEvent{
		Product: agy.Product, NativeEventName: payload.HookEventName, Fields: fields,
	}, false)
	dlp := runtime.ScrubFieldsWithFor(bundle.Sensitive.DetectorSet(), agy.Product, fields)
	if metadata := dlp.Metadata(false); metadata != nil {
		dlp.Fields["_axivow_dlp"] = metadata
	}
	version, source := runtime.VersionText(payload.ProductVersion), ""
	if version != "" {
		source = "antigravity-hook"
	}
	if surface == "unknown" || (payload.HookEventName == "SessionStart" && version == "") {
		runningSurface, runningVersion := agyRuntimeEvidence()
		if surface == "unknown" {
			surface = runningSurface
		}
		if version == "" && runningSurface == surface && runningVersion != "" {
			version, source = runningVersion, "antigravity-runtime-executable"
		}
	}
	eventID := rand.Text()
	if payload.HookEventName == "PreToolUse" && payload.ConversationID != "" && payload.ToolCall.ID != "" {
		// The CLI fallback audit uses the same payload digest to link the tool event.
		id := sha256.Sum256(data)
		eventID = hex.EncodeToString(id[:16])
	}
	record := runtime.EventRecord{
		EventID: eventID, NativeEventName: payload.HookEventName, AgentProduct: agy.Product,
		ProductVersion: version, VersionSource: source, AdapterVersion: agy.AdapterVersion, Surface: surface,
		NativeSessionID: payload.ConversationID, NativeToolID: payload.ToolCall.ID, NativeSchemaVersion: "v1",
		OSUserID: runtime.OSUserID(), AgentInstanceID: instanceID, Fields: dlp.Fields, Coverage: dlp.Coverage, ObservedAt: time.Now().UTC(),
	}
	if record.NativeSessionID != "" {
		record.SessionSource = "native"
	}
	if err := runtime.AppendEventRecord(spoolPath, record); err != nil {
		log.Printf("Antigravity hook event spool: %v", err)
	}
	if deny {
		if _, err := stdout.Write(JudgeDeny(payload.HookEventName, decision.Reason)); err != nil {
			return err
		}
		audit := record
		audit.EventID, audit.NativeEventName = eventID+"-decision", "AxivowPolicyDecision"
		audit.ProductVersion, audit.VersionSource = "", ""
		audit.Coverage = nil
		action, status := runtime.DecisionLabelsFor(agy.Product, decision)
		audit.Fields = map[string]any{
			"action": action, "execution_status": status, "rule_id": decision.RuleID,
			"reason": decision.Reason, "control_point": payload.HookEventName,
			"policy_version": bundle.Version, "target_event_id": record.EventID,
		}
		if err := runtime.AppendEventRecord(spoolPath, audit); err != nil {
			log.Printf("Antigravity hook decision spool: %v", err)
		}
		return nil
	}
	if payload.HookEventName == "PreToolUse" {
		return json.NewEncoder(stdout).Encode(map[string]string{"decision": "allow"})
	}
	return json.NewEncoder(stdout).Encode(map[string]any{})
}

func HookSurface(transcript, artifacts string) string {
	if surface := runtime.ProductSurfaceFromPath(agy.Product, transcript); surface != "unknown" {
		return surface
	}
	if surface := runtime.ProductSurfaceFromPath(agy.Product, artifacts); surface != "unknown" {
		return surface
	}
	return runtime.DetectSurfaceFor(agy.Product)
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
