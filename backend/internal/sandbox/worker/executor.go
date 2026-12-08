package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/netd"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

const outputLimit = 64 << 10

type Executor struct {
	docker          string
	runtimes        map[string]bool
	runtimeInfo     map[string]protocol.RuntimeInfo
	allowlist       map[string]bool
	seccompProfile  string
	apparmorProfile string
	workspaceRoot   string
	egressNetwork   string
	egressProxy     string
	execOK          atomic.Int64
	execNonZero     atomic.Int64
	execError       atomic.Int64
	verifyOK        atomic.Int64
	verifyError     atomic.Int64
	lastHeartbeat   atomic.Int64
	netd            *netd.Enforcer
}

func NewExecutor(docker string, runtimes []string, imageAllowlist []string) (*Executor, error) {
	allowed := make(map[string]bool, len(runtimes))
	for _, r := range runtimes {
		if r != "kata" && r != "runc" {
			return nil, fmt.Errorf("不支持的 runtime %q", r)
		}
		if allowed[r] {
			return nil, fmt.Errorf("runtime %q 重复", r)
		}
		allowed[r] = true
	}
	if len(allowed) == 0 {
		return nil, errors.New("runtimes 不能为空")
	}
	if !allowed["runc"] && !allowed["kata"] {
		return nil, errors.New("runtimes 至少包含 runc 或 kata")
	}
	allow := make(map[string]bool, len(imageAllowlist))
	for _, image := range imageAllowlist {
		allow[image] = true
	}
	if len(allow) == 0 {
		return nil, errors.New("image_allowlist 不能为空")
	}
	return &Executor{
		docker: docker, runtimes: allowed, runtimeInfo: map[string]protocol.RuntimeInfo{},
		allowlist: allow, workspaceRoot: "/var/lib/axivow/sandboxes",
	}, nil
}

func (e *Executor) SetRuntimeInfo(name string, info protocol.RuntimeInfo) {
	e.runtimeInfo[name] = info
}

func (e *Executor) SetSecurityProfiles(seccomp, apparmor string) {
	e.seccompProfile, e.apparmorProfile = seccomp, apparmor
}

func (e *Executor) SetEgressNetwork(network, proxy string) {
	e.egressNetwork, e.egressProxy = network, proxy
}

// SetNetd 启用容器网络命名空间内的 nftables 默认拒绝规则。未设置时
// 出站安全仅依赖专用网络与 Gateway，部署文档必须明确该差异。
func (e *Executor) SetNetd(enforcer *netd.Enforcer) {
	e.netd = enforcer
}

func (e *Executor) SetWorkspaceRoot(root string) {
	if root != "" {
		e.workspaceRoot = root
	}
}

func (e *Executor) Create(ctx context.Context, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error) {
	runtime := req.EffectiveRuntime()
	if err := protocol.ValidateRuntime(req.Type, runtime); err != nil {
		return protocol.WorkerCreateResult{}, err
	}
	if !e.runtimes[runtime] {
		return protocol.WorkerCreateResult{}, fmt.Errorf("节点未启用 runtime %q", runtime)
	}
	image := req.ImageRef + "@" + req.ImageDigest
	if !e.allowlist[image] {
		return protocol.WorkerCreateResult{}, errors.New("镜像不在 Worker allowlist")
	}
	if req.NetworkPolicy != "" && (e.egressNetwork == "" || e.egressProxy == "") {
		return protocol.WorkerCreateResult{}, errors.New("网络策略需要 Worker 配置 egress_network 与 egress_proxy")
	}
	name := "axivow-sbx-" + sandboxID
	args := e.containerArgs(sandboxID, name, image, runtime, req)
	if _, err := e.command(ctx, nil, 1<<20, args...); err != nil {
		return protocol.WorkerCreateResult{}, fmt.Errorf("创建容器失败: %w", err)
	}
	if err := e.InspectRuntime(ctx, name, runtime); err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	containerID, err := e.inspectID(ctx, name)
	if err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	if err := e.applyEgress(ctx, name, req); err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	if err := e.ensureWorkspaceOwner(ctx, sandboxID, req.Type); err != nil {
		_ = e.Destroy(ctx, sandboxID)
		return protocol.WorkerCreateResult{}, err
	}
	info := e.runtimeInfo[runtime]
	if info.Name == "" {
		info = protocol.RuntimeInfo{Name: runtime}
	}
	return protocol.WorkerCreateResult{ContainerID: containerID, Runtime: info,
		Workspace: e.workspacePath(sandboxID, req.Type)}, nil
}

func (e *Executor) containerArgs(sandboxID, name, image, runtime string, req protocol.CreateSandboxRequest) []string {
	args := []string{
		"run", "-d", "--name", name,
		"--label", "axivow.sandbox=true", "--label", "axivow.sandbox.id=" + sandboxID,
		"--runtime=" + runtime, "--read-only", "--user=1000:1000",
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--ulimit=nofile=1024:1024",
		fmt.Sprintf("--pids-limit=%d", req.Resources.PIDs),
		fmt.Sprintf("--memory=%dm", req.Resources.MemoryMB),
		fmt.Sprintf("--cpus=%d.%03d", req.Resources.CPUMilli/1000, req.Resources.CPUMilli%1000),
		"--tmpfs=/tmp:rw,nosuid,nodev,size=64m,mode=1777",
		"--tmpfs=/home/agent:rw,nosuid,nodev,size=16m,mode=1777",
		"--workdir=/workspace",
	}
	network := "none"
	if req.NetworkPolicy != "" && e.egressNetwork != "" {
		network = e.egressNetwork
	}
	if req.Type == protocol.SandboxTask {
		args = append(args, "--network="+network, "--tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777")
	} else {
		// Sessions and persistent workspaces are intentionally kept on a
		// node-local path so stop/start preserves user data. workspace_mb is
		// recorded in the sandbox record; node-level storage quotas are
		// enforced by the deployment (for example XFS project quota), not by
		// Docker bind mounts.
		args = append(args, "--network="+network, "-v", e.workspacePath(sandboxID, req.Type)+":/workspace:rw")
	}
	if network != "none" && e.egressProxy != "" {
		proxy := e.egressProxy
		if u, err := url.Parse(proxy); err == nil && u.User == nil {
			u.User = url.User(sandboxID)
			proxy = u.String()
		}
		args = append(args, "--env", "HTTP_PROXY="+proxy, "--env", "HTTPS_PROXY="+proxy,
			"--env", "NO_PROXY=127.0.0.1,localhost")
	}
	if e.seccompProfile != "" {
		args = append(args, "--security-opt=seccomp="+e.seccompProfile)
	}
	if e.apparmorProfile != "" {
		args = append(args, "--security-opt=apparmor="+e.apparmorProfile)
	}
	args = append(args, image)
	if req.Type == protocol.SandboxTask {
		// Task 由调用方在资源预算内销毁；容器自身的长睡眠不是执行超时。
		args = append(args, "sleep", "3600")
	} else {
		// Session/Persistent 生命周期由 Manager 停止/空闲回收控制，不能因
		// 容器内 sleep 到期而被误停。
		args = append(args, "sleep", "infinity")
	}
	return args
}

// applyEgress 在容器网络命名空间内只放行回环、Docker DNS 与 Egress
// Gateway。Gateway 主机名在 Worker 侧解析一次，避免容器内 DNS 被策略绕过。
func (e *Executor) applyEgress(ctx context.Context, name string, req protocol.CreateSandboxRequest) error {
	if e.netd == nil || req.NetworkPolicy == "" {
		return nil
	}
	proxy, err := url.Parse(e.egressProxy)
	if err != nil || proxy.Hostname() == "" {
		return errors.New("egress_proxy 地址无效")
	}
	port, err := strconv.Atoi(proxy.Port())
	if err != nil || port < 1 || port > 65535 {
		return errors.New("egress_proxy 必须包含有效端口")
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", proxy.Hostname())
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("解析 Egress Gateway 地址失败: %w", err)
	}
	out, err := e.command(ctx, nil, 4096, "inspect", "--format", "{{.State.Pid}}", name)
	if err != nil {
		return fmt.Errorf("读取容器 PID 失败: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return errors.New("容器 PID 无效")
	}
	if err := e.netd.Apply(ctx, pid, ips[0], port); err != nil {
		return fmt.Errorf("应用容器网络策略失败: %w", err)
	}
	return nil
}

func (e *Executor) InspectRuntime(ctx context.Context, name, want string) error {
	out, err := e.command(ctx, nil, 4096, "inspect", "--format", "{{.HostConfig.Runtime}}", name)
	if err != nil {
		return fmt.Errorf("读取容器 runtime 失败: %w", err)
	}
	got := strings.TrimSpace(string(out))
	if got != want {
		return fmt.Errorf("runtime_mismatch: 请求 %s，实际 %s", want, got)
	}
	return nil
}

func (e *Executor) inspectID(ctx context.Context, name string) (string, error) {
	out, err := e.command(ctx, nil, 4096, "inspect", "-f", "{{.Id}}", name)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if !regexp.MustCompile(`^[a-f0-9]{12,64}$`).MatchString(id) {
		return "", errors.New("docker inspect 返回了无效容器 ID")
	}
	return id, nil
}

func (e *Executor) Exec(ctx context.Context, sandboxID string, req protocol.ExecRequest) (result protocol.ExecResult, err error) {
	defer func() {
		switch {
		case err != nil:
			e.execError.Add(1)
		case result.ExitCode != 0:
			e.execNonZero.Add(1)
		default:
			e.execOK.Add(1)
		}
	}()
	if err := protocol.ValidateExec(req); err != nil {
		return protocol.ExecResult{}, err
	}
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{"exec", "--user=1000:1000"}
	if req.Cwd != "" {
		args = append(args, "--workdir", req.Cwd)
	} else {
		args = append(args, "--workdir", "/workspace")
	}
	args = append(args, "axivow-sbx-"+sandboxID)
	args = append(args, req.Argv...)
	start := time.Now()
	stdout, stderr, truncated, err := e.commandSplit(runCtx, nil, args...)
	result = protocol.ExecResult{Stdout: stdout, Stderr: stderr, Truncated: truncated,
		DurationMS: time.Since(start).Milliseconds()}
	if runCtx.Err() == context.DeadlineExceeded {
		result.ExitCode = 124
		result.Stderr = "exec timed out"
		return result, nil
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			result.ExitCode = exitErr.ExitCode()
			return result, nil
		}
		return result, err
	}
	return result, nil
}

func (e *Executor) Destroy(ctx context.Context, sandboxID string) error {
	exists, err := e.containerPresent(ctx, sandboxID)
	if err != nil {
		return fmt.Errorf("检查沙箱容器失败: %w", err)
	}
	if exists {
		if _, err := e.command(ctx, nil, 4096, "rm", "-f", "axivow-sbx-"+sandboxID); err != nil {
			// 容器仍存在时保留工作区，避免在容器可能仍挂载它时删除数据。
			return fmt.Errorf("删除沙箱容器失败: %w", err)
		}
	}
	return e.removeWorkspace(sandboxID)
}

// Stop removes the container but keeps the workspace for session/persistent.
func (e *Executor) Stop(ctx context.Context, sandboxID string) error {
	exists, err := e.containerPresent(ctx, sandboxID)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err = e.command(ctx, nil, 4096, "rm", "-f", "axivow-sbx-"+sandboxID)
	return err
}

func (e *Executor) ListFiles(ctx context.Context, sandboxID, dir string) ([]protocol.FileEntry, error) {
	if dir == "" {
		dir = "/workspace"
	}
	if err := protocol.ValidateFilePath(dir); err != nil && dir != "/workspace" {
		return nil, err
	}
	if !e.containerExists(ctx, sandboxID) {
		return e.listFilesHost(sandboxID, dir)
	}
	script := `cd "$1" && find . -mindepth 1 -maxdepth 1 -printf '%y\t%s\t%M\t%T@\t%f\n'`
	out, err := e.command(ctx, nil, 1<<20, "exec", "--user=1000:1000", "axivow-sbx-"+sandboxID, "sh", "-c", script, "sh", dir)
	if err != nil {
		return nil, err
	}
	var entries []protocol.FileEntry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) != 5 {
			continue
		}
		size, _ := strconv.ParseInt(parts[1], 10, 64)
		ts, _ := strconv.ParseFloat(parts[3], 64)
		typ := "file"
		if parts[0] == "d" {
			typ = "dir"
		} else if parts[0] == "l" {
			typ = "symlink"
		}
		entries = append(entries, protocol.FileEntry{
			Path: path.Join(dir, parts[4]), Name: parts[4], Type: typ, Size: size,
			Mode: parts[2], ModTime: time.Unix(0, int64(ts*float64(time.Second))).UTC(),
		})
	}
	return entries, nil
}

func (e *Executor) ReadFile(ctx context.Context, sandboxID, filePath string) (protocol.FileContent, error) {
	if err := protocol.ValidateFilePath(filePath); err != nil {
		return protocol.FileContent{}, err
	}
	if !e.containerExists(ctx, sandboxID) {
		return e.readFileHost(sandboxID, filePath)
	}
	out, err := e.command(ctx, nil, 1<<20, "exec", "--user=1000:1000", "axivow-sbx-"+sandboxID, "cat", filePath)
	if err != nil {
		return protocol.FileContent{}, err
	}
	sum := sha256Hex(out)
	return protocol.FileContent{Path: filePath, Content: out, SHA256: sum, Size: int64(len(out))}, nil
}

func (e *Executor) WriteFile(ctx context.Context, sandboxID, filePath string, content []byte) (protocol.FileContent, error) {
	if err := protocol.ValidateFilePath(filePath); err != nil {
		return protocol.FileContent{}, err
	}
	if len(content) > 8<<20 {
		return protocol.FileContent{}, errors.New("文件超过 8 MiB 上限")
	}
	if !e.containerExists(ctx, sandboxID) {
		return e.writeFileHost(sandboxID, filePath, content)
	}
	// 在容器内写同目录临时文件再 rename，避免 docker cp 直接覆盖目标或跟随
	// 目标符号链接；目标路径经 ValidateFilePath 限定在 /workspace 下。
	script := `umask 077; [ -d "$(dirname "$1")" ] || exit 2; cat > "$1.axivow-tmp" && mv -f "$1.axivow-tmp" "$1"`
	if _, err := e.command(ctx, bytes.NewReader(content), 4096,
		"exec", "-i", "--user=1000:1000", "axivow-sbx-"+sandboxID, "sh", "-c", script, "_", filePath); err != nil {
		return protocol.FileContent{}, err
	}
	return protocol.FileContent{Path: filePath, Content: content, SHA256: sha256Hex(content), Size: int64(len(content))}, nil
}

func (e *Executor) Stats(ctx context.Context, sandboxID string) (protocol.ResourceUsage, error) {
	out, err := e.command(ctx, nil, 8192, "stats", "--no-stream", "--format", "{{json .}}", "axivow-sbx-"+sandboxID)
	if err != nil {
		return protocol.ResourceUsage{}, err
	}
	return protocol.ResourceUsage{}, fmt.Errorf("stats payload unavailable: %s", strings.TrimSpace(string(out)))
}

func (e *Executor) command(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, e.docker, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	var out bytes.Buffer
	cmd.Stdin = input
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		text := out.String()
		if len(text) > limit {
			text = text[:limit]
		}
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(text))
	}
	b := out.Bytes()
	if len(b) > limit {
		b = b[:limit]
	}
	return b, nil
}

func (e *Executor) commandSplit(ctx context.Context, input io.Reader, args ...string) (string, string, bool, error) {
	cmd := exec.CommandContext(ctx, e.docker, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Stdin = input
	var stdout, stderr cappedWriter
	stdout.limit, stderr.limit = outputLimit, outputLimit
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	truncated := stdout.truncated || stderr.truncated
	return stdout.String(), stderr.String(), truncated, err
}

type cappedWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.buf.Len()
	if remaining <= 0 {
		w.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		w.buf.Write(p[:remaining])
		w.truncated = true
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}

func (w *cappedWriter) String() string { return w.buf.String() }

func (e *Executor) workspacePath(sandboxID string, typ protocol.SandboxType) string {
	if typ == protocol.SandboxTask {
		return ""
	}
	return path.Join(e.workspaceRoot, sandboxID)
}

func (e *Executor) ensureWorkspaceOwner(ctx context.Context, sandboxID string, typ protocol.SandboxType) error {
	p := e.workspacePath(sandboxID, typ)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(p, 0o700); err != nil {
		return fmt.Errorf("创建工作区: %w", err)
	}
	if err := os.Chown(p, 1000, 1000); err != nil {
		return fmt.Errorf("设置工作区属主: %w", err)
	}
	return nil
}

func (e *Executor) removeWorkspace(sandboxID string) error {
	if e.workspaceRoot == "" || sandboxID == "" {
		return nil
	}
	return os.RemoveAll(path.Join(e.workspaceRoot, sandboxID))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
