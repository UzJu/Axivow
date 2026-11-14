//go:build linux

package egress

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// 以下变量可在测试中替换，避免触碰真实 resolv.conf 或 systemd。
var (
	resolvConfPath    = "/etc/resolv.conf"
	resolvedDropinDir = "/etc/systemd/resolved.conf.d"
	resolvedStateFn   = systemdResolvedActiveDefault
	systemctlFn       = runSystemctlDefault
	resolvectlFn      = runResolvectlDefault
)

const resolvedDropinName = "axivow-egress.conf"

// dnsStateFile 是新的 JSON 状态格式；旧格式（纯 resolv.conf 备份）仍可恢复。
type dnsStateFile struct {
	Mode     string  `json:"mode"`
	Path     string  `json:"path,omitempty"`
	Previous *string `json:"previous"`
}

const (
	dnsStateResolvedDropin = "resolved_dropin"
	dnsStateResolvConf     = "resolv_conf"
)

func resolvedDropinPath() string {
	return filepath.Join(resolvedDropinDir, resolvedDropinName)
}

// systemdResolvedActiveDefault 判断 systemd-resolved 是否在运行。
func systemdResolvedActiveDefault() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "systemd-resolved").Run() == nil
}

func runSystemctlDefault(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// runResolvectlDefault 读取 resolved 的运行时全局 DNS 列表，用于确认 drop-in
// 真的被接受，而不是只写入了文件。
func runResolvectlDefault() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "resolvectl", "dns").Output()
	if err != nil {
		return "", fmt.Errorf("resolvectl dns: %w", err)
	}
	return string(out), nil
}

// SetSystemDNS 优先通过 systemd-resolved drop-in 接管系统 DNS；没有 resolved
// 时仅在 /etc/resolv.conf 是普通文件时直接改写并备份。由 resolved 管理的
// 符号链接会明确返回 ErrUnsupported，绝不声称已接管 DNS。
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
	if resolvedStateFn() {
		return applyResolvedDropin(statePath)
	}
	info, err := os.Lstat(resolvConfPath)
	if err != nil {
		return fmt.Errorf("读取 resolv.conf 失败: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: /etc/resolv.conf 由 systemd-resolved 管理但服务未运行；未启用自动改写", platform.ErrUnsupported)
	}
	original, err := os.ReadFile(resolvConfPath)
	if err != nil {
		return fmt.Errorf("读取 resolv.conf 失败: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(original)
	state := dnsStateFile{Mode: dnsStateResolvConf, Previous: &encoded}
	if err := writeDNSState(statePath, state); err != nil {
		return err
	}
	if err := writeFileAtomic(resolvConfPath, []byte("nameserver 127.0.0.1\n"), 0o644); err != nil {
		_ = os.Remove(statePath)
		return err
	}
	return nil
}

// applyResolvedDropin 写入 drop-in 并重启 systemd-resolved；重启失败时回滚文件。
func applyResolvedDropin(statePath string) error {
	path := resolvedDropinPath()
	var previous *string
	if data, err := os.ReadFile(path); err == nil {
		encoded := base64.StdEncoding.EncodeToString(data)
		previous = &encoded
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("读取 resolved drop-in 失败: %w", err)
	}
	state := dnsStateFile{Mode: dnsStateResolvedDropin, Path: path, Previous: previous}
	if err := writeDNSState(statePath, state); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	_, statErr := os.Stat(dir)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		_ = os.Remove(statePath)
		return fmt.Errorf("读取 resolved drop-in 目录失败: %w", statErr)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = os.Remove(statePath)
		return fmt.Errorf("创建 resolved drop-in 目录失败: %w", err)
	}
	if created {
		// resolved 以 systemd-resolve 用户运行；新建目录必须显式 0755，避免调用方
		// umask（如 0077）把目录建成 0700，令 drop-in 被静默忽略。
		if err := os.Chmod(dir, 0o755); err != nil {
			_ = os.Remove(statePath)
			return fmt.Errorf("设置 resolved drop-in 目录权限失败: %w", err)
		}
	}
	content := "[Resolve]\nDNS=127.0.0.1\nFallbackDNS=\n"
	if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
		_ = os.Remove(statePath)
		return err
	}
	if err := systemctlFn("restart", "systemd-resolved"); err != nil {
		restoreResolvedDropinFile(path, previous)
		_ = os.Remove(statePath)
		return fmt.Errorf("重启 systemd-resolved 失败（已回滚 drop-in）: %w", err)
	}
	out, err := resolvectlFn()
	if err != nil {
		rollbackResolvedDropin(path, previous, statePath)
		return fmt.Errorf("校验 systemd-resolved 全局 DNS 失败（已回滚 drop-in）: %w", err)
	}
	if !globalDNSIncludes(out, "127.0.0.1") {
		rollbackResolvedDropin(path, previous, statePath)
		return errors.New("systemd-resolved 未采用全局 DNS 127.0.0.1（drop-in 可能不可读或未生效，已回滚）")
	}
	return nil
}

// rollbackResolvedDropin 恢复旧 drop-in 并重启 resolved，保证失败路径不留下
// 声称已接管却实际未生效的配置。
func rollbackResolvedDropin(path string, previous *string, statePath string) {
	restoreResolvedDropinFile(path, previous)
	_ = systemctlFn("restart", "systemd-resolved")
	_ = os.Remove(statePath)
}

func restoreResolvedDropinFile(path string, previous *string) {
	if previous == nil {
		_ = os.Remove(path)
		return
	}
	if data, err := base64.StdEncoding.DecodeString(*previous); err == nil {
		_ = writeFileAtomic(path, data, 0o644)
	}
}

// restoreResolvedDropin 恢复旧 drop-in 并重启 resolved。
func restoreResolvedDropin(statePath string, state dnsStateFile) error {
	path := state.Path
	if path == "" {
		path = resolvedDropinPath()
	}
	restoreResolvedDropinFile(path, state.Previous)
	err := systemctlFn("restart", "systemd-resolved")
	_ = os.Remove(statePath)
	if err != nil {
		return fmt.Errorf("恢复 resolved drop-in 后重启失败: %w", err)
	}
	return nil
}

// RestoreSystemDNS 恢复新的 JSON 状态或旧的纯文本 resolv.conf 备份。
func RestoreSystemDNS(statePath string) error {
	return systemdnsRestoreAt(statePath, "")
}

// systemdnsRestoreAt 允许 purge 指定 resolv.conf 路径（测试/离线恢复）。
func systemdnsRestoreAt(statePath, resolvConf string) error {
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
	var state dnsStateFile
	if err := json.Unmarshal(data, &state); err == nil {
		switch state.Mode {
		case dnsStateResolvedDropin:
			return restoreResolvedDropin(statePath, state)
		case dnsStateResolvConf:
			target := resolvConfPath
			if resolvConf != "" {
				target = resolvConf
			}
			if state.Previous == nil {
				_ = os.Remove(target)
			} else if original, err := base64.StdEncoding.DecodeString(*state.Previous); err == nil {
				if err := writeFileAtomic(target, original, 0o644); err != nil {
					return err
				}
			}
			return os.Remove(statePath)
		default:
			// 未知 mode 不能回退为“把 JSON 写进 resolv.conf”。
			return fmt.Errorf("未知 DNS 状态 mode %q，拒绝覆盖 %s", state.Mode, resolvConfPath)
		}
	}
	// 旧格式：状态文件本身就是 resolv.conf 备份。
	target := resolvConfPath
	if resolvConf != "" {
		target = resolvConf
	}
	if err := writeFileAtomic(target, data, 0o644); err != nil {
		return err
	}
	return os.Remove(statePath)
}

func writeDNSState(path string, state dnsStateFile) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
