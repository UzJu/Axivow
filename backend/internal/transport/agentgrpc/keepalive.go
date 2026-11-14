package agentgrpc

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

// KeepaliveMinTime must not exceed the Agent's client keepalive interval
// (agent/internal/app keepaliveParams: max(10s, heartbeat), default 30s).
// gRPC's default EnforcementPolicy MinTime is 5 minutes; a 30s client ping
// would then be answered with GOAWAY(ENHANCE_YOUR_CALM) and every Agent would
// reconnect in a loop. PermitWithoutStream keeps pings legal while the Agent is
// briefly between streams during reconnect.
const KeepaliveMinTime = 10 * time.Second

// KeepaliveEnforcement returns the server enforcement policy the Agent keepalive
// contract requires.
func KeepaliveEnforcement() keepalive.EnforcementPolicy {
	return keepalive.EnforcementPolicy{MinTime: KeepaliveMinTime, PermitWithoutStream: true}
}

// KeepaliveServerOption builds the grpc.ServerOption for the policy above.
// The Backend API server must add it to grpc.NewServer (backend/internal/app
// grpcOpts); until it is wired, Agents with 30s keepalive degrade to frequent
// reconnects (bounded by backoff).
func KeepaliveServerOption() grpc.ServerOption {
	return grpc.KeepaliveEnforcementPolicy(KeepaliveEnforcement())
}
