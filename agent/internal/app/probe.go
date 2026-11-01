package app

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// startCollectors wires the OS probe into the same event pipeline as Hooks.
// Sampling intervals come from bounded YAML values; the probe never blocks the
// event path when its buffer is full.
func (a *App) startCollectors(ctx context.Context, client *transport.Client) {
	roots := a.probeRoots()
	if len(roots) == 0 {
		a.logger.Info("没有可观察的 AI 产品配置目录，OS 文件探针不启动")
	}
	closer, err := platform.StartCollectors(ctx, newProbe(), platform.CollectorOptions{
		ProcessInterval: time.Duration(a.config.Probe.ProcessIntervalSeconds) * time.Second,
		SocketInterval:  time.Duration(a.config.Probe.SocketIntervalSeconds) * time.Second,
		FileReconcile:   time.Duration(a.config.Probe.FileReconcileSeconds) * time.Second,
		Roots:           roots,
	}, func(ev platform.Evidence) {
		e := a.evidenceToProto(ev)
		if e == nil {
			return
		}
		if client != nil {
			client.Enqueue(e)
		} else {
			a.appendLocalEvent(e)
		}
	})
	if err != nil {
		a.logger.Warn("OS 探针启动失败，仅保留 Hook 事件", "error", err)
		if a.client != nil {
			a.client.SetStatus("degraded")
		}
		return
	}
	go func() {
		<-ctx.Done()
		_ = closer.Close()
	}()
	a.logger.Info("OS 探针已启动", "roots", len(roots))
}

// probeRoots returns the AI product configuration directories worth watching.
// It deliberately does not watch whole workspaces to bound file-scan cost.
func (a *App) probeRoots() []string {
	seen := map[string]bool{}
	var roots []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			return
		}
		seen[p] = true
		roots = append(roots, p)
	}
	for _, home := range a.discoveryHomes() {
		add(filepath.Join(home, ".claude"))
		add(filepath.Join(home, ".codex"))
		add(filepath.Join(home, ".hermes"))
		add(filepath.Join(home, ".agents"))
	}
	for _, ws := range a.config.Discovery.WorkspaceRoots {
		add(filepath.Join(ws, ".claude"))
	}
	sort.Strings(roots)
	return roots
}

// evidenceToProto maps one OS probe observation onto the shared runtime event
// envelope with explicit source and coverage metadata.
func (a *App) evidenceToProto(ev platform.Evidence) *agentv1.RuntimeEvent {
	fields := map[string]any{"kind": ev.Kind, "source_api": "os-probe"}
	switch ev.Kind {
	case platform.EvidenceKindProcess:
		if ev.Process == nil {
			return nil
		}
		fields["pid"] = ev.Process.PID
		fields["ppid"] = ev.Process.PPID
		fields["name"] = ev.Process.Name
		fields["executable"] = ev.Process.Executable
	case platform.EvidenceKindSocket:
		if ev.Socket == nil {
			return nil
		}
		fields["protocol"] = ev.Socket.Protocol
		fields["local_addr"] = ev.Socket.LocalAddr
		fields["remote_addr"] = ev.Socket.RemoteAddr
		fields["state"] = ev.Socket.State
		fields["pid"] = ev.Socket.PID
	case platform.EvidenceKindFile:
		if ev.File == nil {
			return nil
		}
		fields["path_hash"] = ev.File.PathHash
		fields["operation"] = ev.File.Operation
		fields["pid"] = ev.File.PID
	default:
		return nil
	}
	st, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return &agentv1.RuntimeEvent{
		EventId:          newRecordID(),
		Surface:          "os-probe",
		NativeEventName:  "AxivowOSProbe",
		NormalizedFields: st,
		// OS 探针是端点点位证据，不属于任何 AI 产品；不盖产品标签。
		ObservedAtUnixNano: ev.ObservedAt.UTC().UnixNano(),
	}
}
