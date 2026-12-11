package agentgrpc

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// sendQueue serializes writes to the gRPC stream. gRPC allows only one
// concurrent Send; both the receive loop (acks) and the periodic action pusher
// write to the same stream, so every write goes through this queue.
type sendQueue struct {
	stream  agentv1.AgentControlService_ConnectServer
	mu      sync.Mutex
	sendErr error
}

func (q *sendQueue) Send(msg *agentv1.BackendMessage) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sendErr != nil {
		return q.sendErr
	}
	if err := q.stream.Send(msg); err != nil {
		q.sendErr = err
		return err
	}
	return nil
}

// Err returns the first send failure, if any.
func (q *sendQueue) Err() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.sendErr
}

// Fail records a slow-path error without writing to the stream. Connect returns
// it through slowPath.failedCh (or the next out.Err check), ending the stream
// so the Agent replays unacknowledged events.
func (q *sendQueue) Fail(err error) {
	if err == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sendErr == nil {
		q.sendErr = err
	}
}

func (s *Server) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	auth, ok := authContextFrom(stream.Context())
	if !ok {
		return status.Error(codes.Unauthenticated, "缺少 Agent Bearer 令牌")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return errors.New("Connect 首帧必须是 AgentHello")
	}
	// The first frame must claim the installation bound to the token.
	if hello.InstallationId != auth.Installation.InstallationID {
		return status.Error(codes.Unauthenticated, "Agent 安装身份不匹配")
	}
	inst := auth.Installation
	out := &sendQueue{stream: stream}
	if err := out.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{
			Welcome: &agentv1.AgentWelcome{EndpointId: inst.EndpointID, ServerTimeUnixNano: time.Now().UnixNano()},
		},
	}); err != nil {
		return err
	}
	// A restart into the new version reconnects with a fresh AgentHello, so the
	// first connection after an upgrade already confirms a restarted target
	// instead of waiting for the next heartbeat.
	s.verifyEndpointVersion(stream.Context(), inst, hello.AgentVersion)
	policyVersion, err := s.deliverPolicy(stream.Context(), out, inst)
	if err != nil {
		return err
	}
	if err := s.deliverPending(stream.Context(), out, inst, hello.Os, hello.Architecture); err != nil {
		return err
	}

	// New actions (including upgrades) can be queued while the stream is
	// established, and a policy revision can be published at any time. A
	// lightweight goroutine polls and pushes both; the stream context and this
	// defer stop it when the stream ends.
	pushCtx, stopPush := context.WithCancel(stream.Context())
	var pushWG sync.WaitGroup
	pushWG.Add(1)
	go func() {
		defer pushWG.Done()
		s.pushPending(pushCtx, out, inst, hello.Os, hello.Architecture, policyVersion)
	}()
	defer func() {
		stopPush()
		pushWG.Wait()
	}()

	// 收包放在独立 goroutine：慢路径失败时主循环要能立即返回，而不是等
	// Agent 下一条消息。recvDone 在 Connect 返回时关闭，避免测试中泄漏。
	type recvResult struct {
		msg *agentv1.AgentMessage
		err error
	}
	recvCh := make(chan recvResult)
	recvDone := make(chan struct{})
	defer close(recvDone)
	go func() {
		for {
			msg, err := stream.Recv()
			select {
			case recvCh <- recvResult{msg: msg, err: err}:
			case <-recvDone:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	// 事件与资产快照分两条慢路径：快照可重建、下轮发现会重发，不能被
	// 事件队列拥堵拖成断流；两条路径各自有独立的条数与字节预算。
	slowEvents := newSlowPath(s.logger, out, s.slowEnqueueWait)
	if s.slowJobTimeout > 0 {
		slowEvents.jobTimeout = s.slowJobTimeout
	}
	if s.slowQueueBytes > 0 {
		slowEvents.byteLimit = s.slowQueueBytes
	}
	slowEvents.start(stream.Context())
	defer slowEvents.stop()
	slowAssets := newSlowPath(s.logger, out, s.slowEnqueueWait)
	if s.slowJobTimeout > 0 {
		slowAssets.jobTimeout = s.slowJobTimeout
	}
	if s.slowQueueBytes > 0 {
		slowAssets.byteLimit = s.slowQueueBytes
	}
	slowAssets.start(stream.Context())
	defer slowAssets.stop()

	lastRevocationCheck := time.Now()
	for {
		select {
		case <-slowEvents.failedCh():
			return slowEvents.err()
		case <-slowAssets.failedCh():
			return slowAssets.err()
		case res := <-recvCh:
			if res.err != nil {
				if sendErr := out.Err(); sendErr != nil {
					return sendErr
				}
				if errors.Is(res.err, io.EOF) {
					// EOF 前等待已入队事件处理完，保持“同一连接内事件先落库
					// 再结束”的原有语义；worker 失败会通过 wait 立即返回。
					// 资产快照随后排空，失败同样结束流。
					if err := slowEvents.wait(stream.Context()); err != nil {
						return err
					}
					return slowAssets.wait(stream.Context())
				}
				return res.err
			}
			msg := res.msg
			if sendErr := out.Err(); sendErr != nil {
				return sendErr
			}
			if time.Since(lastRevocationCheck) >= revocationCheckInterval {
				if _, err := s.inventory.GetAgentInstallationByToken(stream.Context(), auth.TokenHash); err != nil {
					return status.Error(codes.Unauthenticated, "Agent 令牌已撤销")
				}
				lastRevocationCheck = time.Now()
			}
			switch body := msg.GetBody().(type) {
			case *agentv1.AgentMessage_Heartbeat:
				if err := s.handleHeartbeat(stream.Context(), inst, hello, body.Heartbeat); err != nil {
					return err
				}
				if err := out.Send(&agentv1.BackendMessage{
					Body: &agentv1.BackendMessage_HeartbeatAck{
						HeartbeatAck: &agentv1.AgentHeartbeatAck{
							ObservedAtUnixNano: body.Heartbeat.GetObservedAtUnixNano(),
							ServerTimeUnixNano: time.Now().UnixNano(),
						},
					},
				}); err != nil {
					return err
				}
			case *agentv1.AgentMessage_Events:
				if err := slowEvents.enqueue(stream.Context(), streamJob{
					kind:  "events",
					bytes: int64(proto.Size(body.Events)),
					run: func(ctx context.Context) error {
						return s.handleEvents(ctx, out, inst, hello, body.Events)
					},
				}); err != nil {
					return err
				}
			case *agentv1.AgentMessage_Capabilities:
				if err := s.handleCapabilities(stream.Context(), inst, body.Capabilities); err != nil {
					return err
				}
			case *agentv1.AgentMessage_AssetSnapshot:
				if !slowAssets.tryEnqueue(streamJob{
					kind:  "asset_snapshot",
					bytes: int64(proto.Size(body.AssetSnapshot)),
					run: func(ctx context.Context) error {
						return s.handleAssetSnapshot(ctx, inst, body.AssetSnapshot)
					},
				}) {
					s.logger.Warn("资产快照队列已满，已丢弃本轮快照（下轮发现会重发）",
						"endpoint_id", inst.EndpointID,
						"agent_product", body.AssetSnapshot.GetAgentProduct())
				}
			case *agentv1.AgentMessage_ActionResult:
				if err := s.handleActionResult(stream.Context(), inst, body.ActionResult); err != nil {
					return err
				}
			case *agentv1.AgentMessage_UpgradeResult:
				if err := s.handleUpgradeResult(stream.Context(), inst, body.UpgradeResult); err != nil {
					return err
				}
			case *agentv1.AgentMessage_EgressReport:
				if err := s.handleEgressReport(stream.Context(), inst, body.EgressReport); err != nil {
					return err
				}
			}
		}
	}
}
