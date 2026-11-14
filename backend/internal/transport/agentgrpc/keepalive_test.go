package agentgrpc

import (
	"testing"
	"time"

	"google.golang.org/grpc"
)

func TestKeepaliveEnforcementMatchesAgentContract(t *testing.T) {
	p := KeepaliveEnforcement()
	if p.MinTime != 10*time.Second {
		t.Fatalf("MinTime = %v，期望 10s（Agent 默认 30s keepalive 不得被 GOAWAY）", p.MinTime)
	}
	if !p.PermitWithoutStream {
		t.Fatal("PermitWithoutStream 必须为 true：Agent 重连间隙的 ping 不能被拒绝")
	}
}

func TestKeepaliveServerOptionApplies(t *testing.T) {
	srv := grpc.NewServer(KeepaliveServerOption())
	if srv == nil {
		t.Fatal("grpc.NewServer 返回 nil")
	}
	srv.Stop()
}
