package agentgrpc

import (
	"context"
	"log/slog"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A handler panic must surface as a stream error. Without this the panic
// unwinds the connection goroutine and takes the whole Backend process down,
// away from every other tenant and control stream.
func TestRecoveryStreamInterceptorTurnsPanicIntoError(t *testing.T) {
	interceptor := RecoveryStreamInterceptor(slog.Default())
	handler := func(any, grpc.ServerStream) error { panic("boom") }

	err := interceptor(nil, nil, &grpc.StreamServerInfo{FullMethod: "/axivow.agent.v1.AgentControlService/Connect"}, handler)
	if status.Code(err) != codes.Internal {
		t.Fatalf("panic 未转换为 Internal 错误: %v", err)
	}
}

func TestRecoveryUnaryInterceptorTurnsPanicIntoError(t *testing.T) {
	interceptor := RecoveryUnaryInterceptor(slog.Default())
	handler := func(context.Context, any) (any, error) { panic("boom") }

	_, err := interceptor(nil, nil, &grpc.UnaryServerInfo{FullMethod: "/axivow.agent.v1.AgentControlService/Ping"}, handler)
	if status.Code(err) != codes.Internal {
		t.Fatalf("panic 未转换为 Internal 错误: %v", err)
	}
}
