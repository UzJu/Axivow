package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/egress"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	egressApplyTimeout   = 20 * time.Second
	egressRestoreTimeout = 15 * time.Second
	egressResolveTimeout = 5 * time.Second
	egressCommentBackend = "axivow:backend"
)

// applyEgress applies runtime.egress OS firewall rules when enabled and returns a
// restore function for shutdown. It never fails Agent startup: every failure is
// logged and reported as a coverage gap, and no success is fabricated.
//
// Known limitation: the Agent does not watch the YAML file for changes, so hot
// reload is limited to the startup apply plus the shutdown restore. Default-deny
// only protects IPs resolved from backend.grpc_addr / backend.endpoint; operators
// must add explicit DNS (port 53) allow rules when the backend hostname needs to
// be re-resolved after the rules are applied.
func (a *App) applyEgress(ctx context.Context, client *transport.Client) (restore func()) {
	restore = func() {}
	applier := a.egressApplier()
	spec := a.config.Runtime.Egress.Spec()
	if !spec.Enabled {
		a.cleanupStaleEgress(applier)
		return restore
	}
	protected, err := a.egressProtectedEndpoints(spec, ctx)
	if err != nil {
		a.reportEgressFailure(client, egress.Plan{}, err)
		return restore
	}
	plan, err := egress.Compile(spec, protected)
	if err != nil {
		a.reportEgressFailure(client, egress.Plan{}, err)
		return restore
	}
	if plan.DefaultAction == egress.ActionDeny {
		a.logger.Warn("runtime.egress.default_action=deny 不自动放行 DNS；backend 使用域名时请自行添加 53 端口 allow 规则，否则规则生效后无法重新解析域名")
	}
	applyCtx, cancel := context.WithTimeout(ctx, egressApplyTimeout)
	result, err := applier.ApplyRules(applyCtx, modelegress.RuleSet{
		Source:        modelegress.SourceYAML,
		DefaultAction: plan.DefaultAction,
		Rules:         plan.Rules,
		Revision:      "local-yaml",
	})
	cancel()
	if err != nil {
		a.reportEgressFailure(client, plan, err)
		return restore
	}
	a.logger.Info("系统出口规则已应用（Hook 绕过时仍按系统规则阻断）",
		"os", result.OS, "target", result.Target, "rules", result.RuleCount,
		"default_action", string(plan.DefaultAction))
	return func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), egressRestoreTimeout)
		defer cancel()
		if err := applier.RevertRules(restoreCtx, modelegress.SourceYAML); err != nil {
			a.logger.Error("恢复系统出口规则失败", "error", err)
			a.reportEgressFailure(client, egress.Plan{}, fmt.Errorf("恢复系统出口规则失败: %w", err))
			return
		}
		a.logger.Info("系统出口规则已恢复（仅本地 YAML 链）")
	}
}

// newEgressExecutor 可在测试中替换，避免离线/停机路径触碰真实防火墙。
var newEgressExecutor = egress.NewExecutor

// egressApplier returns the shared coordinator. The model manager owns it in
// daemon mode; offline mode creates a standalone coordinator for YAML only.
func (a *App) egressApplier() modelegress.IPRuleApplier {
	if a.egressManager != nil {
		return a.egressManager
	}
	return modelegress.NewCoordinator(newEgressExecutor(), a.egressStatePath())
}

func (a *App) egressStatePath() string {
	return modelegress.StatePathForDir(filepath.Dir(a.config.PolicyCachePath()))
}

// cleanupStaleEgress removes only the YAML source when egress is disabled. The
// model source belongs to platform policy and must not be deleted here.
func (a *App) cleanupStaleEgress(applier modelegress.IPRuleApplier) {
	ctx, cancel := context.WithTimeout(context.Background(), egressRestoreTimeout)
	defer cancel()
	if err := applier.RevertRules(ctx, modelegress.SourceYAML); err != nil {
		// 非 root/非管理员进程不可能留下系统规则；显式忽略权限与不支持错误，
		// 避免开发机上每次启动都误报清理失败。
		if errors.Is(err, platform.ErrUnsupported) || errors.Is(err, platform.ErrPermissionDenied) {
			return
		}
		a.logger.Warn("清理遗留系统出口规则失败", "error", err)
		return
	}
	a.logger.Info("runtime.egress.enabled=false，未施加系统出口规则")
}

// egressProtectedEndpoints resolves the Agent's own backend addresses into
// explicit allow rules so default_action=deny cannot lock the Agent out. Model
// endpoints are not part of the Agent YAML today; domain-based rules are
// unsupported and reported as such rather than pretended to be covered.
func (a *App) egressProtectedEndpoints(spec egress.Spec, parent context.Context) ([]egress.ProtectedEndpoint, error) {
	if a.config.Backend.Offline {
		return nil, nil
	}
	strict := spec.EffectiveDefaultAction() == egress.ActionDeny
	ctx, cancel := context.WithTimeout(parent, egressResolveTimeout)
	defer cancel()

	var protected []egress.ProtectedEndpoint
	// gRPC control stream: host:port from backend.grpc_addr.
	grpcEndpoints, err := protectedFromHostPort(ctx, a.config.Backend.GRPCAddr, egressCommentBackend+"-grpc")
	if err != nil {
		if strict {
			return nil, fmt.Errorf("default_action=deny 时必须保护 backend.grpc_addr: %w", err)
		}
		a.logger.Warn("无法解析 backend.grpc_addr，出口保护规则未包含该地址", "error", err)
	} else {
		protected = append(protected, grpcEndpoints...)
	}
	// HTTPS endpoint for enrollment/upload/upgrade.
	httpEndpoints, err := protectedFromURL(ctx, a.config.Backend.Endpoint, egressCommentBackend+"-http")
	if err != nil {
		if strict {
			return nil, fmt.Errorf("default_action=deny 时必须保护 backend.endpoint: %w", err)
		}
		a.logger.Warn("无法解析 backend.endpoint，出口保护规则未包含该地址", "error", err)
	} else {
		protected = append(protected, httpEndpoints...)
	}
	return protected, nil
}

func protectedFromHostPort(ctx context.Context, addr, comment string) ([]egress.ProtectedEndpoint, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("地址 %q 格式无效: %w", addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("地址 %q 端口无效", addr)
	}
	ips, err := resolveProtectedIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]egress.ProtectedEndpoint, 0, len(ips))
	for _, ip := range ips {
		out = append(out, egress.ProtectedEndpoint{
			CIDR:     ip.String(),
			Port:     port,
			Protocol: string(egress.ProtocolTCP),
			Comment:  comment,
		})
	}
	return out, nil
}

func protectedFromURL(ctx context.Context, raw, comment string) ([]egress.ProtectedEndpoint, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return nil, fmt.Errorf("URL %q 格式无效", raw)
	}
	port := 443
	if parsed.Scheme == "http" {
		port = 80
	}
	if portText := parsed.Port(); portText != "" {
		value, err := strconv.Atoi(portText)
		if err != nil || value < 1 || value > 65535 {
			return nil, fmt.Errorf("URL %q 端口无效", raw)
		}
		port = value
	}
	ips, err := resolveProtectedIPs(ctx, parsed.Hostname())
	if err != nil {
		return nil, err
	}
	out := make([]egress.ProtectedEndpoint, 0, len(ips))
	for _, ip := range ips {
		out = append(out, egress.ProtectedEndpoint{
			CIDR:     ip.String(),
			Port:     port,
			Protocol: string(egress.ProtocolTCP),
			Comment:  comment,
		})
	}
	return out, nil
}

// resolveProtectedIPs resolves the Agent's own backend host. A literal IP is
// used as-is; a hostname is resolved once at apply time and stored as an IP
// rule. Domain rules themselves remain unsupported.
func resolveProtectedIPs(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return nil, errors.New("主机名为空")
	}
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("解析主机 %q 失败: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("主机 %q 没有可用的 IP 地址", host)
	}
	ips := make([]net.IP, 0, len(addrs))
	seen := map[string]bool{}
	for _, addr := range addrs {
		key := addr.IP.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		ips = append(ips, addr.IP)
	}
	return ips, nil
}

// reportEgressFailure records the enforcement gap locally and, when connected,
// forwards it as a coverage-gap event. It never fabricates success and never
// stops the Agent.
func (a *App) reportEgressFailure(client *transport.Client, plan egress.Plan, cause error) {
	if cause == nil {
		return
	}
	a.logger.Error("系统出口规则未生效，Hook 绕过防护存在缺口", "error", cause, "plan", plan.Summary())
	fields := map[string]any{
		"egress_enforcement_failed": true,
		"os":                        runtime.GOOS,
		// Stable reason code for backend classification; the free-text error
		// stays in detail and never becomes the reason token.
		"reason": "egress_enforcement_failed",
		"detail": cause.Error(),
	}
	if len(plan.Rules) > 0 || plan.DefaultAction != "" {
		fields["plan"] = plan.Summary()
		fields["default_action"] = string(plan.DefaultAction)
	}
	st, err := structpb.NewStruct(fields)
	if err != nil {
		a.logger.Warn("构造出口缺口事件失败", "error", err)
		return
	}
	event := &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   st,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
	if client != nil {
		client.Enqueue(event)
		return
	}
	a.appendLocalEvent(event)
}
