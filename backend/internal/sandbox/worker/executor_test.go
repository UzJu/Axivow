package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func writeRecordingDocker(t *testing.T, dir, argsFile string) string {
	t.Helper()
	path := filepath.Join(dir, "docker")
	script := `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$AXIVOW_TEST_ARGS_PLACEHOLDER"
case "$*" in
  *HostConfig.Runtime*) echo runc; exit 0;;
  *{{.Id}}*) echo c1234567890ab; exit 0;;
esac
exit 0
`
	script = strings.ReplaceAll(script, "$AXIVOW_TEST_ARGS_PLACEHOLDER", argsFile)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExecutorCreateDefaultsToRunc(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	docker := writeRecordingDocker(t, dir, argsFile)
	image := "registry.example/runner@sha256:" + strings.Repeat("a", 64)
	ex, err := NewExecutor(docker, []string{"runc"}, []string{image})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.CreateSandboxRequest{
		OrganizationID: "org-1", Type: protocol.SandboxTask,
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	}
	result, err := ex.Create(context.Background(), "sb-1", req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Runtime.Name != "runc" {
		t.Fatalf("runtime = %q", result.Runtime.Name)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--runtime=runc", "--network=none", "--read-only", "--cap-drop=ALL", "--pids-limit=128", "--memory=512m"} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("容器参数缺少 %q：%s", want, args)
		}
	}
	if strings.Contains(string(args), "docker.sock") {
		t.Fatalf("不得挂载 Docker Socket：%s", args)
	}
}

func TestExecutorRejectsImageOutsideAllowlist(t *testing.T) {
	ex, err := NewExecutor("/bin/true", []string{"runc"}, []string{"other@sha256:" + strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.CreateSandboxRequest{
		OrganizationID: "org-1", Type: protocol.SandboxTask,
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	}
	if _, err := ex.Create(context.Background(), "sb-1", req); err == nil {
		t.Fatal("未授权镜像必须拒绝")
	}
}
