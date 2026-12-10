package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type Harness struct {
	Docker      string
	Image       string
	Models      *modelprovider.Manager
	Profile     string
	RuntimeName string
	concurrency int
	slots       chan struct{}
}

func (r *Harness) RunnerStatus(ctx context.Context) protocol.WorkerStatus {
	status := sandbox.UnavailableRunnerStatus()
	status.MaxSandboxes = cap(r.slots)
	status.ActiveSandboxes = len(r.slots)
	dockerVersion, err := r.commandStdout(ctx, "version", "--format", "{{.Server.Version}}")
	status.LastHeartbeat = time.Now().UTC()
	if err == nil {
		status.State = "ready"
		status.Runtime = protocol.RuntimeInfo{Name: r.RuntimeName, DockerVersion: strings.TrimSpace(string(dockerVersion))}
	}
	return status
}

var digestImage = regexp.MustCompile(`^([a-zA-Z0-9./:_-]+@)?sha256:[a-f0-9]{64}$`)

// NewRunner 构造 Runner。concurrency 是同一进程允许并行执行的容器数；
// <=0 使用 DefaultConcurrency，超过 MaxConcurrency 拒绝。调用方还需调用
// ValidateCapacity 在启动时核对节点 CPU/内存。
func NewHarness(docker, image, profile string, models *modelprovider.Manager, concurrency int, runtimeName string) (*Harness, error) {
	if docker == "" || !digestImage.MatchString(image) || models == nil {
		return nil, errors.New("Runner 必须配置 Docker、固定镜像与模型配置")
	}
	if runtimeName != "runc" && runtimeName != "kata" {
		return nil, fmt.Errorf("Harness runtime 必须是 runc 或 kata，实际 %q", runtimeName)
	}
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	if concurrency > MaxConcurrency {
		return nil, fmt.Errorf("Runner concurrency 必须在 1 到 %d 之间，实际 %d", MaxConcurrency, concurrency)
	}
	return &Harness{docker, image, models, profile, runtimeName, concurrency, make(chan struct{}, concurrency)}, nil
}

// ValidateCapacity 用 docker info 读取节点 CPU 与内存，确保 concurrency ×
// (1 CPU / 512MiB) 不超过节点资源。容量读取失败或无法解析时启动失败，不能
// 把未知容量当作可用。
func (r *Harness) ValidateCapacity(ctx context.Context) error {
	out, err := r.commandStdout(ctx, "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if err != nil {
		return fmt.Errorf("Runner 节点容量未知：docker info 失败: %w", err)
	}
	var cpus int
	var memBytes int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &cpus, &memBytes); err != nil || cpus <= 0 || memBytes <= 0 {
		return fmt.Errorf("Runner 节点容量未知：无法解析 docker info 输出 %q", strings.TrimSpace(string(out)))
	}
	if cpus < r.concurrency*perContainerCPUs {
		return fmt.Errorf("Runner 节点 CPU 不足：concurrency=%d 需要 %d CPU，实际 %d",
			r.concurrency, r.concurrency*perContainerCPUs, cpus)
	}
	requiredMem := int64(r.concurrency) * perContainerMemoryMiB << 20
	if memBytes < requiredMem {
		return fmt.Errorf("Runner 节点内存不足：concurrency=%d 需要 %d MiB，实际 %d MiB",
			r.concurrency, r.concurrency*perContainerMemoryMiB, memBytes>>20)
	}
	return nil
}

const (
	commandOutputLimit     = 1 << 20
	snapshotOutputLimit    = 8 << 20
	harnessVersionTimeout  = 5 * time.Second
	maxHarnessVersionBytes = 64
)

func (r *Harness) command(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	return r.commandLimit(ctx, input, commandOutputLimit, args...)
}

// commandStdout 只采集 stdout。健康检查和容量探测依赖 JSON/数值输出，docker
// 的 stderr 警告（如 swap limit 提示）不能混入解析。
func (r *Harness) commandStdout(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.Docker, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	out := cappedBuffer{limit: commandOutputLimit}
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	return out.Bytes(), err
}

func (r *Harness) commandLimit(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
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
