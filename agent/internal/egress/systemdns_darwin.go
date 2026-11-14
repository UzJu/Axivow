//go:build darwin

package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
)

// runNetworkSetup 可在测试中替换，避免测试改写真实网络设置。
var runNetworkSetup = func(args ...string) (string, error) {
	out, err := exec.Command("networksetup", args...).Output()
	return string(out), err
}

// dnsBackup is the previous DNS servers per network service.
type dnsBackup map[string][]string

// SetSystemDNS points every enabled network service at the loopback resolver.
// 备份先于任何修改写入；中途失败时回滚已改服务并返回错误，绝不留下无法
// 恢复的部分改动。
func SetSystemDNS(listen, statePath string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("本地 DNS 监听地址无效: %w", err)
	}
	if host != "127.0.0.1" {
		return errors.New("只允许把系统 DNS 指向 127.0.0.1")
	}
	if port != "53" {
		return fmt.Errorf("系统 DNS 只能指向 53 端口，当前为 %s", port)
	}
	if statePath == "" {
		return errors.New("set_system_dns 需要 local_dns.state_file")
	}
	services, err := networkServices()
	if err != nil {
		return err
	}
	backup := dnsBackup{}
	for _, service := range services {
		current, err := getDNSServers(service)
		if err != nil {
			continue
		}
		backup[service] = current
	}
	if len(backup) == 0 {
		return errors.New("没有可读取 DNS 配置的网络服务")
	}
	data, err := json.Marshal(backup)
	if err != nil {
		return err
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		return err
	}
	changed := make([]string, 0, len(services))
	for _, service := range services {
		if _, ok := backup[service]; !ok {
			continue
		}
		changed = append(changed, service)
		if err := setDNSServers(service, host); err != nil {
			rollbackDNS(changed, backup)
			_ = os.Remove(statePath)
			return fmt.Errorf("设置网络服务 %q 的 DNS 失败（已回滚已改服务）: %w", service, err)
		}
	}
	return nil
}

func rollbackDNS(services []string, backup dnsBackup) {
	for _, service := range services {
		if servers, ok := backup[service]; ok {
			_ = setDNSServers(service, servers...)
		}
	}
}

// RestoreSystemDNS restores every service recorded in statePath. Restore 失败
// 时保留状态文件，确保下次还能继续恢复。
func RestoreSystemDNS(statePath string) error {
	if statePath == "" {
		return nil
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var backup dnsBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return err
	}
	var errs []error
	for service, servers := range backup {
		if err := setDNSServers(service, servers...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.Remove(statePath)
}

func networkServices() ([]string, error) {
	out, err := runNetworkSetup("-listallnetworkservices")
	if err != nil {
		return nil, fmt.Errorf("列出网络服务失败: %w", err)
	}
	var services []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "An asterisk") {
			continue
		}
		if strings.HasPrefix(line, "*") {
			continue
		}
		services = append(services, line)
	}
	return services, nil
}

func getDNSServers(service string) ([]string, error) {
	out, err := runNetworkSetup("-getdnsservers", service)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(out)
	if text == "" || strings.Contains(text, "aren't any DNS Servers") {
		return nil, nil
	}
	var servers []string
	for _, line := range strings.Split(text, "\n") {
		if value := strings.TrimSpace(line); value != "" {
			servers = append(servers, value)
		}
	}
	return servers, nil
}

func setDNSServers(service string, servers ...string) error {
	args := []string{"-setdnsservers", service}
	if len(servers) == 0 {
		args = append(args, "Empty")
	} else {
		args = append(args, servers...)
	}
	if out, err := runNetworkSetup(args...); err != nil {
		return fmt.Errorf("设置网络服务 %q 的 DNS 失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	return nil
}

// systemdnsRestoreAt 在 macOS 忽略 resolv.conf 路径，复用网络服务 DNS 备份。
func systemdnsRestoreAt(statePath, _ string) error { return RestoreSystemDNS(statePath) }
