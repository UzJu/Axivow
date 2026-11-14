//go:build darwin

package darwin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// DefaultEgressAnchor 选在 com.apple 命名空间下：stock macOS 的 /etc/pf.conf
// 只引用 `anchor "com.apple/*"`，因此挂在 com.apple 下的子 anchor 会被实际
// 评估；顶层独立 anchor（如 com.axivow.egress）会被加载但不会生效。自定义
// pf.conf 的部署可通过 Options 使用其他 anchor 名称。
const DefaultEgressAnchor = "com.apple/axivow-egress"

// EgressRuleSetMarker 写在规则文件首行，便于在系统规则中识别 Axivow 自有集合。
const EgressRuleSetMarker = "axivow-egress-v1"

// EgressRule 是渲染 pf 规则所需的纯数据。CIDR 为空表示默认拒绝（所有地址族）。
type EgressRule struct {
	CIDR     string
	IPv6     bool
	Port     int
	Protocol string
	Action   string
	Comment  string
}

// RenderPFRules 生成确定性的 pf anchor 规则文本。protocol=any 且指定端口时
// 会展开为 tcp 与 udp 两条规则；注释只允许单行文本（配置校验已保证）。
func RenderPFRules(rules []EgressRule) string {
	var b strings.Builder
	b.WriteString("# " + EgressRuleSetMarker + "\n")
	for _, rule := range rules {
		for _, line := range renderPFRule(rule) {
			b.WriteString(line)
			if rule.Comment != "" {
				b.WriteString(" # " + rule.Comment)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func renderPFRule(rule EgressRule) []string {
	action := "pass"
	if rule.Action == "deny" {
		action = "block drop"
	}
	base := action + " quick"
	if rule.CIDR == "" {
		// 默认拒绝匹配所有地址族与协议。
		return []string{base}
	}
	if rule.IPv6 {
		base += " inet6"
	} else {
		base += " inet"
	}
	// pf 要求 proto 出现在 from/to 之前；顺序错误会被判为语法错误。
	switch rule.Protocol {
	case "tcp", "udp":
		line := base + " proto " + rule.Protocol + " from any to " + rule.CIDR
		if rule.Port > 0 {
			line += " port " + strconv.Itoa(rule.Port)
		}
		return []string{line}
	default: // any
		if rule.Port == 0 {
			return []string{base + " from any to " + rule.CIDR}
		}
		port := strconv.Itoa(rule.Port)
		return []string{
			base + " proto tcp from any to " + rule.CIDR + " port " + port,
			base + " proto udp from any to " + rule.CIDR + " port " + port,
		}
	}
}

// PFLoadArgs 返回把规则文件装载进指定 anchor 的参数（pfctl -a <anchor> -f <path>）。
// 装载是 anchor 级别的原子替换：解析失败时原有 anchor 规则保持不变。
func PFLoadArgs(anchor, rulesPath string) []string {
	return []string{"-a", anchor, "-f", rulesPath}
}

// PFListArgs 返回列出 anchor 规则的参数，用于应用后校验。
func PFListArgs(anchor string) []string {
	return []string{"-a", anchor, "-sr"}
}

// PFFlushArgs 返回清空 anchor 规则的参数。
func PFFlushArgs(anchor string) []string {
	return []string{"-a", anchor, "-F", "rules"}
}

// PFEnableArgs 返回启用 pf 的参数；-E 递增启用引用计数，不会覆盖别人的规则。
func PFEnableArgs() []string {
	return []string{"-E"}
}

// ApplyEgress 以原子方式把规则装载到 anchor 并启用 pf。需要 root；失败时返回
// 明确错误，不声称规则已生效。pfctl 装载失败不会破坏原有 anchor 规则。
func ApplyEgress(ctx context.Context, anchor string, rules []EgressRule) error {
	if err := requireRoot("应用 pf 出口规则"); err != nil {
		return err
	}
	if strings.TrimSpace(anchor) == "" {
		return errors.New("pf anchor 不能为空")
	}
	file, err := os.CreateTemp("", "axivow-egress-*.conf")
	if err != nil {
		return fmt.Errorf("创建 pf 规则临时文件: %w", err)
	}
	path := file.Name()
	defer os.Remove(path)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("设置 pf 规则临时文件权限: %w", err)
	}
	if _, err := file.WriteString(RenderPFRules(rules)); err != nil {
		file.Close()
		return fmt.Errorf("写入 pf 规则: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭 pf 规则临时文件: %w", err)
	}

	// 先确保 pf 已启用，再装载 anchor：规则装载后立即生效，不存在"规则已写入
	// 但 pf 仍处于 Disabled"的窗口。启用引用计数只在未启用时递增，避免每次
	// 重新应用都增加引用。Restore 只清空 anchor，不调用 -d，避免关闭其他产品
	// 启用的 pf。
	info, err := runPFOutput(ctx, []string{"-s", "info"})
	if err != nil {
		return fmt.Errorf("读取 pf 状态失败: %w", err)
	}
	if !strings.Contains(info, "Status: Enabled") {
		if err := runPF(ctx, PFEnableArgs()); err != nil {
			return fmt.Errorf("启用 pf 失败: %w", err)
		}
	}

	if err := runPF(ctx, PFLoadArgs(anchor, path)); err != nil {
		return fmt.Errorf("加载 pf anchor %q 失败（原有规则保持不变）: %w", anchor, err)
	}
	out, err := runPFOutput(ctx, PFListArgs(anchor))
	if err != nil {
		return fmt.Errorf("校验 pf anchor %q 失败: %w", anchor, err)
	}
	if len(rules) > 0 && strings.TrimSpace(out) == "" {
		return fmt.Errorf("pf anchor %q 装载后没有生效规则", anchor)
	}
	return nil
}

// FlushEgress 清空 anchor 规则。幂等：anchor 不存在或为空时同样成功。
func FlushEgress(ctx context.Context, anchor string) error {
	if err := requireRoot("清理 pf 出口规则"); err != nil {
		return err
	}
	if strings.TrimSpace(anchor) == "" {
		return errors.New("pf anchor 不能为空")
	}
	if err := runPF(ctx, PFFlushArgs(anchor)); err != nil {
		return fmt.Errorf("清空 pf anchor %q 失败: %w", anchor, err)
	}
	return nil
}

func requireRoot(action string) error {
	if os.Geteuid() == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s需要 root 权限", platform.ErrPermissionDenied, action)
}

func runPF(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pfctl", args...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isPFPermissionError(message) {
			return fmt.Errorf("%w: pfctl: %s", platform.ErrPermissionDenied, message)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: 未找到 pfctl", platform.ErrUnsupported)
		}
		return fmt.Errorf("pfctl %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return nil
}

func runPFOutput(ctx context.Context, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pfctl", args...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isPFPermissionError(message) {
			return "", fmt.Errorf("%w: pfctl: %s", platform.ErrPermissionDenied, message)
		}
		return "", fmt.Errorf("pfctl %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return string(out), nil
}

func isPFPermissionError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "operation not permitted") ||
		strings.Contains(lower, "must be root")
}
