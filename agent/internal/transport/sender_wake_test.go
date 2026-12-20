package transport

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// wakeRecordingStream 记录控制帧、心跳与事件批次，并通知事件发送。
type wakeRecordingStream struct {
	grpc.ClientStream
	delay      time.Duration
	mu         sync.Mutex
	control    int
	events     int
	heartbeats int
	eventsSent chan struct{}
}

func (s *wakeRecordingStream) Send(msg *agentv1.AgentMessage) error {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	s.mu.Lock()
	isEvent := false
	switch {
	case msg.GetEvents() != nil:
		s.events++
		isEvent = true
	case msg.GetHeartbeat() != nil:
		s.heartbeats++
	default:
		s.control++
	}
	s.mu.Unlock()
	if isEvent && s.eventsSent != nil {
		select {
		case s.eventsSent <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *wakeRecordingStream) Recv() (*agentv1.BackendMessage, error) { return nil, io.EOF }

func (s *wakeRecordingStream) controlCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.control
}

func (s *wakeRecordingStream) eventCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

func testControlFrame() *agentv1.AgentMessage {
	return &agentv1.AgentMessage{Body: &agentv1.AgentMessage_EgressReport{
		EgressReport: &agentv1.EgressReport{},
	}}
}

// 预算耗尽且 outbox 已空时，到达的事件 wake 必须立即发送，不能等到下一次
// 心跳；8、17、26 帧分别对应控制帧预算在第 1、2、3 轮后归零的边界。
func TestSendLoopHandlesWakeAfterBudgetExhausted(t *testing.T) {
	for _, controlFrames := range []int{outboxBurst, outboxBurst + 9, outboxBurst + 18} {
		t.Run(fmt.Sprintf("control_frames_%d", controlFrames), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sp := largeEventQueue(t, 1, 64)
				c := &Client{
					spool:     sp,
					logger:    slog.Default(),
					wake:      make(chan struct{}, 1),
					outbox:    make(chan *agentv1.AgentMessage, outboxCapacity),
					heartbeat: 30 * time.Second,
				}
				for i := 0; i < controlFrames; i++ {
					c.outbox <- testControlFrame()
				}
				stream := &wakeRecordingStream{eventsSent: make(chan struct{}, 8)}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- c.sendLoop(ctx, &streamRun{stream: stream}, 0) }()

				// 等待 sendLoop 发完预置控制帧并阻塞在预算耗尽后的内层 select。
				synctest.Wait()
				if got := stream.controlCount(); got != controlFrames {
					t.Fatalf("控制帧发送数 = %d，期望 %d", got, controlFrames)
				}
				if got := stream.eventCount(); got != 0 {
					t.Fatalf("wake 前已发送 %d 个事件批次", got)
				}

				start := time.Now()
				if err := c.Enqueue(&agentv1.RuntimeEvent{EventId: "evt-1"}); err != nil {
					t.Fatalf("Enqueue: %v", err)
				}
				select {
				case <-stream.eventsSent:
				case <-time.After(time.Second):
					t.Fatalf("预算耗尽后 wake 未及时发送事件（控制帧=%d）", controlFrames)
				}
				if elapsed := time.Since(start); elapsed != 0 {
					t.Fatalf("事件等待了 %v 虚拟时间，未在 wake 后立即发送", elapsed)
				}
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("sendLoop 返回 %v", err)
					}
				case <-time.After(time.Second):
					t.Fatal("sendLoop 未在取消后退出")
				}
			})
		})
	}
}

// 持续控制帧流量下事件上报不得被 outbox 饿死：wake 到达后必须在有限控制帧
// 预算内发送，而不是拖到下一次心跳。
func TestSendLoopFlushesEventsWithContinuousControlTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sp := largeEventQueue(t, 1, 64)
		c := &Client{
			spool:     sp,
			logger:    slog.Default(),
			wake:      make(chan struct{}, 1),
			outbox:    make(chan *agentv1.AgentMessage, outboxCapacity),
			heartbeat: 30 * time.Second,
		}
		stream := &wakeRecordingStream{
			delay:      time.Millisecond,
			eventsSent: make(chan struct{}, 8),
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- c.sendLoop(ctx, &streamRun{stream: stream}, 0) }()

		producerDone := make(chan struct{})
		go func() {
			defer close(producerDone)
			ticker := time.NewTicker(200 * time.Microsecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					select {
					case c.outbox <- testControlFrame():
					default:
					}
				}
			}
		}()

		// 让控制帧流量先建立并持续填满 outbox。
		time.Sleep(5 * time.Millisecond)
		if got := stream.controlCount(); got == 0 {
			t.Fatal("控制帧流量未开始")
		}
		if len(c.outbox) == 0 {
			t.Fatal("outbox 未形成持续积压，测试未形成压力")
		}

		start := time.Now()
		if err := c.Enqueue(&agentv1.RuntimeEvent{EventId: "evt-1"}); err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		select {
		case <-stream.eventsSent:
		case <-time.After(time.Second):
			t.Fatal("持续控制帧流量下事件未发送")
		}
		if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
			t.Fatalf("持续控制帧流量下事件延迟 %v，超过预算公平性上界", elapsed)
		}

		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("sendLoop 返回 %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("sendLoop 未在取消后退出")
		}
		<-producerDone
	})
}
