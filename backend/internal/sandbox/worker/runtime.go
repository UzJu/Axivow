package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// VerifyRuntime validates one configured runtime. A failed check only removes
// that capability; the caller decides whether any runtime remains.
func VerifyRuntime(ctx context.Context, docker, name, selfTestImage string) (protocol.RuntimeInfo, error) {
	if name != "runc" && name != "kata" {
		return protocol.RuntimeInfo{}, fmt.Errorf("不支持的 runtime %q", name)
	}
	info := protocol.RuntimeInfo{Name: name}
	if out, err := dockerOutput(ctx, docker, "version", "--format", "{{.Server.Version}}"); err == nil {
		info.DockerVersion = strings.TrimSpace(string(out))
	} else {
		return protocol.RuntimeInfo{}, fmt.Errorf("docker 不可用: %w", err)
	}
	out, err := dockerOutput(ctx, docker, "info", "--format", "{{json .Runtimes}}")
	if err != nil {
		return protocol.RuntimeInfo{}, fmt.Errorf("读取 docker runtimes 失败: %w", err)
	}
	runtimes := map[string]json.RawMessage{}
	if err := json.Unmarshal(out, &runtimes); err != nil {
		return protocol.RuntimeInfo{}, fmt.Errorf("解析 docker runtimes: %w", err)
	}
	if _, ok := runtimes[name]; !ok {
		return protocol.RuntimeInfo{}, fmt.Errorf("docker 未注册 runtime %q", name)
	}
	info.Seccomp = "docker-default"
	if name == "runc" {
		return info, nil
	}
	if _, err := os.Stat("/dev/kvm"); err != nil {
		return protocol.RuntimeInfo{}, fmt.Errorf("kata 需要 /dev/kvm: %w", err)
	}
	info.KVM = true
	if selfTestImage == "" {
		return protocol.RuntimeInfo{}, errors.New("kata 自检需要镜像")
	}
	kernel, err := dockerOutput(ctx, docker, "run", "--rm", "--runtime=kata", "--network=none",
		"--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		selfTestImage, "/bin/sh", "-c", "uname -r")
	if err != nil {
		return protocol.RuntimeInfo{}, fmt.Errorf("kata 自检容器失败: %w", err)
	}
	info.GuestKernel = strings.TrimSpace(string(kernel))
	if info.GuestKernel == "" {
		return protocol.RuntimeInfo{}, errors.New("kata 自检未返回 Guest Kernel")
	}
	return info, nil
}

func dockerOutput(ctx context.Context, docker string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	return cmd.Output()
}
