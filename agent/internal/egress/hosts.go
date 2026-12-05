package egress

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	hostsBeginMarker = "# BEGIN AXIVOW MODEL EGRESS"
	hostsEndMarker   = "# END AXIVOW MODEL EGRESS"
)

// LayerResult is one enforcement layer's outcome.
type LayerResult struct {
	Layer  string
	State  string
	Reason string
}

const (
	StateApplied     = "applied"
	StatePartial     = "partial"
	StateFailed      = "failed"
	StateUnsupported = "unsupported"
	StateOff         = "off"
	StateReverted    = "reverted"
)

// ApplyHosts replaces the Axivow block in the system hosts file. Wildcard
// patterns cannot be expressed in hosts and are reported as unsupported; the
// IP-rule layer and the local resolver cover them.
func ApplyHosts(ctx context.Context, blocked []string) (LayerResult, error) {
	result := LayerResult{Layer: "dns"}
	path, err := HostsPath()
	if err != nil {
		result.State = StateUnsupported
		result.Reason = err.Error()
		return result, err
	}
	entries, wildcards := splitHostsEntries(blocked)
	if len(entries) == 0 && len(wildcards) == 0 {
		return RevertHosts(ctx)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		result.State = StateFailed
		result.Reason = "读取 hosts 失败: " + err.Error()
		return result, err
	}
	updated := replaceHostsBlock(string(data), entries)
	if err := replaceHostsFile(path, []byte(updated), 0o644); err != nil {
		result.State = StateFailed
		result.Reason = "写入 hosts 失败: " + err.Error()
		return result, err
	}
	flushDNSCache(ctx)
	if len(wildcards) > 0 {
		result.State = StatePartial
		result.Reason = fmt.Sprintf("%d 个通配主机需要本地解析器，hosts 未覆盖", len(wildcards))
		return result, nil
	}
	result.State = StateApplied
	return result, nil
}

// RevertHosts removes the Axivow block from the hosts file.
func RevertHosts(ctx context.Context) (LayerResult, error) {
	path, err := HostsPath()
	if err != nil {
		return LayerResult{Layer: "dns", State: StateUnsupported, Reason: err.Error()}, err
	}
	return revertHostsPath(ctx, path)
}

// RevertHostsAt 从指定 hosts 文件删除 Axivow 区间，供 purge 在测试前缀或
// 自定义路径下离线恢复。path 为空时回退系统 hosts。
func RevertHostsAt(ctx context.Context, path string) (LayerResult, error) {
	if path == "" {
		return RevertHosts(ctx)
	}
	return revertHostsPath(ctx, path)
}

func revertHostsAt(ctx context.Context, path string) (LayerResult, error) {
	if path == "" {
		return RevertHosts(ctx)
	}
	return revertHostsPath(ctx, path)
}

func revertHostsPath(ctx context.Context, path string) (LayerResult, error) {
	result := LayerResult{Layer: "dns"}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			result.State = StateOff
			return result, nil
		}
		result.State = StateFailed
		return result, err
	}
	updated := stripHostsBlock(string(data))
	if updated == string(data) {
		result.State = StateOff
		return result, nil
	}
	if err := replaceHostsFile(path, []byte(updated), 0o644); err != nil {
		result.State = StateFailed
		return result, err
	}
	flushDNSCache(ctx)
	result.State = StateReverted
	return result, nil
}

// ReadHostsBlock returns the hostnames currently blocked by Axivow.
func ReadHostsBlock() ([]string, error) {
	path, err := HostsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var hosts []string
	inside := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == hostsBeginMarker:
			inside = true
		case trimmed == hostsEndMarker:
			inside = false
		case inside:
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 && fields[0] == "0.0.0.0" {
				hosts = append(hosts, fields[1])
			}
		}
	}
	sort.Strings(hosts)
	return hosts, nil
}

func splitHostsEntries(hosts []string) (entries, wildcards []string) {
	seen := map[string]bool{}
	for _, host := range hosts {
		h := NormalizeHost(host)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		if IsWildcard(h) {
			wildcards = append(wildcards, h)
			continue
		}
		entries = append(entries, h)
	}
	sort.Strings(entries)
	sort.Strings(wildcards)
	return entries, wildcards
}

func replaceHostsBlock(content string, entries []string) string {
	base := strings.TrimRight(stripHostsBlock(content), "\n")
	var b strings.Builder
	if base != "" {
		b.WriteString(base)
		b.WriteString("\n")
	}
	b.WriteString(hostsBeginMarker)
	b.WriteString("\n")
	for _, host := range entries {
		b.WriteString("0.0.0.0 ")
		b.WriteString(host)
		b.WriteString("\n")
		b.WriteString(":: ")
		b.WriteString(host)
		b.WriteString("\n")
	}
	b.WriteString(hostsEndMarker)
	b.WriteString("\n")
	return b.String()
}

func stripHostsBlock(content string) string {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	inside := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == hostsBeginMarker:
			inside = true
			continue
		case trimmed == hostsEndMarker:
			inside = false
			continue
		}
		if inside {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".axivow-hosts-*")
	if err != nil {
		// systemd ProtectSystem=strict 只把目标文件本身列进 ReadWritePaths，
		// 父目录仍为只读；容器里的 bind mount 文件也无法被 rename 覆盖。
		// 这两种情况都退回原地写入。
		return writeFileInPlace(path, data, mode, err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return writeFileInPlace(path, data, mode, err)
	}
	return nil
}

// writeFileInPlace 保留目标 inode 写入内容，适用于父目录不可写但文件本身
// 可写（ProtectSystem=strict 白名单、容器 bind mount）的场景。代价是写入
// 不再原子；调用方仅把它当原子替换不可用时的退路。
func writeFileInPlace(path string, data []byte, mode os.FileMode, cause error) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("原子替换失败（%v），原地写入失败: %w", cause, err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("原地写入失败: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("原地写入同步失败: %w", err)
	}
	return file.Close()
}

func flushDNSCache(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, command := range flushCommands() {
		if len(command) == 0 {
			continue
		}
		_ = runCommand(ctx, command[0], command[1:]...)
	}
}

func runCommand(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}
