//go:build integration && darwin

package egress

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// TestIntegrationApplyAndRevert is the real-machine check for the egress
// manager. It must run as root on a disposable test VM:
//
//	go test -tags integration -c ./agent/internal/egress
//	sudo ./egress.test -test.run TestIntegrationApplyAndRevert
//
// It temporarily blocks example.com through the hosts file and the platform
// firewall, verifies both layers, then reverts and verifies cleanup.
func TestIntegrationApplyAndRevert(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要 root 才能修改 hosts 与系统防火墙")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	policy := DefaultPolicy()
	policy.Revision = "integration-1"
	policy.Enforcement = Enforcement{
		Config: LayerModeOff, DNS: LayerModeEnforce, IPRules: LayerModeEnforce,
		Proxy: LayerModeOff, FailMode: FailHold,
	}
	policy.Rules = []Rule{{
		ID: "block-example", Action: ActionBlock,
		Hosts: []string{"example.com"}, Ports: []int{443},
	}}
	manager := NewManager(nil)
	if err := manager.Apply(ctx, policy, "block"); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	blocked, err := ReadHostsBlock()
	if err != nil {
		t.Fatalf("ReadHostsBlock: %v", err)
	}
	if !contains(blocked, "example.com") {
		t.Fatalf("hosts block missing example.com: %v", blocked)
	}

	// The resolver must bypass the hosts block it just wrote.
	addrs, err := net.LookupHost("example.com")
	if err != nil {
		t.Fatalf("LookupHost after block: %v", err)
	}
	if !contains(addrs, "0.0.0.0") && !contains(addrs, "::") {
		t.Fatalf("hosts block did not take effect, got %v", addrs)
	}

	status := manager.Status()
	var ipApplied bool
	for _, layer := range status.Layers {
		if layer.Layer == "ip_rules" && (layer.State == StateApplied || layer.State == StatePartial) {
			ipApplied = true
		}
	}
	if ipApplied {
		out, err := exec.CommandContext(ctx, "pfctl", "-a", darwin.DefaultEgressAnchor, "-sr").CombinedOutput()
		if err != nil {
			t.Fatalf("pfctl list: %v: %s", err, out)
		}
		if !strings.Contains(string(out), "block") {
			t.Fatalf("pf anchor has no block rule:\n%s", out)
		}
	} else {
		t.Logf("ip_rules 层未应用（可能未解析到地址），状态: %+v", status.Layers)
	}

	if err := manager.Revert(ctx, "integration_cleanup"); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	after, err := ReadHostsBlock()
	if err != nil {
		t.Fatalf("ReadHostsBlock after revert: %v", err)
	}
	if contains(after, "example.com") {
		t.Fatalf("hosts block not removed: %v", after)
	}
	if out, err := exec.CommandContext(ctx, "pfctl", "-a", darwin.DefaultEgressAnchor, "-sr").CombinedOutput(); err == nil {
		if strings.Contains(string(out), "block") {
			t.Fatalf("pf anchor still has rules:\n%s", out)
		}
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// TestIntegrationWildcardLocalDNS verifies the wildcard path end to end: the
// loopback resolver is started, the system resolver is pointed at it, a random
// subdomain is blackholed, and both are restored on revert.
func TestIntegrationConfigAdmission(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "managed-settings.json")
	state := filepath.Join(dir, "state.json")
	original := `{"permissions":{"deny":["Bash(rm:*)"]},"env":{"KEEP":"1"}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyConfigAdmission(path, state, []string{"api.deepseek.com"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "WebFetch(domain:api.deepseek.com)") ||
		!strings.Contains(string(data), "Bash(rm:*)") {
		t.Fatalf("managed settings not merged:\n%s", data)
	}
	if _, err := RevertConfigAdmission(path, state); err != nil {
		t.Fatalf("revert: %v", err)
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "WebFetch(domain:api.deepseek.com)") ||
		!strings.Contains(string(data), "Bash(rm:*)") {
		t.Fatalf("managed settings not restored:\n%s", data)
	}
}

func TestIntegrationSystemProxy(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要 root 才能改写系统代理")
	}
	proxy := NewLocalProxy("127.0.0.1:0", func(string, int) bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("proxy: %v", err)
	}
	defer proxy.Close()
	state := filepath.Join(t.TempDir(), "proxy-state.json")
	defer func() { _ = RestoreSystemProxy(state) }()
	if err := SetSystemProxy(proxy.Addr(), state); err != nil {
		t.Fatalf("SetSystemProxy: %v", err)
	}
	services, err := networkServices()
	if err != nil || len(services) == 0 {
		t.Fatalf("services: %v", err)
	}
	out, err := exec.Command("networksetup", "-getwebproxy", services[0]).Output()
	if err != nil {
		t.Fatalf("getwebproxy: %v", err)
	}
	if !strings.Contains(string(out), "Server: 127.0.0.1") {
		t.Fatalf("system proxy not set:\n%s", out)
	}
	if err := RestoreSystemProxy(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	out, _ = exec.Command("networksetup", "-getwebproxy", services[0]).Output()
	if strings.Contains(string(out), "Enabled: Yes") {
		t.Fatalf("system proxy still enabled after restore:\n%s", out)
	}
}

func TestIntegrationPAC(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要 root 才能改写系统 PAC")
	}
	dir := t.TempDir()
	pacPath := filepath.Join(dir, "proxy.pac")
	statePath := filepath.Join(dir, "pac-state.json")
	if err := os.WriteFile(pacPath, []byte(BuildPAC("127.0.0.1:8888", []string{"api.deepseek.com"})), 0o644); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = RestoreSystemPAC(statePath) }()
	if err := SetSystemPAC(pacPath, statePath); err != nil {
		t.Fatalf("SetSystemPAC: %v", err)
	}
	services, err := networkServices()
	if err != nil || len(services) == 0 {
		t.Fatalf("services: %v", err)
	}
	out, err := exec.Command("networksetup", "-getautoproxyurl", services[0]).Output()
	if err != nil {
		t.Fatalf("getautoproxyurl: %v", err)
	}
	if !strings.Contains(string(out), "file://"+pacPath) || !strings.Contains(string(out), "Enabled: Yes") {
		t.Fatalf("PAC not enabled:\n%s", out)
	}
	if err := RestoreSystemPAC(statePath); err != nil {
		t.Fatalf("RestoreSystemPAC: %v", err)
	}
	out, _ = exec.Command("networksetup", "-getautoproxyurl", services[0]).Output()
	if strings.Contains(string(out), "Enabled: Yes") {
		t.Fatalf("PAC still enabled after restore:\n%s", out)
	}
}

func TestIntegrationWildcardLocalDNS(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要 root 才能改写系统 DNS")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stateFile := t.TempDir() + "/dns-state.json"
	policy := DefaultPolicy()
	policy.Revision = "integration-wildcard"
	policy.Enforcement = Enforcement{
		Config: LayerModeOff, DNS: LayerModeEnforce, IPRules: LayerModeOff,
		Proxy: LayerModeOff, FailMode: FailHold,
	}
	policy.Rules = []Rule{{
		ID: "block-wildcard", Action: ActionBlock,
		Hosts: []string{"*.relay.example.com"}, Ports: []int{443},
	}}
	manager := NewManager(nil, WithLocalDNS(LocalDNSOptions{
		Enabled:      true,
		Listen:       "127.0.0.1:53",
		SetSystemDNS: true,
		StateFile:    stateFile,
	}))
	defer func() {
		if err := manager.Revert(context.Background(), "test_cleanup"); err != nil {
			t.Logf("cleanup revert: %v", err)
		}
	}()
	if err := manager.Apply(ctx, policy, "block"); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	name := "t" + strconv.FormatInt(time.Now().UnixNano(), 10) + ".relay.example.com"
	var blocked bool
	for i := 0; i < 10; i++ {
		addrs, err := net.LookupHost(name)
		if err == nil && contains(addrs, "0.0.0.0") {
			blocked = true
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !blocked {
		t.Fatalf("系统解析器没有对通配域名返回黑洞地址")
	}

	if err := manager.Revert(ctx, "test_revert"); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("DNS 备份文件未清理: %v", err)
	}
	if addrs, err := net.LookupHost("example.com"); err != nil || len(addrs) == 0 {
		t.Fatalf("恢复后 example.com 无法解析: %v %v", addrs, err)
	}
}
