package agentgrpc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// slowTestStore 只实现 Connect 慢路径用到的运行时方法；其余方法嵌入 nil 接口。
type slowTestStore struct {
	runtime.Store
	started   chan struct{}
	release   chan struct{}
	onceStart sync.Once
	ingestErr error
	mu        sync.Mutex
	ingested  []string
}

func (s *slowTestStore) PendingActionsForEndpoint(context.Context, string, string) ([]runtime.Action, error) {
	return nil, nil
}

func (s *slowTestStore) IngestEvents(ctx context.Context, _ string, events []runtime.Event) (int, error) {
	s.onceStart.Do(func() { close(s.started) })
	select {
	case <-s.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if s.ingestErr != nil {
		return 0, s.ingestErr
	}
	s.mu.Lock()
	for _, e := range events {
		s.ingested = append(s.ingested, e.EventID)
	}
	s.mu.Unlock()
	return len(events), nil
}

// heartbeatTestStore 提供 token 查询与心跳落库，两者都不触库。
type heartbeatTestStore struct {
	*tokenStore
	mu    sync.Mutex
	count int
}

func (s *heartbeatTestStore) RecordHeartbeat(context.Context, string, string, inventory.EndpointHeartbeat) error {
	s.mu.Lock()
	s.count++
	s.mu.Unlock()
	return nil
}

func (s *heartbeatTestStore) heartbeats() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

func newSlowPathServer(rt runtime.Store) (*Server, *heartbeatTestStore) {
	return newSlowPathServerWithAssets(rt, nil)
}

func newSlowPathServerWithAssets(rt runtime.Store, assets inventory.AssetStore) (*Server, *heartbeatTestStore) {
	inv := &heartbeatTestStore{tokenStore: &tokenStore{inst: inventory.AgentInstallation{
		InstallationID: "inst-1",
		OrganizationID: "org-1",
		EndpointID:     "ep-1",
	}}}
	srv := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), inv, assets, nil, rt, nil)
	return srv, inv
}

func helloMessage() *agentv1.AgentMessage {
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
		InstallationId: "inst-1",
		AgentVersion:   "0.8.42",
		Os:             "linux",
		Architecture:   "amd64",
	}}}
}

func eventBatchMessage(ids ...string) *agentv1.AgentMessage {
	batch := &agentv1.RuntimeEventBatch{}
	for i, id := range ids {
		batch.Events = append(batch.Events, &agentv1.RuntimeEvent{
			EventId:            id,
			Sequence:           uint64(i + 1),
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}}
}

func heartbeatMessage() *agentv1.AgentMessage {
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{Heartbeat: &agentv1.AgentHeartbeat{
		ObservedAtUnixNano: 42,
	}}}
}

func waitForFrames(t *testing.T, stream *fakeStream, cond func([]*agentv1.BackendMessage) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond(stream.sentFrames()) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待期望帧超时，已发送 %d 帧", len(stream.sentFrames()))
}

func TestConnectAcksHeartbeatWhileIngestBlocked(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	srv, inv := newSlowPathServer(rt)
	stream := &fakeStream{
		ctx:      authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{helloMessage(), eventBatchMessage("e1"), heartbeatMessage()},
	}

	done := make(chan error, 1)
	go func() { done <- srv.Connect(stream) }()

	select {
	case <-rt.started:
	case <-time.After(2 * time.Second):
		t.Fatal("IngestEvents 未开始")
	}
	waitForFrames(t, stream, func(frames []*agentv1.BackendMessage) bool {
		for _, f := range frames {
			if f.GetHeartbeatAck() != nil {
				return true
			}
		}
		return false
	})
	if got := inv.heartbeats(); got != 1 {
		t.Fatalf("心跳落库次数 = %d，期望 1", got)
	}

	close(rt.release)
	waitForFrames(t, stream, func(frames []*agentv1.BackendMessage) bool {
		for _, f := range frames {
			if a := f.GetAck(); a != nil && a.GetAcknowledgedThroughSequence() == 1 {
				return true
			}
		}
		return false
	})
	if err := <-done; err != nil {
		t.Fatalf("Connect 返回 %v，期望 nil", err)
	}
}

func TestConnectStopsWhenSlowPathFails(t *testing.T) {
	rt := &slowTestStore{
		started:   make(chan struct{}),
		release:   make(chan struct{}),
		ingestErr: errors.New("db down"),
	}
	close(rt.release) // 不阻塞入库，但返回错误
	srv, _ := newSlowPathServer(rt)
	stream := &fakeStream{
		ctx:      authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{helloMessage(), eventBatchMessage("e1")},
	}

	// 收包循环在 EOF 前会等待慢路径排空；worker 失败时立即返回该错误，
	// 不依赖 Agent 再发下一条消息。
	err := srv.Connect(stream)
	if err == nil || !strings.Contains(err.Error(), "db down") {
		t.Fatalf("Connect 返回 %v，期望包含 db down", err)
	}
}

func TestConnectPreservesSlowPathOrder(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	close(rt.release)
	srv, _ := newSlowPathServer(rt)
	stream := &fakeStream{
		ctx: authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{
			helloMessage(),
			eventBatchMessage("e1"),
			eventBatchMessage("e2"),
		},
	}
	if err := srv.Connect(stream); err != nil {
		t.Fatalf("Connect 返回 %v", err)
	}
	// EOF 时 Connect 已等待慢路径排空，这里可以直接断言。
	rt.mu.Lock()
	got := append([]string(nil), rt.ingested...)
	rt.mu.Unlock()
	if len(got) != 2 || got[0] != "e1" || got[1] != "e2" {
		t.Fatalf("处理顺序 = %v，期望 [e1 e2]", got)
	}
}

func TestConnectRejectsFloodWhenSlowQueueFull(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	srv, _ := newSlowPathServer(rt)
	srv.slowEnqueueWait = 20 * time.Millisecond

	incoming := []*agentv1.AgentMessage{helloMessage()}
	// worker 会先取走 1 条，队列还能放 slowPathQueueDepth 条；再多 1 条才会阻塞。
	for i := 0; i < slowPathQueueDepth+2; i++ {
		incoming = append(incoming, eventBatchMessage(string(rune('a'+i))))
	}
	stream := &fakeStream{ctx: authenticatedContext(t, srv, "tok-1"), incoming: incoming}

	err := srv.Connect(stream)
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("Connect 返回 %v，期望 ResourceExhausted", err)
	}
	close(rt.release)
}

// 入库永久挂起（锁等待且不响应取消以外的信号）时，慢路径任务超时必须断流，
// 让 Agent 重连重放，而不是让未确认窗口一直占满、心跳 ACK 盖住看门狗。
func TestConnectAbortsHungSlowPath(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	srv, _ := newSlowPathServer(rt)
	srv.slowJobTimeout = 50 * time.Millisecond
	stream := &fakeStream{
		ctx:      authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{helloMessage(), eventBatchMessage("e1")},
	}

	start := time.Now()
	err := srv.Connect(stream)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("Connect 返回 %v，期望包含 deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("挂起任务未按超时中断，耗时 %s", elapsed)
	}
}

// largeEventBatchMessage 构造单条带指定负载的事件批次，用于验证字节预算。
func largeEventBatchMessage(payloadBytes int) *agentv1.AgentMessage {
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: &agentv1.RuntimeEventBatch{
		Events: []*agentv1.RuntimeEvent{{
			EventId:           "big",
			Sequence:          1,
			NativePayloadJson: make([]byte, payloadBytes),
		}},
	}}}
}

// 队列字节预算满时必须在等待上限内断流，而不是按条数继续堆积大快照。
func TestConnectRejectsSlowQueueOverByteBudget(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	srv, _ := newSlowPathServer(rt)
	srv.slowQueueBytes = 1 << 20
	srv.slowEnqueueWait = 20 * time.Millisecond
	incoming := []*agentv1.AgentMessage{helloMessage()}
	for i := 0; i < 4; i++ {
		incoming = append(incoming, largeEventBatchMessage(400<<10))
	}
	stream := &fakeStream{ctx: authenticatedContext(t, srv, "tok-1"), incoming: incoming}

	err := srv.Connect(stream)
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("Connect 返回 %v，期望 ResourceExhausted", err)
	}
	close(rt.release)
}

// TestSlowPathTryEnqueueDropsWhenFull 锁定快照队列的背压语义：
// 队列满时 tryEnqueue 立即返回 false，不阻塞收包循环、不结束控制流。
func TestSlowPathTryEnqueueDropsWhenFull(t *testing.T) {
	p := newSlowPath(slog.New(slog.NewTextHandler(io.Discard, nil)), &sendQueue{}, time.Second)
	for i := 0; i < slowPathQueueDepth; i++ {
		if !p.tryEnqueue(streamJob{kind: "asset_snapshot", run: func(context.Context) error { return nil }}) {
			t.Fatalf("第 %d 次入队应成功", i+1)
		}
	}
	if p.tryEnqueue(streamJob{kind: "asset_snapshot", run: func(context.Context) error { return nil }}) {
		t.Fatal("队列已满时 tryEnqueue 必须返回 false")
	}
	p.stop()
}

// 单个任务超过字节上限但队列为空时仍应允许，避免超大快照被永久拒绝。
func TestConnectAllowsSingleOversizedJobWhenQueueEmpty(t *testing.T) {
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	close(rt.release)
	srv, _ := newSlowPathServer(rt)
	srv.slowQueueBytes = 1 << 20
	stream := &fakeStream{
		ctx:      authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{helloMessage(), largeEventBatchMessage(2 << 20)},
	}

	if err := srv.Connect(stream); err != nil {
		t.Fatalf("Connect 返回 %v，期望 nil", err)
	}
	rt.mu.Lock()
	got := len(rt.ingested)
	rt.mu.Unlock()
	if got != 1 {
		t.Fatalf("入库事件数 = %d，期望 1", got)
	}
}

// syncBuffer 串行化并发日志写入，供 Connect 测试断言 WARN 输出。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// blockableAssetStore 只实现 ApplyAssetSnapshot；其余方法嵌入 nil 接口。
// release 关闭前调用会阻塞，err 非空时模拟写库失败。
type blockableAssetStore struct {
	inventory.AssetStore
	started chan struct{}
	release chan struct{}
	once    sync.Once
	err     error
}

func (s *blockableAssetStore) ApplyAssetSnapshot(ctx context.Context, _, _ string, _ inventory.AssetSnapshotWrite) error {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.err
}

func assetSnapshotMessage(product string) *agentv1.AgentMessage {
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: &agentv1.AssetSnapshot{
		AgentProduct:       product,
		ObservedAtUnixNano: time.Now().UnixNano(),
	}}}
}

// 快照队列满时必须丢弃并继续服务：Connect 返回 nil，而不是像事件队列那样
// 以 ResourceExhausted 断流；丢弃同时记录 WARN。
func TestConnectDropsAssetSnapshotWhenQueueFull(t *testing.T) {
	assets := &blockableAssetStore{started: make(chan struct{}), release: make(chan struct{})}
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	close(rt.release)
	srv, _ := newSlowPathServerWithAssets(rt, assets)
	var logs syncBuffer
	srv.logger = slog.New(slog.NewTextHandler(&logs, nil))

	incoming := []*agentv1.AgentMessage{helloMessage()}
	// worker 先取走 1 条并阻塞，队列再放 slowPathQueueDepth 条；再多 1 条被丢弃。
	for i := 0; i < slowPathQueueDepth+2; i++ {
		incoming = append(incoming, assetSnapshotMessage("claude-code"))
	}
	stream := &fakeStream{ctx: authenticatedContext(t, srv, "tok-1"), incoming: incoming}

	done := make(chan error, 1)
	go func() { done <- srv.Connect(stream) }()

	select {
	case <-assets.started:
	case <-time.After(2 * time.Second):
		t.Fatal("ApplyAssetSnapshot 未开始")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(logs.String(), "资产快照队列已满") {
		if time.Now().After(deadline) {
			t.Fatalf("未记录快照丢弃 WARN，日志：%s", logs.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
	// 丢弃后收包循环继续；Connect 此时仍阻塞在 EOF 排空，不应提前返回。
	select {
	case err := <-done:
		t.Fatalf("快照队列满时 Connect 提前返回 %v，期望继续服务", err)
	default:
	}
	close(assets.release)
	if err := <-done; err != nil {
		t.Fatalf("Connect 返回 %v，期望 nil（快照丢弃不应断流）", err)
	}
}

// 快照 worker 的处理错误（如 DB 失败）仍然结束流，只有“队列满”才丢弃。
func TestConnectStopsWhenAssetSnapshotWorkerFails(t *testing.T) {
	assets := &blockableAssetStore{
		started: make(chan struct{}),
		release: make(chan struct{}),
		err:     errors.New("snapshot db down"),
	}
	close(assets.release)
	rt := &slowTestStore{started: make(chan struct{}), release: make(chan struct{})}
	close(rt.release)
	srv, _ := newSlowPathServerWithAssets(rt, assets)
	stream := &fakeStream{
		ctx:      authenticatedContext(t, srv, "tok-1"),
		incoming: []*agentv1.AgentMessage{helloMessage(), assetSnapshotMessage("claude-code")},
	}

	err := srv.Connect(stream)
	if err == nil || !strings.Contains(err.Error(), "snapshot db down") {
		t.Fatalf("Connect 返回 %v，期望包含 snapshot db down", err)
	}
}
