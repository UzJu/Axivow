//go:build darwin

package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

type proxyEndpoint struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	Port    int    `json:"port"`
}

type proxyBackup struct {
	Web    proxyEndpoint `json:"web"`
	Secure proxyEndpoint `json:"secure"`
}

// SetSystemProxy points every enabled network service's HTTPS proxy at the
// loopback filter. 本地代理只实现 CONNECT，因此只接管 HTTPS；HTTP 直连并在
// 报告中声明为未覆盖。备份先于修改写入，失败时回滚已改服务。
func SetSystemProxy(listen, statePath string) error {
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("本地代理监听地址无效: %w", err)
	}
	if host != "127.0.0.1" {
		return errors.New("只允许把系统代理指向 127.0.0.1")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return fmt.Errorf("本地代理端口无效: %s", portText)
	}
	if statePath == "" {
		return errors.New("set_system_proxy 需要 proxy.state_file")
	}
	services, err := networkServices()
	if err != nil {
		return err
	}
	backup := map[string]proxyBackup{}
	for _, service := range services {
		web, webErr := getProxy(service, false)
		secure, secureErr := getProxy(service, true)
		if webErr != nil && secureErr != nil {
			continue
		}
		backup[service] = proxyBackup{Web: web, Secure: secure}
	}
	if len(backup) == 0 {
		return errors.New("没有可读取代理配置的网络服务")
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
		if err := setProxy(service, host, port, true); err != nil {
			rollbackProxy(changed, backup)
			_ = os.Remove(statePath)
			return fmt.Errorf("设置 %q HTTPS 代理失败（已回滚已改服务）: %w", service, err)
		}
	}
	return nil
}

func rollbackProxy(services []string, backup map[string]proxyBackup) {
	for _, service := range services {
		if saved, ok := backup[service]; ok {
			_ = restoreProxy(service, saved.Secure, true)
		}
	}
}

// RestoreSystemProxy restores every service recorded in statePath. 失败时保留
// 状态文件，确保下次仍可恢复。
func RestoreSystemProxy(statePath string) error {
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
	var backup map[string]proxyBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return err
	}
	var errs []error
	for service, saved := range backup {
		if err := restoreProxy(service, saved.Web, false); err != nil {
			errs = append(errs, err)
		}
		if err := restoreProxy(service, saved.Secure, true); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.Remove(statePath)
}

func getProxy(service string, secure bool) (proxyEndpoint, error) {
	flag := "-getwebproxy"
	if secure {
		flag = "-getsecurewebproxy"
	}
	out, err := runNetworkSetup(flag, service)
	if err != nil {
		return proxyEndpoint{}, err
	}
	endpoint := proxyEndpoint{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		switch key {
		case "Enabled":
			endpoint.Enabled = strings.EqualFold(value, "Yes")
		case "Server":
			endpoint.Server = value
		case "Port":
			endpoint.Port, _ = strconv.Atoi(value)
		}
	}
	return endpoint, nil
}

func setProxy(service, host string, port int, secure bool) error {
	setFlag := "-setwebproxy"
	stateFlag := "-setwebproxystate"
	if secure {
		setFlag = "-setsecurewebproxy"
		stateFlag = "-setsecurewebproxystate"
	}
	if out, err := runNetworkSetup(setFlag, service, host, strconv.Itoa(port)); err != nil {
		return fmt.Errorf("设置 %q 代理失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	if out, err := runNetworkSetup(stateFlag, service, "on"); err != nil {
		return fmt.Errorf("启用 %q 代理失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	return nil
}

func restoreProxy(service string, saved proxyEndpoint, secure bool) error {
	stateFlag := "-setwebproxystate"
	if secure {
		stateFlag = "-setsecurewebproxystate"
	}
	if !saved.Enabled || saved.Server == "" || saved.Port <= 0 {
		if out, err := runNetworkSetup(stateFlag, service, "off"); err != nil {
			return fmt.Errorf("关闭 %q 代理失败: %v: %s", service, err, strings.TrimSpace(out))
		}
		return nil
	}
	return setProxy(service, saved.Server, saved.Port, secure)
}

type autoProxyBackup struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

// SetSystemPAC points every enabled network service's automatic proxy
// configuration at the generated PAC file. 备份先写入，失败时回滚。
func SetSystemPAC(pacPath, statePath string) error {
	if pacPath == "" || statePath == "" {
		return errors.New("PAC 需要 pac_file 与 state_file")
	}
	services, err := networkServices()
	if err != nil {
		return err
	}
	backup := map[string]autoProxyBackup{}
	for _, service := range services {
		if saved, ok := getAutoProxy(service); ok {
			backup[service] = saved
		}
	}
	if len(backup) == 0 {
		return errors.New("没有可读取自动代理配置的网络服务")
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
		if err := setAutoProxy(service, pacPath); err != nil {
			for _, done := range changed {
				if saved, ok := backup[done]; ok {
					_ = restoreAutoProxy(done, saved)
				}
			}
			_ = os.Remove(statePath)
			return fmt.Errorf("设置 %q 自动代理失败（已回滚已改服务）: %w", service, err)
		}
	}
	return nil
}

// RestoreSystemPAC restores the previous automatic proxy configuration.
func RestoreSystemPAC(statePath string) error {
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
	var backup map[string]autoProxyBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return err
	}
	var errs []error
	for service, saved := range backup {
		if err := restoreAutoProxy(service, saved); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return os.Remove(statePath)
}

func restoreAutoProxy(service string, saved autoProxyBackup) error {
	if saved.Enabled && saved.URL != "" && saved.URL != "(null)" {
		if out, err := runNetworkSetup("-setautoproxyurl", service, saved.URL); err != nil {
			return fmt.Errorf("恢复 %q 自动代理失败: %v: %s", service, err, strings.TrimSpace(out))
		}
		if out, err := runNetworkSetup("-setautoproxystate", service, "on"); err != nil {
			return fmt.Errorf("启用 %q 自动代理失败: %v: %s", service, err, strings.TrimSpace(out))
		}
		return nil
	}
	if out, err := runNetworkSetup("-setautoproxystate", service, "off"); err != nil {
		return fmt.Errorf("关闭 %q 自动代理失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	return nil
}

func getAutoProxy(service string) (autoProxyBackup, bool) {
	out, err := runNetworkSetup("-getautoproxyurl", service)
	if err != nil {
		return autoProxyBackup{}, false
	}
	backup := autoProxyBackup{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		switch key {
		case "Enabled":
			backup.Enabled = strings.EqualFold(value, "Yes")
		case "URL":
			backup.URL = value
		}
	}
	return backup, true
}

func setAutoProxy(service, pacPath string) error {
	url := "file://" + pacPath
	if out, err := runNetworkSetup("-setautoproxyurl", service, url); err != nil {
		return fmt.Errorf("设置 %q 自动代理失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	if out, err := runNetworkSetup("-setautoproxystate", service, "on"); err != nil {
		return fmt.Errorf("启用 %q 自动代理失败: %v: %s", service, err, strings.TrimSpace(out))
	}
	return nil
}
