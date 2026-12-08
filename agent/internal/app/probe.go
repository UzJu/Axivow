package app

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// startCollectors wires the OS probe into the same event pipeline as Hooks.
// Sampling intervals come from bounded YAML values; the probe never blocks the
// event path when its buffer is full.
func (a *App) startCollectors(ctx context.Context, client *transport.Client, bg *sync.WaitGroup) {
	roots := a.probeRoots()
	if len(roots) == 0 {
		a.logger.Info("没有可观察的 AI 产品配置目录，OS 文件探针不启动")
	}
	assoc := a.newProbeSessionAssoc()
	closer, err := platform.StartCollectors(ctx, newProbe(), platform.CollectorOptions{
		ProcessInterval: time.Duration(a.config.Probe.ProcessIntervalSeconds) * time.Second,
		SocketInterval:  time.Duration(a.config.Probe.SocketIntervalSeconds) * time.Second,
		FileReconcile:   time.Duration(a.config.Probe.FileReconcileSeconds) * time.Second,
		Roots:           roots,
	}, func(ev platform.Evidence) {
		e := a.evidenceToProto(ev, assoc)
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
	bg.Add(1)
	go func() {
		defer bg.Done()
		<-ctx.Done()
		_ = closer.Close()
	}()
	a.logger.Info("OS 探针已启动", "roots", len(roots))
}

// probeRoots returns the directories worth watching: AI product configuration
// directories plus each configured discovery workspace root (bounded by the
// watcher's watch-count and event-rate limits).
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
		for _, root := range []string{"config", "antigravity-cli", "antigravity"} {
			add(filepath.Join(home, ".gemini", root))
		}
	}
	// 工作区根覆盖项目级 .claude/.agents 与直接落在仓库里的配置；观察实现
	// 有监听数/速率上限，超出部分通过 coverage 上报。
	for _, ws := range a.config.Discovery.WorkspaceRoots {
		add(ws)
	}
	sort.Strings(roots)
	return roots
}

// evidenceToProto maps one OS probe observation onto the shared runtime event
// envelope with explicit source, os_user_id, field coverage and session/tool
// weak association. assoc may be nil (no association attempted).
func (a *App) evidenceToProto(ev platform.Evidence, assoc *probeSessionAssoc) *agentv1.RuntimeEvent {
	fields := map[string]any{"kind": ev.Kind, "source_api": "os-probe"}
	var coverage []*agentv1.FieldCoverage
	osUserID := ev.OSUserID
	pid := 0
	image := ""

	switch ev.Kind {
	case platform.EvidenceKindProcess:
		if ev.Process == nil {
			return nil
		}
		pid = ev.Process.PID
		image = ev.Process.Executable
		fields["pid"] = ev.Process.PID
		fields["ppid"] = ev.Process.PPID
		fields["name"] = ev.Process.Name
		fields["executable"] = ev.Process.Executable
		if ev.Process.Cmdline != "" {
			fields["cmdline"] = ev.Process.Cmdline
		}
		if len(ev.Process.Argv) > 0 {
			argv := make([]any, 0, len(ev.Process.Argv))
			for _, arg := range ev.Process.Argv {
				argv = append(argv, arg)
			}
			fields["argv"] = argv
		}
		if ev.Process.StartTime != nil {
			fields["start_time"] = ev.Process.StartTime.UTC().Format(time.RFC3339Nano)
		}
		coverage = append(coverage, platformCoverage(ev.Process.Coverage)...)
	case platform.EvidenceKindSocket:
		if ev.Socket == nil {
			return nil
		}
		pid = ev.Socket.PID
		image = ev.SocketImage
		fields["protocol"] = ev.Socket.Protocol
		fields["local_addr"] = ev.Socket.LocalAddr
		fields["remote_addr"] = ev.Socket.RemoteAddr
		fields["state"] = ev.Socket.State
		fields["pid"] = ev.Socket.PID
		coverage = append(coverage, platformCoverage(ev.Socket.Coverage)...)
	case platform.EvidenceKindFile:
		if ev.File == nil {
			return nil
		}
		pid = ev.File.PID
		fields["path_hash"] = ev.File.PathHash
		// FileOperation 是命名 string 类型，structpb.NewValue 只接受内建 string。
		fields["operation"] = string(ev.File.Operation)
		fields["pid"] = ev.File.PID
		if ev.File.WatchMode != "" {
			fields["watch_mode"] = ev.File.WatchMode
		}
		coverage = append(coverage, platformCoverage(ev.File.Coverage)...)
		if ev.File.PID == 0 && !hasCoveragePath(coverage, "pid") {
			coverage = append(coverage, coverageField("pid", agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN, "该观察机制不报告触发进程 PID"))
		}
	case platform.EvidenceKindCoverage:
		if ev.Coverage == nil {
			return nil
		}
		fields["subject"] = ev.Coverage.Subject
		coverage = append(coverage, platformCoverage(ev.Coverage.Fields)...)
	default:
		return nil
	}

	product := ""
	for _, candidate := range []string{"antigravity", "deepseek-harness"} {
		process := platform.Process{Executable: image}
		if surface := agentruntime.ProductSurfaceFromPath(candidate, agentruntime.ProcessBasename(process)); surface != "unknown" {
			product = candidate
			fields["process_agent_product"] = candidate
			fields["process_surface"] = surface
			if ev.Kind == platform.EvidenceKindSocket {
				fields["process_attribution"] = "recent_owner_pid"
			}
			break
		}
	}

	// OS 探针实际可见的字段在进入事件流前按内置规则脱敏：命令行可能包含
	// 令牌或密钥，不能以原文上报。产品策略的检测规则作用于 Hook/Mods 事件；
	// 这里只做凭证兜底过滤，不改变字段存在性（coverage 另行说明）。
	fields = agentruntime.ScrubFieldsWithFor(agentruntime.DefaultDetectorSet(), "os-probe", fields).Fields

	if ev.Kind != platform.EvidenceKindCoverage {
		if osUserID == "" && !hasCoveragePath(coverage, "os_user_id") {
			coverage = append(coverage, coverageField("os_user_id",
				agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN, osUserCoverageReason(ev.Kind)))
		}
		sessionID := ""
		if assoc != nil {
			if matched, matchedProduct, ok, reason := assoc.lookupWithProduct(pid, ev.ObservedAt); ok {
				sessionID = matched
				if product == "" && matchedProduct != "" {
					product = matchedProduct
				}
				coverage = append(coverage, coverageField("session_id",
					agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED, "由 client PID 与时间窗弱关联，不代表该事件由会话工具直接触发"))
			} else {
				coverage = append(coverage, coverageField("session_id",
					agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN, reason))
			}
		}
		// OS 探针看不到具体的工具调用；不得猜测 native_tool_id。
		coverage = append(coverage, coverageField("native_tool_id",
			agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED, "OS 探针不可见工具调用，未关联具体工具"))
		event := &agentv1.RuntimeEvent{
			EventId:            newRecordID(),
			Surface:            "os-probe",
			NativeEventName:    "AxivowOSProbe",
			NormalizedFields:   mustStruct(fields),
			OsUserId:           osUserID,
			FieldCoverage:      coverage,
			AgentProduct:       product,
			ObservedAtUnixNano: ev.ObservedAt.UTC().UnixNano(),
		}
		if sessionID != "" {
			// OS 证据不是产品原生会话标识，按 synthetic 标注来源。
			event.SessionId = sessionID
			event.SessionIdSource = "synthetic"
		}
		return event
	}

	return &agentv1.RuntimeEvent{
		EventId:            newRecordID(),
		Surface:            "os-probe",
		NativeEventName:    "AxivowOSProbe",
		NormalizedFields:   mustStruct(fields),
		FieldCoverage:      coverage,
		ObservedAtUnixNano: ev.ObservedAt.UTC().UnixNano(),
	}
}

func mustStruct(fields map[string]any) *structpb.Struct {
	st, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return st
}

func osUserCoverageReason(kind string) string {
	switch kind {
	case platform.EvidenceKindProcess:
		return "进程所有者 UID/SID 不可读（受保护进程或权限不足）"
	case platform.EvidenceKindSocket:
		return "网络表或 lsof 未提供 socket 所有者 UID/SID"
	default:
		return "该观察机制不报告触发进程，无法确定 OS 用户"
	}
}

func coverageField(path string, state agentv1.FieldCoverageState, reason string) *agentv1.FieldCoverage {
	return &agentv1.FieldCoverage{FieldPath: path, State: state, Reason: reason}
}

func hasCoveragePath(items []*agentv1.FieldCoverage, path string) bool {
	for _, item := range items {
		if item.FieldPath == path {
			return true
		}
	}
	return false
}

func platformCoverage(items []platform.FieldCoverage) []*agentv1.FieldCoverage {
	out := make([]*agentv1.FieldCoverage, 0, len(items))
	for _, item := range items {
		state := agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN
		switch item.State {
		case platform.CoverageObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED
		case platform.CoverageNotObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED
		case platform.CoverageNotCollected:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED
		}
		out = append(out, coverageField(item.Path, state, item.Reason))
	}
	return out
}
