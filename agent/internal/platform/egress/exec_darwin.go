//go:build darwin

package egress

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/darwin"
)

// darwinAnchorBase 必须位于 pf.conf 默认引用的 com.apple/* 命名空间下。
// 父 anchor 中显式引用两条子 anchor；没有父 anchor 的 anchor 指令，pf 不会
// 递归评估子 anchor（VM 实测 Evaluations=0）。
const darwinAnchorBase = "com.apple/axivow-egress"

const darwinPFTimeout = 10 * time.Second

type darwinExecutor struct{}

func newPlatformExecutor() Executor { return darwinExecutor{} }

func darwinAnchor(chain string) string { return darwinAnchorBase + "/" + chain }

// renderDarwinParentAnchor 生成父 anchor 文本：yaml_out 与 model_out 都通过
// `anchor "<name>" all` 被引用。父 anchor 本身由 pf.conf 的 com.apple/*
// 通配符带入主规则集。
func renderDarwinParentAnchor() string {
	return "# " + RuleSetMarker + "\n" +
		"anchor \"" + ChainYAML + "\" all\n" +
		"anchor \"" + ChainModel + "\" all\n"
}

// ApplyChain 确保父 anchor 引用两条来源链，然后只装载目标来源的子 anchor。
func (darwinExecutor) ApplyChain(ctx context.Context, table string, chain Chain) (Result, error) {
	if !ValidChainName(chain.Name) {
		return Result{OS: runtime.GOOS, Target: table}, fmt.Errorf("出口链名 %q 无效", chain.Name)
	}
	result := Result{OS: runtime.GOOS, Target: table}
	if err := ensurePFEnabled(ctx); err != nil {
		return result, err
	}
	if err := loadDarwinParentAnchor(ctx); err != nil {
		result.RuleCount = 0
		return result, err
	}
	anchor := darwinAnchor(chain.Name)
	if len(chain.Rules) == 0 {
		if err := darwin.FlushEgress(ctx, anchor); err != nil {
			return result, err
		}
		return result, nil
	}
	rules := make([]darwin.EgressRule, 0, len(chain.Rules))
	for _, rule := range chain.Rules {
		cidr, ipv6, port, protocol, action, comment := ruleFields(rule)
		rules = append(rules, darwin.EgressRule{
			CIDR:     cidr,
			IPv6:     ipv6,
			Port:     port,
			Protocol: protocol,
			Action:   action,
			Comment:  comment,
		})
	}
	if err := darwin.ApplyEgress(ctx, anchor, rules); err != nil {
		result.RuleCount = 0
		return result, err
	}
	if err := verifyDarwinParentReferences(ctx); err != nil {
		result.RuleCount = 0
		return result, err
	}
	result.RuleCount = len(chain.Rules)
	return result, nil
}

// Apply 逐链装载；未出现在 chains 中的来源会被清空，其他来源不受影响。
func (darwinExecutor) Apply(ctx context.Context, table string, chains []Chain) (Result, error) {
	if err := validateChains(chains); err != nil {
		return Result{OS: runtime.GOOS, Target: table}, err
	}
	present := map[string]Chain{}
	for _, chain := range chains {
		present[chain.Name] = chain
	}
	result := Result{OS: runtime.GOOS, Target: table}
	for _, name := range []string{ChainYAML, ChainModel} {
		chain, ok := present[name]
		if !ok {
			chain = Chain{Name: name}
		}
		one, err := darwinExecutor{}.ApplyChain(ctx, table, chain)
		if err != nil {
			return result, err
		}
		result.RuleCount += one.RuleCount
	}
	return result, nil
}

// DeleteChain 清空单条来源子 anchor；不存在视为成功。
func (darwinExecutor) DeleteChain(ctx context.Context, table, chain string) error {
	if !ValidChainName(chain) {
		return fmt.Errorf("出口链名 %q 无效", chain)
	}
	return darwin.FlushEgress(ctx, darwinAnchor(chain))
}

// Delete 清空两条来源链、父 anchor 和旧版本单 anchor。
func (darwinExecutor) Delete(ctx context.Context, table string) error {
	var firstErr error
	anchors := []string{
		darwinAnchor(ChainYAML),
		darwinAnchor(ChainModel),
		darwinAnchorBase,
		darwin.DefaultEgressAnchor,
	}
	for _, anchor := range anchors {
		if err := darwin.FlushEgress(ctx, anchor); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// List 汇总父 anchor 的引用与子 anchor 规则；全部不存在时返回空。
func (darwinExecutor) List(ctx context.Context, table string) (string, error) {
	var b strings.Builder
	for _, anchor := range []string{darwinAnchorBase, darwinAnchor(ChainYAML), darwinAnchor(ChainModel)} {
		out, err := pfctlOutput(ctx, "-a", anchor, "-sr")
		if err != nil {
			return "", err
		}
		b.WriteString(out)
	}
	return b.String(), nil
}

// loadDarwinParentAnchor 把两条子 anchor 引用写入父 anchor，并校验写入生效。
func loadDarwinParentAnchor(ctx context.Context) error {
	file, err := os.CreateTemp("", "axivow-egress-parent-*.conf")
	if err != nil {
		return fmt.Errorf("创建 pf 父 anchor 临时文件: %w", err)
	}
	path := file.Name()
	defer os.Remove(path)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.WriteString(renderDarwinParentAnchor()); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := pfctlRun(ctx, "-a", darwinAnchorBase, "-f", path); err != nil {
		return fmt.Errorf("装载 pf 父 anchor 失败: %w", err)
	}
	return verifyDarwinParentReferences(ctx)
}

// verifyDarwinParentReferences 校验父 anchor 中确实存在两条子 anchor 引用；
// 没有引用时子 anchor 规则不会被评估，不能报告 applied。
func verifyDarwinParentReferences(ctx context.Context) error {
	out, err := pfctlOutput(ctx, "-a", darwinAnchorBase, "-sr")
	if err != nil {
		return err
	}
	for _, chain := range []string{ChainYAML, ChainModel} {
		if !strings.Contains(out, "anchor \""+chain+"\"") {
			return fmt.Errorf("pf 父 anchor 缺少对子 anchor %q 的引用，规则不会被评估", chain)
		}
	}
	return nil
}

// ensurePFEnabled 只在 pf 未启用时调用 -E，避免每次应用都递增引用计数。
func ensurePFEnabled(ctx context.Context) error {
	info, err := pfctlOutput(ctx, "-s", "info")
	if err != nil {
		return err
	}
	if strings.Contains(info, "Status: Enabled") {
		return nil
	}
	if err := pfctlRun(ctx, "-E"); err != nil {
		return fmt.Errorf("启用 pf 失败: %w", err)
	}
	return nil
}

func pfctlRun(ctx context.Context, args ...string) error {
	_, err := pfctlOutput(ctx, args...)
	return err
}

func pfctlOutput(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, darwinPFTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pfctl", args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "permission denied") || strings.Contains(lower, "must be root") {
			return "", fmt.Errorf("%w: pfctl: %s", platform.ErrPermissionDenied, text)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("%w: 未找到 pfctl", platform.ErrUnsupported)
		}
		if strings.Contains(lower, "no such file") || strings.Contains(lower, "no such") {
			return "", nil
		}
		return "", fmt.Errorf("pfctl %s: %v: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}
