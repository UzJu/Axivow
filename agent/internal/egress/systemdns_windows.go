//go:build windows

package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type dnsBackupWindows map[string][]string

// SetSystemDNS sets every adapter's IPv4 DNS server to the loopback resolver
// and records the previous values. It uses the numeric interface index and
// PowerShell cmdlets so localized netsh output cannot break parsing.
func SetSystemDNS(listen, statePath string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("本地 DNS 监听地址无效: %w", err)
	}
	if host != "127.0.0.1" || port != "53" {
		return errors.New("系统 DNS 只能指向 127.0.0.1:53")
	}
	if statePath == "" {
		return errors.New("set_system_dns 需要 local_dns.state_file")
	}
	interfaces, err := windowsInterfaces()
	if err != nil {
		return err
	}
	backup := dnsBackupWindows{}
	for _, index := range interfaces {
		backup[index] = windowsGetDNS(index)
		if err := windowsSetDNS(index, "127.0.0.1"); err != nil {
			return err
		}
	}
	data, err := json.Marshal(backup)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath, data, 0o600)
}

// RestoreSystemDNS restores the saved per-interface DNS servers.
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
	var backup dnsBackupWindows
	if err := json.Unmarshal(data, &backup); err != nil {
		return err
	}
	for index, servers := range backup {
		if err := windowsSetDNS(index, servers...); err != nil {
			return err
		}
	}
	return os.Remove(statePath)
}

func windowsInterfaces() ([]string, error) {
	out, err := runPowerShell("Get-NetAdapter | ForEach-Object { $_.ifIndex }")
	if err != nil {
		return nil, fmt.Errorf("列出网卡失败: %w", err)
	}
	var indexes []string
	for _, line := range strings.Split(out, "\n") {
		value := strings.TrimSpace(line)
		if value == "" {
			continue
		}
		if _, err := strconv.Atoi(value); err != nil {
			continue
		}
		indexes = append(indexes, value)
	}
	return indexes, nil
}

func windowsGetDNS(index string) []string {
	out, err := runPowerShell(fmt.Sprintf("(Get-DnsClientServerAddress -InterfaceIndex %s -AddressFamily IPv4).ServerAddresses", index))
	if err != nil {
		return nil
	}
	var servers []string
	for _, line := range strings.Split(out, "\n") {
		value := strings.TrimSpace(line)
		if ip := net.ParseIP(value); ip != nil && ip.To4() != nil {
			servers = append(servers, value)
		}
	}
	return servers
}

func windowsSetDNS(index string, servers ...string) error {
	if _, err := strconv.Atoi(index); err != nil {
		return fmt.Errorf("网卡索引无效: %q", index)
	}
	if len(servers) == 0 {
		return windowsResetDNS(index)
	}
	quoted := make([]string, 0, len(servers))
	for _, server := range servers {
		if ip := net.ParseIP(server); ip == nil || ip.To4() == nil {
			return fmt.Errorf("DNS 地址无效: %q", server)
		}
		quoted = append(quoted, "'"+server+"'")
	}
	script := fmt.Sprintf("Set-DnsClientServerAddress -InterfaceIndex %s -ServerAddresses (%s)", index, strings.Join(quoted, ","))
	if _, err := runPowerShell(script); err != nil {
		return fmt.Errorf("设置网卡 %s DNS 失败: %w", index, err)
	}
	return nil
}

func windowsResetDNS(index string) error {
	if _, err := runPowerShell(fmt.Sprintf("Set-DnsClientServerAddress -InterfaceIndex %s -ResetServerAddresses", index)); err != nil {
		return fmt.Errorf("重置网卡 %s DNS 失败: %w", index, err)
	}
	return nil
}

func runPowerShell(script string) (string, error) {
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// systemdnsRestoreAt 在 Windows 忽略 resolv.conf 路径，复用按网卡的 DNS 备份。
func systemdnsRestoreAt(statePath, _ string) error { return RestoreSystemDNS(statePath) }
