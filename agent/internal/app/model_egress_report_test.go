package app

import (
	"context"
	"log/slog"
	"runtime"
	"testing"

	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// TestRunDiscoverySendsEgressReport 验证资产发现完成后补发一次出口状态报告。
// 出口策略在连接建立时下发，早于第一轮发现；缺了这次补发，端点在每次重启后
// 都会因为没有模型地址证据而在控制台显示"未上报"。
func TestRunDiscoverySendsEgressReport(t *testing.T) {
	adapterStub := &cancelAwareAdapter{id: "test-product"}
	app := newDiscoveryShutdownApp(t, adapterStub)
	app.egressManager = modelegress.NewManager(nil)
	client := transport.NewClient(slog.New(slog.DiscardHandler), nil, nil, "inst", "v", runtime.GOOS, runtime.GOARCH)
	app.client = client

	var reports []*agentv1.EgressReport
	prev := sendEgressFrame
	sendEgressFrame = func(_ *transport.Client, report *agentv1.EgressReport) {
		reports = append(reports, report)
	}
	t.Cleanup(func() { sendEgressFrame = prev })

	app.runDiscovery(context.Background(), client)

	if len(reports) != 1 {
		t.Fatalf("runDiscovery 应补发一次 EgressReport，实际 %d 次", len(reports))
	}
	// 未应用平台策略时 Agent 不伪造来源；后端把空值归一为 none。
	if got := reports[0].GetPolicySource(); got != "" && got != "none" {
		t.Fatalf("未应用平台策略时 policy_source = %q，期望空或 none", got)
	}
	if reports[0].GetHasEgressPolicy() {
		t.Fatal("未收到 egress 段时不得声称已下发")
	}
}
