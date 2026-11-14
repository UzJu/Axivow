//go:build darwin

package egress

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type setupCall struct {
	args []string
}

func withNetworkSetup(t *testing.T, fn func(args ...string) (string, error)) {
	t.Helper()
	previous := runNetworkSetup
	runNetworkSetup = fn
	t.Cleanup(func() { runNetworkSetup = previous })
}

// TestDarwinDNSBackupWrittenBeforeChangeAndRolledBack：第二个服务失败时，
// 第一个服务必须恢复到原值，且不留下状态文件。
func TestDarwinDNSBackupWrittenBeforeChangeAndRolledBack(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "dns-state.json")
	var calls []setupCall
	withNetworkSetup(t, func(args ...string) (string, error) {
		calls = append(calls, setupCall{args: args})
		switch args[0] {
		case "-listallnetworkservices":
			return "Wi-Fi\nEthernet\n", nil
		case "-getdnsservers":
			if args[1] == "Wi-Fi" {
				return "9.9.9.9\n", nil
			}
			return "1.1.1.1\n", nil
		case "-setdnsservers":
			if args[1] == "Ethernet" {
				return "", errors.New("boom")
			}
			return "", nil
		}
		return "", nil
	})
	err := SetSystemDNS("127.0.0.1:53", state)
	if err == nil {
		t.Fatal("第二个服务失败必须返回错误")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("回滚成功后状态文件应删除: %v", err)
	}
	var wifiRollback bool
	for _, call := range calls {
		if call.args[0] == "-setdnsservers" && call.args[1] == "Wi-Fi" && len(call.args) == 3 && call.args[2] == "9.9.9.9" {
			wifiRollback = true
		}
	}
	if !wifiRollback {
		t.Fatalf("Wi-Fi 未回滚到原 DNS，调用: %+v", calls)
	}
}

// TestDarwinProxyOnlyTouchesHTTPSAndRollsBack：只设置 HTTPS 代理；失败时
// 回滚已改服务，不修改 HTTP 代理。
func TestDarwinProxyOnlyTouchesHTTPSAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "proxy-state.json")
	var calls []setupCall
	withNetworkSetup(t, func(args ...string) (string, error) {
		calls = append(calls, setupCall{args: args})
		switch args[0] {
		case "-listallnetworkservices":
			return "Wi-Fi\nEthernet\n", nil
		case "-getwebproxy", "-getsecurewebproxy":
			return "Enabled: No\nServer: \nPort: 0\n", nil
		case "-setsecurewebproxy":
			if args[1] == "Ethernet" {
				return "", errors.New("boom")
			}
			return "", nil
		}
		return "", nil
	})
	if err := SetSystemProxy("127.0.0.1:8443", state); err == nil {
		t.Fatal("第二个服务失败必须返回错误")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("回滚成功后状态文件应删除: %v", err)
	}
	for _, call := range calls {
		if call.args[0] == "-setwebproxy" {
			t.Fatalf("不应设置 HTTP 代理（本地代理只支持 CONNECT）: %+v", call.args)
		}
	}
	var rollback bool
	for _, call := range calls {
		if call.args[0] == "-setsecurewebproxystate" && call.args[1] == "Wi-Fi" && call.args[2] == "off" {
			rollback = true
		}
	}
	if !rollback {
		t.Fatalf("Wi-Fi HTTPS 代理未回滚关闭，调用: %+v", calls)
	}
}

func TestDarwinDNSRestoreKeepsStateOnFailure(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "dns-state.json")
	if err := os.WriteFile(state, []byte(`{"Wi-Fi":["9.9.9.9"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	withNetworkSetup(t, func(args ...string) (string, error) {
		if strings.HasPrefix(args[0], "-setdnsservers") {
			return "", errors.New("boom")
		}
		return "", nil
	})
	if err := RestoreSystemDNS(state); err == nil {
		t.Fatal("恢复失败必须返回错误")
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("恢复失败不得删除状态文件: %v", err)
	}
}
