package openclaw

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIntegrationStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "openclaw-integration.json")
	if err := WriteIntegrationState(path, "/home/spike"); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state 权限 = %o", info.Mode().Perm())
	}
	if err := RemoveIntegrationState(path); err != nil {
		t.Fatalf("RemoveIntegrationState: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("卸载后 state 应不存在，err=%v", err)
	}
	if err := RemoveIntegrationState(path); err != nil {
		t.Fatalf("重复卸载应幂等: %v", err)
	}
}
