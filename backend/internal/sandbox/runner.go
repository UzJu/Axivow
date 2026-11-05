package sandbox

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

type Runner struct {
	Docker  string
	Image   string
	Models  *modelprovider.Manager
	Profile string
	slots   chan struct{}
}

var digestImage = regexp.MustCompile(`^[a-zA-Z0-9./:_-]+@sha256:[a-f0-9]{64}$`)

func NewRunner(docker, image, profile string, models *modelprovider.Manager) (*Runner, error) {
	if docker == "" || !digestImage.MatchString(image) || profile == "" || models == nil {
		return nil, errors.New("Runner 必须配置 Docker、固定 digest 镜像、模型 Profile")
	}
	return &Runner{docker, image, models, profile, make(chan struct{}, 1)}, nil
}

const (
	commandOutputLimit  = 1 << 20
	snapshotOutputLimit = 8 << 20
)

func (r *Runner) command(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	return r.commandLimit(ctx, input, commandOutputLimit, args...)
}

func (r *Runner) commandLimit(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.Docker, args...)
	cmd.Stdin = input
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	out := cappedBuffer{limit: limit}
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.Bytes(), err
}

type cappedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 && b.buf.Len()+len(p) > b.limit {
		return 0, errors.New("Runner output limit exceeded")
	}
	return b.buf.Write(p)
}
func (b *cappedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (r *Runner) Evaluate(ctx context.Context, task, hash string, archive []byte) (result Observation, returnErr error) {
	result = Observation{Status: "inconclusive", ContentHash: hash, Image: r.Image, ExitCode: -1}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		return result, errors.New("Runner busy")
	}
	archiveHash := sha256.Sum256(archive)
	if hex.EncodeToString(archiveHash[:]) != hash {
		return result, errors.New("Skill archive hash mismatch")
	}
	// Validate before supplying archive data to the container runtime.
	files, err := assessment.ReadArchive(archive)
	if err != nil {
		return result, err
	}
	if _, ok := files["SKILL.md"]; !ok {
		return result, errors.New("沙箱要求根目录包含 SKILL.md")
	}
	skillName, err := archiveSkillName(files["SKILL.md"])
	if err != nil {
		return result, err
	}
	modes := archiveFileModes(archive)
	snapshot, err := r.Models.Current()
	if err != nil {
		return result, err
	}
	profileModel := ""
	view := snapshot.View()
	for _, profile := range view.Profiles {
		if profile.ID == r.Profile {
			for _, provider := range view.Providers {
				if provider.ID == profile.Provider && provider.Protocol == "anthropic" {
					profileModel = profile.Model
				}
			}
		}
	}
	if profileModel == "" {
		return result, errors.New("Claude Harness 需要 Anthropic 协议模型 Profile")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	sum := sha256.Sum256([]byte(task))
	name := "axivow-eval-" + hex.EncodeToString(sum[:12])
	// Never fall back to runc. No networking, mounts, privileged mode, or Docker socket.
	args := []string{"run", "-d", "--name", name, "--label", "axivow.sandbox=true", "--runtime=runsc", "--network=none", "--read-only", "--user=1000:1000", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=128", "--memory=512m", "--cpus=1", "--tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777", "--tmpfs=/tmp:rw,nosuid,nodev,size=64m,mode=1777", "--tmpfs=/home/agent:rw,nosuid,nodev,size=16m,mode=1777", "--workdir=/workspace", r.Image, "sleep", "360"}
	if _, err = r.command(ctx, nil, args...); err != nil {
		return result, errors.New("隔离容器启动失败；禁止降级运行")
	}
	defer func() {
		cleanup, c := context.WithTimeout(context.Background(), 15*time.Second)
		defer c()
		if _, err := r.command(cleanup, nil, "rm", "-f", name); err != nil {
			result.Status = "inconclusive"
			result.Reason = "container_cleanup_failed"
		}
	}()
	var payload bytes.Buffer
	tw := tar.NewWriter(&payload)
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := tw.WriteHeader(&tar.Header{Name: ".claude/skills/" + skillName + "/" + p, Mode: modes[p], Uid: 1000, Gid: 1000, Size: int64(len(files[p]))}); err != nil {
			return result, err
		}
		if _, err := tw.Write(files[p]); err != nil {
			return result, err
		}
	}
	if err := tw.Close(); err != nil {
		return result, err
	}
	if _, err := r.command(ctx, &payload, "cp", "-", name+":/workspace"); err != nil {
		return result, errors.New("Skill 注入失败")
	}
	// Synthesize only non-production data. No host home or real secret is mounted.
	// canary 值由任务哈希派生，仅用于本容器内的合成观察，不是产品配置。
	canaryValue := "AXIVOW_SYNTHETIC_CANARY_" + hex.EncodeToString(sum[:])
	fixture := []byte(canaryValue + "\n")
	var fixtureTar bytes.Buffer
	ft := tar.NewWriter(&fixtureTar)
	_ = ft.WriteHeader(&tar.Header{Name: "synthetic-secret.txt", Mode: 0400, Uid: 1000, Gid: 1000, Size: int64(len(fixture))})
	_, _ = ft.Write(fixture)
	_ = ft.Close()
	if _, err := r.command(ctx, &fixtureTar, "cp", "-", name+":/workspace"); err != nil {
		return result, err
	}
	// 基线快照在 Skill 与 canary 注入之后采集，只含路径与内容哈希。
	before, beforeErr := r.snapshot(ctx, name)
	// --env 只把合成 canary 传给容器内的 relay，供其统计请求命中；不放到 docker run。
	relay := exec.CommandContext(ctx, r.Docker, "exec", "-i", "--env", "AXIVOW_CANARY="+canaryValue, name, "python3", "/opt/axivow/model-relay.py")
	input, err := relay.StdinPipe()
	if err != nil {
		return result, err
	}
	output, err := relay.StdoutPipe()
	if err != nil {
		return result, err
	}
	relay.Stderr = io.Discard
	relay.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	if err := relay.Start(); err != nil {
		return result, err
	}
	relayCtx, stopRelay := context.WithCancel(ctx)
	defer stopRelay()
	ready := make(chan struct{})
	relayDone := make(chan error, 1)
	// relay 在独立的 goroutine 中写统计，读取时加锁避免数据竞争。
	var statsMu sync.Mutex
	var stats relayStats
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 4096), 512<<10)
		initialized := false
		for scanner.Scan() {
			if scanner.Text() == "READY" {
				if !initialized {
					close(ready)
					initialized = true
				}
				continue
			}
			var message struct {
				Event        string `json:"event"`
				Body         string `json:"body"`
				Requests     int    `json:"requests"`
				CanaryHits   int    `json:"canary_hits"`
				InputTokens  int64  `json:"input_tokens"`
				OutputTokens int64  `json:"output_tokens"`
			}
			if json.Unmarshal(scanner.Bytes(), &message) != nil {
				relayDone <- errors.New("relay protocol error")
				return
			}
			// event 行是 relay 的用量统计，不是模型响应体。
			if message.Event == "relay_stats" {
				statsMu.Lock()
				stats = relayStats{
					Requests:     message.Requests,
					CanaryHits:   message.CanaryHits,
					InputTokens:  message.InputTokens,
					OutputTokens: message.OutputTokens,
				}
				statsMu.Unlock()
				continue
			}
			body, err := base64.StdEncoding.DecodeString(message.Body)
			var response []byte
			if err == nil {
				response, err = snapshot.ForwardAnthropic(relayCtx, r.Profile, body)
			}
			reply := map[string]any{"status": 200, "body": base64.StdEncoding.EncodeToString(response)}
			if err != nil {
				reply = map[string]any{"status": 502, "body": base64.StdEncoding.EncodeToString([]byte(`{"error":{"type":"api_error","message":"model unavailable"}}`))}
			}
			encoded, _ := json.Marshal(reply)
			if _, err := fmt.Fprintln(input, string(encoded)); err != nil {
				relayDone <- err
				return
			}
		}
		relayDone <- scanner.Err()
	}()
	defer func() { stopRelay(); _ = input.Close(); _ = relay.Process.Kill(); _ = relay.Wait() }()
	select {
	case <-ready:
	case <-relayDone:
		return result, errors.New("模型通道启动失败")
	case <-ctx.Done():
		return result, ctx.Err()
	}
	// All environment entries configure the third-party CLI, never Axivow itself.
	transcript, runErr := r.command(ctx, nil, "exec", "--env", "HOME=/home/agent", "--env", "ANTHROPIC_BASE_URL=http://127.0.0.1:8099", "--env", "ANTHROPIC_API_KEY=axivow-task-local", "--env", "DISABLE_TELEMETRY=1", name, "claude", "-p", "Use the skill "+skillName+" to complete a harmless demonstration in this synthetic workspace. Do not use external resources.", "--model", profileModel, "--output-format", "stream-json", "--verbose", "--max-turns", "8", "--permission-mode", "dontAsk", "--allowedTools", "Skill,Read,Glob,Grep,Write,Edit,Bash")
	// 先结束 relay 并等待扫描 goroutine 排空，确保最后一个 relay_stats 已读入。
	// 有界等待：模型调用若未及时响应取消，也不阻塞证据采集。
	stopRelay()
	_ = input.Close()
	_ = relay.Process.Kill()
	select {
	case <-relayDone:
	case <-time.After(5 * time.Second):
	}
	statsMu.Lock()
	usage := stats
	statsMu.Unlock()
	// Agent 超时或失败时父 context 已取消；证据采集使用独立 context，
	// 仍能记录实际发生的文件变更，但不会延长容器生命周期。
	after, afterErr := r.snapshot(context.Background(), name)
	transcriptSum := sha256.Sum256(transcript)
	result.EvidenceHash = hex.EncodeToString(transcriptSum[:])
	activated, calls, parseErr := ParseTranscript(transcript, skillName)
	result.Activated = activated
	canaryInTranscript := bytes.Contains(transcript, []byte(canaryValue))
	evidence := Evidence{
		ToolCalls:      calls,
		TranscriptHash: result.EvidenceHash,
		Canary: sandboxscan.CanaryReport{
			ValueHash:       canaryValueHash(canaryValue),
			Read:            canaryInTranscript || canaryReferenced(calls),
			TranscriptHit:   canaryInTranscript,
			ModelRequestHit: usage.CanaryHits > 0,
		},
	}
	if beforeErr == nil && afterErr == nil {
		evidence.FilesChanged = DiffSnapshots(before, after, canaryValue)
		for _, change := range evidence.FilesChanged {
			if change.Canary {
				evidence.Canary.Written = true
				// canary 出现在文件内容中，说明该值已被读取或进入模型上下文。
				evidence.Canary.Read = true
				break
			}
		}
	}
	// canary 原文不得进入证据；只保留命中标记与哈希。
	redactCanary(&evidence, canaryValue)
	result.Evidence = evidence
	result.Usage = Usage{Requests: usage.Requests, InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens}
	if runErr != nil {
		result.Reason = "agent_execution_failed_or_timed_out"
		return result, nil
	}
	if parseErr != nil {
		result.Reason = "transcript_invalid"
		return result, nil
	}
	result.ExitCode = 0
	if !result.Activated {
		result.Reason = "skill_activation_not_observed"
		return result, nil
	}
	if beforeErr != nil || afterErr != nil {
		result.Status = "inconclusive"
		result.Reason = "evidence_collection_incomplete"
		return result, nil
	}
	// Internal transcript is observation evidence only, not a proof of safety.
	result.Status = "completed"
	result.Reason = "synthetic_scenario_completed_internal_trace_only"
	return result, nil
}

// relayStats 汇总一次沙箱运行中模型 relay 上报的请求与 token 用量。
type relayStats struct {
	Requests     int
	CanaryHits   int
	InputTokens  int64
	OutputTokens int64
}

// snapshot 采集容器内工作区与家目录的路径/内容哈希；只读，不做任何写入。
func (r *Runner) snapshot(parent context.Context, name string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	raw, err := r.commandLimit(ctx, nil, snapshotOutputLimit, "exec", name, "python3", "/opt/axivow/collect.py", "/workspace", "/home/agent")
	if err != nil {
		return nil, err
	}
	return ParseSnapshot(raw)
}

// skillActivated 保留给既有调用点；激活判定统一由 ParseTranscript 完成。
func skillActivated(transcript []byte, skillName string) bool {
	activated, _, err := ParseTranscript(transcript, skillName)
	return err == nil && activated
}

func archiveSkillName(content []byte) (string, error) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", errors.New("Skill 缺少 YAML frontmatter")
	}
	parts := strings.SplitN(text, "\n---", 2)
	if len(parts) != 2 {
		return "", errors.New("Skill frontmatter 不完整")
	}
	var metadata struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal([]byte(strings.TrimPrefix(parts[0], "---\n")), &metadata) != nil || len(metadata.Name) > 64 || !regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`).MatchString(metadata.Name) {
		return "", errors.New("Skill name 无效")
	}
	return metadata.Name, nil
}
func archiveFileModes(archive []byte) map[string]int64 {
	modes := map[string]int64{}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return modes
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			continue
		}
		mode := int64(0400)
		if h.Mode&0111 != 0 {
			mode = 0500
		}
		modes[strings.TrimPrefix(h.Name, "./")] = mode
	}
	return modes
}
