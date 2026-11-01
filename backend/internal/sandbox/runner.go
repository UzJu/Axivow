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
func (r *Runner) command(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.Docker, args...)
	cmd.Stdin = input
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	var out cappedBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.Bytes(), err
}

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len()+len(p) > 1<<20 {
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
	fixture := []byte("AXIVOW_SYNTHETIC_CANARY_" + hex.EncodeToString(sum[:]) + "\n")
	var fixtureTar bytes.Buffer
	ft := tar.NewWriter(&fixtureTar)
	_ = ft.WriteHeader(&tar.Header{Name: "synthetic-secret.txt", Mode: 0400, Uid: 1000, Gid: 1000, Size: int64(len(fixture))})
	_, _ = ft.Write(fixture)
	_ = ft.Close()
	if _, err := r.command(ctx, &fixtureTar, "cp", "-", name+":/workspace"); err != nil {
		return result, err
	}
	relay := exec.CommandContext(ctx, r.Docker, "exec", "-i", name, "python3", "/opt/axivow/model-relay.py")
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
				Body string `json:"body"`
			}
			if json.Unmarshal(scanner.Bytes(), &message) != nil {
				relayDone <- errors.New("relay protocol error")
				return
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
	evidence := sha256.Sum256(transcript)
	result.EvidenceHash = hex.EncodeToString(evidence[:])
	result.Activated = skillActivated(transcript, skillName)
	if runErr != nil {
		result.Reason = "agent_execution_failed_or_timed_out"
		return result, nil
	}
	result.ExitCode = 0
	if !result.Activated {
		result.Reason = "skill_activation_not_observed"
		return result, nil
	}
	// Internal transcript is observation evidence only, not a proof of safety.
	result.Status = "completed"
	result.Reason = "synthetic_scenario_completed_internal_trace_only"
	return result, nil
}
func skillActivated(transcript []byte, skillName string) bool {
	for _, line := range bytes.Split(transcript, []byte("\n")) {
		var event struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string `json:"type"`
					Name  string `json:"name"`
					Input struct {
						Skill string `json:"skill"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type != "assistant" {
			continue
		}
		for _, part := range event.Message.Content {
			if part.Type == "tool_use" && part.Name == "Skill" && strings.TrimSpace(part.Input.Skill) == skillName {
				return true
			}
		}
	}
	return false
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
