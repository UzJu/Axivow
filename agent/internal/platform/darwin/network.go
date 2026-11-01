//go:build darwin

package darwin

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// ListSockets 通过 lsof 采样 TCP/UDP socket（含 IPv4/IPv6 与监听项）。lsof 只对
// 当前用户可见的进程提供 PID/UID；其他用户进程可能被省略或没有 PID（此时 PID
// 为 0），这是已知缺口（非逐连接审计）。不采集 DNS/SNI。
func (*Probe) ListSockets(ctx context.Context) ([]platform.Socket, error) {
	var sockets []platform.Socket
	var permErr error
	for _, protocol := range []string{"TCP", "UDP"} {
		found, err := listSocketsFor(ctx, protocol)
		if err != nil {
			if platform.IsPermissionDenied(err) {
				permErr = err
				continue
			}
			return nil, err
		}
		sockets = append(sockets, found...)
	}
	for index := range sockets {
		if sockets[index].PID == 0 {
			sockets[index].Coverage = append(sockets[index].Coverage, platform.FieldCoverage{
				Path: "pid", State: platform.CoverageNotObserved, Reason: "lsof 未提供该 socket 的 owning PID（其他用户进程或权限不足）",
			})
		}
		if sockets[index].OSUserID == "" {
			sockets[index].Coverage = append(sockets[index].Coverage, platform.FieldCoverage{
				Path: "os_user_id", State: platform.CoverageNotObserved, Reason: "lsof 未提供该 socket 的 UID",
			})
		}
	}
	if len(sockets) == 0 && permErr != nil {
		return nil, permErr
	}
	return sockets, nil
}

func listSocketsFor(ctx context.Context, protocol string) ([]platform.Socket, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-FpcnTu", "-i"+protocol).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr := strings.TrimSpace(string(exitErr.Stderr))
			message := strings.ToLower(stderr)
			if strings.Contains(message, "permission denied") || strings.Contains(message, "operation not permitted") {
				return nil, fmt.Errorf("%w: lsof 权限不足: %s", platform.ErrPermissionDenied, stderr)
			}
			// lsof 在没有匹配连接时以 1 退出且没有 stdout，不算错误。
			if len(strings.TrimSpace(string(out))) == 0 {
				return nil, nil
			}
			return nil, fmt.Errorf("执行 lsof 失败（退出码 %d）: %s", exitErr.ExitCode(), stderr)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%w: 未找到 lsof", platform.ErrUnsupported)
		}
		return nil, fmt.Errorf("执行 lsof 失败: %w", err)
	}
	return parseLsof(string(out), strings.ToLower(protocol)), nil
}

// parseLsof 解析 `lsof -FpcnTu` 输出。p 行是进程、u 行是 UID、n 行是 socket、
// T 行携带 TCP 状态（UDP 可能为 Unbound 等）。IPv4/IPv6、监听 socket（无 "->"）
// 与缺少 PID 的条目都必须能安全处理；不认识的字段前缀直接忽略。
func parseLsof(out, protocol string) []platform.Socket {
	sockets := make([]platform.Socket, 0, 16)
	currentPID := 0
	currentUID := ""
	var pending *platform.Socket

	flush := func() {
		if pending == nil {
			return
		}
		if pending.LocalAddr != "" {
			sockets = append(sockets, *pending)
		}
		pending = nil
	}

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			// PID 缺失或不可解析时保持 0，表示“本实现无法提供触发 PID”。
			pid, err := strconv.Atoi(strings.TrimSpace(line[1:]))
			if err != nil || pid < 0 {
				currentPID = 0
				continue
			}
			currentPID = pid
		case 'u':
			currentUID = strings.TrimSpace(line[1:])
		case 'n':
			flush()
			local, remote := splitLsofName(line[1:])
			pending = &platform.Socket{
				Protocol:   protocol,
				LocalAddr:  local,
				RemoteAddr: remote,
				PID:        currentPID,
				OSUserID:   currentUID,
			}
		case 'T':
			if pending != nil && strings.HasPrefix(line, "TST=") {
				pending.State = line[len("TST="):]
			}
		}
	}
	flush()
	return sockets
}

// splitLsofName 拆分 `local->remote`。监听 socket 没有远端部分；IPv6 地址含冒号，
// 因此只以 "->" 作为分隔符，不能用冒号切分。
func splitLsofName(name string) (local, remote string) {
	name = strings.TrimSpace(name)
	if index := strings.Index(name, "->"); index >= 0 {
		return strings.TrimSpace(name[:index]), strings.TrimSpace(name[index+2:])
	}
	return name, ""
}
