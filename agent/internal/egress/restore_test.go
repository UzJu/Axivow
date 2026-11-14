package egress

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreMachineNetworkDeletesTableAndHostsBlock(t *testing.T) {
	dir := t.TempDir()
	exec := &fakeExecutor{}
	hosts := filepath.Join(dir, "hosts")
	content := "127.0.0.1 localhost\n" + hostsBeginMarker + "\n0.0.0.0 blocked.example\n" + hostsEndMarker + "\n"
	if err := os.WriteFile(hosts, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	err := RestoreMachineNetwork(context.Background(), RestoreOptions{
		StateDir:  dir,
		HostsPath: hosts,
		Executor:  exec,
	})
	if err != nil {
		t.Fatalf("RestoreMachineNetwork: %v", err)
	}
	if exec.deletes != 1 {
		t.Fatalf("恢复网络必须删除 Axivow 表一次，实际 %d", exec.deletes)
	}
	data, err := os.ReadFile(hosts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "blocked.example") || strings.Contains(string(data), hostsBeginMarker) {
		t.Fatalf("hosts 区间未恢复:\n%s", data)
	}
	if !strings.Contains(string(data), "127.0.0.1 localhost") {
		t.Fatalf("区间外内容被破坏:\n%s", data)
	}
}

func TestRestoreMachineNetworkEmptyStateDirIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	exec := &fakeExecutor{}
	if err := RestoreMachineNetwork(context.Background(), RestoreOptions{
		StateDir:  dir,
		HostsPath: filepath.Join(dir, "missing-hosts"),
		Executor:  exec,
	}); err != nil {
		t.Fatalf("空状态恢复不应报错: %v", err)
	}
	if exec.deletes != 1 {
		t.Fatalf("RevertAll 应删除一次表，实际 %d", exec.deletes)
	}
}
