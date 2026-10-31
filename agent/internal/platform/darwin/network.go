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

// ListSockets 通过 lsof 采样 TCP/UDP socket。lsof 只对当前用户可见的进程提供
// PID；其他用户进程可能被省略或没有 PID，这是已知缺口（非逐连接审计）。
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
	if len(sockets) == 0 && permErr != nil {
		return nil, permErr
	}
	return sockets, nil
}

func listSocketsFor(ctx context.Context, protocol string) ([]platform.Socket, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-FpcnT", "-i"+protocol).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			message := strings.ToLower(string(exitErr.Stderr))
			if strings.Contains(message, "permission denied") || strings.Contains(message, "operation not permitted") {
				return nil, fmt.Errorf("%w: lsof 权限不足", platform.ErrPermissionDenied)
			}
			// lsof 在没有匹配连接时以 1 退出，不算错误。
			if len(out) == 0 {
				return nil, nil
			}
		} else {
			return nil, fmt.Errorf("执行 lsof 失败: %w", err)
		}
	}
	return parseLsof(string(out), strings.ToLower(protocol)), nil
}

// parseLsof 解析 `lsof -FpcnT` 输出。每个 n 行是一个 socket；T 行携带 TCP 状态。
func parseLsof(out, protocol string) []platform.Socket {
	sockets := make([]platform.Socket, 0, 16)
	currentPID := 0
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
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, err := strconv.Atoi(line[1:])
			if err != nil {
				currentPID = 0
				continue
			}
			currentPID = pid
		case 'n':
			flush()
			local, remote := splitLsofName(line[1:])
			pending = &platform.Socket{
				Protocol:   protocol,
				LocalAddr:  local,
				RemoteAddr: remote,
				PID:        currentPID,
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

func splitLsofName(name string) (local, remote string) {
	if index := strings.Index(name, "->"); index >= 0 {
		return name[:index], name[index+2:]
	}
	return name, ""
}
