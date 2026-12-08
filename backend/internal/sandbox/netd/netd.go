// Package netd 在沙箱容器的网络命名空间内安装默认拒绝的 nftables 规则。
// 只允许回环、Docker 内嵌 DNS 和 Egress Gateway，防止容器绕过代理直连。
package netd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
)

type commandFunc func(context.Context, string, ...string) ([]byte, error)

type Enforcer struct {
	run commandFunc
}

func New() *Enforcer {
	return &Enforcer{run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).CombinedOutput()
	}}
}

// Apply 在 PID 的网络命名空间中建立 output 链。任何一条规则失败都返回
// 错误；调用方必须销毁容器，不能带着部分规则继续运行。
func (e *Enforcer) Apply(ctx context.Context, pid int, gatewayIP net.IP, gatewayPort int) error {
	if pid <= 0 {
		return errors.New("容器 PID 无效")
	}
	if gatewayIP == nil || gatewayIP.IsUnspecified() || gatewayPort < 1 || gatewayPort > 65535 {
		return errors.New("Egress Gateway 地址无效")
	}
	ns := "--net=/proc/" + strconv.Itoa(pid) + "/ns/net"
	family := "ip"
	if gatewayIP.To4() == nil {
		family = "ip6"
	}
	// 容器可能由上一次失败留下同名 table；先清理再重建，避免规则叠加。
	_, _ = e.run(ctx, "nsenter", ns, "--", "nft", "delete", "table", "inet", "axivow")
	steps := [][]string{
		{"add", "table", "inet", "axivow"},
		{"add", "chain", "inet", "axivow", "output", "{", "type", "filter", "hook", "output", "priority", "0", ";", "policy", "drop", ";", "}"},
		{"add", "rule", "inet", "axivow", "output", "oifname", "lo", "accept"},
		{"add", "rule", "inet", "axivow", "output", "ip", "daddr", "127.0.0.11", "udp", "dport", "53", "accept"},
		{"add", "rule", "inet", "axivow", "output", "ip", "daddr", "127.0.0.11", "tcp", "dport", "53", "accept"},
		{"add", "rule", "inet", "axivow", "output", family, "daddr", gatewayIP.String(),
			"tcp", "dport", strconv.Itoa(gatewayPort), "accept"},
	}
	for _, step := range steps {
		args := append([]string{ns, "--", "nft"}, step...)
		if out, err := e.run(ctx, "nsenter", args...); err != nil {
			return fmt.Errorf("nftables 规则失败（%v）: %s", err, string(out))
		}
	}
	return nil
}
