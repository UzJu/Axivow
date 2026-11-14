package egress

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevertHostsAtOnlyRemovesMarkerBlock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	content := strings.Join([]string{
		"127.0.0.1 localhost",
		"10.0.0.1 internal.example",
		"",
		hostsBeginMarker,
		"0.0.0.0 blocked.example",
		":: blocked.example",
		hostsEndMarker,
		"# user comment after block",
		"192.168.1.10 nas.local",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := RevertHostsAt(context.Background(), path)
	if err != nil {
		t.Fatalf("RevertHostsAt: %v", err)
	}
	if result.State != StateReverted {
		t.Fatalf("state = %q", result.State)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, keep := range []string{"127.0.0.1 localhost", "10.0.0.1 internal.example", "# user comment after block", "192.168.1.10 nas.local"} {
		if !strings.Contains(got, keep) {
			t.Errorf("区间外内容被删除：缺少 %q\n%s", keep, got)
		}
	}
	for _, gone := range []string{hostsBeginMarker, hostsEndMarker, "blocked.example"} {
		if strings.Contains(got, gone) {
			t.Errorf("区间内容未清理：仍含 %q\n%s", gone, got)
		}
	}
}

func TestRevertHostsAtMissingFileIsOff(t *testing.T) {
	result, err := RevertHostsAt(context.Background(), filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("缺失 hosts 不应报错: %v", err)
	}
	if result.State != StateOff {
		t.Fatalf("state = %q，期望 off", result.State)
	}
}
