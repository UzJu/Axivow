package platform

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func newCollectingEmitter(t *testing.T) (*boundedEmitter, func() []Evidence) {
	t.Helper()
	var mu sync.Mutex
	var events []Evidence
	emitter := newBoundedEmitter(func(event Evidence) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}, defaultEvidenceBuffer)
	return emitter, func() []Evidence {
		mu.Lock()
		defer mu.Unlock()
		out := make([]Evidence, len(events))
		copy(out, events)
		return out
	}
}

func TestBatchSnapshotEnqueuesLargeBurst(t *testing.T) {
	t.Run("process", func(t *testing.T) {
		processes := make([]Process, 1000)
		for index := range processes {
			processes[index] = Process{PID: index + 1, PPID: 1, Name: fmt.Sprintf("proc-%d", index+1)}
		}
		emitter, collected := newCollectingEmitter(t)
		collector := &collector{emitter: emitter}
		start := time.Now()
		collector.collectProcesses(context.Background(), &fakeProbe{processes: processes})
		elapsed := time.Since(start)
		emitter.close()

		if elapsed > 2*defaultBatchWait+time.Second {
			t.Errorf("单轮批量投递耗时过长: %s", elapsed)
		}
		if got := len(filterKind(collected(), EvidenceKindProcess)); got != 1000 {
			t.Errorf("瞬时大批量进程应全部入队，实际 %d/1000", got)
		}
		if dropped := emitter.dropped.Load(); dropped != 0 {
			t.Errorf("消费端及时排空时不应丢弃，实际 dropped=%d", dropped)
		}
	})

	t.Run("socket", func(t *testing.T) {
		sockets := make([]Socket, 1000)
		for index := range sockets {
			sockets[index] = Socket{
				Protocol:   "tcp",
				LocalAddr:  fmt.Sprintf("127.0.0.1:%d", 10000+index),
				RemoteAddr: fmt.Sprintf("93.184.216.34:%d", 443+index),
				State:      "ESTABLISHED",
				PID:        42,
			}
		}
		emitter, collected := newCollectingEmitter(t)
		collector := &collector{emitter: emitter}
		start := time.Now()
		collector.collectSockets(context.Background(), &fakeProbe{sockets: sockets})
		elapsed := time.Since(start)
		emitter.close()

		if elapsed > 2*defaultBatchWait+time.Second {
			t.Errorf("单轮批量投递耗时过长: %s", elapsed)
		}
		if got := len(filterKind(collected(), EvidenceKindSocket)); got != 1000 {
			t.Errorf("瞬时大批量连接应全部入队，实际 %d/1000", got)
		}
		if dropped := emitter.dropped.Load(); dropped != 0 {
			t.Errorf("消费端及时排空时不应丢弃，实际 dropped=%d", dropped)
		}
	})
}

func TestBatchSnapshotSlowConsumerBoundedAndRetried(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var mu sync.Mutex
	var events []Evidence
	emitter := newBoundedEmitter(func(event Evidence) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}, 8)

	// 占住消费端，使队列在整轮投递期间保持满载。
	emitter.send(Evidence{Kind: EvidenceKindCoverage})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理")
	}

	sockets := make([]Socket, 100)
	for index := range sockets {
		sockets[index] = Socket{
			Protocol:   "tcp",
			LocalAddr:  fmt.Sprintf("127.0.0.1:%d", 20000+index),
			RemoteAddr: "93.184.216.34:443",
			State:      "ESTABLISHED",
			PID:        42,
		}
	}
	probe := &fakeProbe{sockets: sockets}
	collector := &collector{emitter: emitter}

	start := time.Now()
	collector.collectSockets(context.Background(), probe)
	elapsed := time.Since(start)
	if elapsed > defaultBatchWait+time.Second {
		t.Errorf("慢消费端下整轮等待未受上界限制: %s", elapsed)
	}
	if dropped := emitter.dropped.Load(); dropped != uint64(len(sockets)-8) {
		t.Errorf("应有 %d 条因预算耗尽被丢弃，实际 dropped=%d", len(sockets)-8, dropped)
	}

	// 解除阻塞后下一轮应重试且不重复上报已成功项。
	close(release)
	deadline := time.Now().Add(time.Second)
	for len(emitter.queue) > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	collector.collectSockets(context.Background(), probe)
	emitter.close()

	mu.Lock()
	got := append([]Evidence(nil), events...)
	mu.Unlock()
	seen := make(map[string]int)
	for _, event := range got {
		if event.Kind != EvidenceKindSocket || event.Socket == nil {
			continue
		}
		seen[socketKey(*event.Socket)]++
	}
	if len(seen) != len(sockets) {
		t.Errorf("重试后应上报全部 %d 条连接，实际 %d 条", len(sockets), len(seen))
	}
	for key, count := range seen {
		if count != 1 {
			t.Errorf("连接 %s 被重复上报 %d 次", key, count)
		}
	}
	if dropped := emitter.dropped.Load(); dropped != uint64(len(sockets)-8) {
		t.Errorf("重试不应新增丢弃，实际 dropped=%d", dropped)
	}
}

func TestBatchSnapshotRespectsCancellation(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	emitter := newBoundedEmitter(func(Evidence) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}, 4)
	defer func() {
		close(release)
		emitter.close()
	}()

	emitter.send(Evidence{Kind: EvidenceKindCoverage})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理")
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	processes := make([]Process, 100)
	for index := range processes {
		processes[index] = Process{PID: index + 1, PPID: 1, Name: fmt.Sprintf("proc-%d", index+1)}
	}
	collector := &collector{emitter: emitter}
	start := time.Now()
	collector.collectProcesses(ctx, &fakeProbe{processes: processes})
	elapsed := time.Since(start)

	if elapsed > defaultBatchWait/2+200*time.Millisecond {
		t.Errorf("取消后应立即停止等待，实际耗时 %s", elapsed)
	}
	if dropped := emitter.dropped.Load(); dropped != uint64(len(processes)-4) {
		t.Errorf("取消后剩余条目应计入丢弃，实际 dropped=%d", dropped)
	}
}

// TestSendBatchCanceledContextDoesNotEnqueue：ctx 已取消时即使队列有空位也不得
// 入队，剩余条目全部计入 dropped。
func TestSendBatchCanceledContextDoesNotEnqueue(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	emitter := newBoundedEmitter(func(Evidence) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}, 4)
	defer func() {
		close(release)
		emitter.close()
	}()

	emitter.send(Evidence{Kind: EvidenceKindCoverage})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	items := []Evidence{
		{Kind: EvidenceKindProcess},
		{Kind: EvidenceKindProcess},
		{Kind: EvidenceKindProcess},
	}
	sent := emitter.sendBatch(ctx, items, defaultBatchWait)
	for index, ok := range sent {
		if ok {
			t.Errorf("ctx 已取消时 sendBatch[%d] 不应入队", index)
		}
	}
	if dropped := emitter.dropped.Load(); dropped != uint64(len(items)) {
		t.Errorf("ctx 已取消时剩余条目应计入丢弃，期望 %d，实际 %d", len(items), dropped)
	}
	if got := len(emitter.queue); got != 0 {
		t.Errorf("ctx 已取消时队列不应新增条目，实际 %d", got)
	}
}

func TestBatchSnapshotCloseDuringSendDoesNotPanicOrHang(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	emitter := newBoundedEmitter(func(Evidence) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}, 2)
	emitter.send(Evidence{Kind: EvidenceKindCoverage})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理")
	}

	sockets := make([]Socket, 100)
	for index := range sockets {
		sockets[index] = Socket{Protocol: "tcp", LocalAddr: fmt.Sprintf("127.0.0.1:%d", 30000+index), PID: 42}
	}
	collector := &collector{emitter: emitter}
	collectDone := make(chan struct{})
	go func() {
		defer close(collectDone)
		collector.collectSockets(context.Background(), &fakeProbe{sockets: sockets})
	}()
	time.Sleep(20 * time.Millisecond)

	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		emitter.close()
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)

	for name, done := range map[string]chan struct{}{"collectSockets": collectDone, "emitter.close": closeDone} {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s 在关闭期间挂起", name)
		}
	}
	if dropped := emitter.dropped.Load(); dropped == 0 {
		t.Error("关闭中止批量投递时应计入丢弃")
	}

	// 关闭后继续投递只能丢弃，不得 panic。
	before := emitter.dropped.Load()
	if emitter.send(Evidence{Kind: EvidenceKindProcess}) {
		t.Error("关闭后 send 应返回 false")
	}
	batch := []Evidence{{Kind: EvidenceKindProcess}, {Kind: EvidenceKindProcess}, {Kind: EvidenceKindProcess}}
	sent := emitter.sendBatch(context.Background(), batch, defaultBatchWait)
	for index, ok := range sent {
		if ok {
			t.Errorf("关闭后 sendBatch[%d] 应返回 false", index)
		}
	}
	if got := emitter.dropped.Load(); got != before+4 {
		t.Errorf("关闭后投递应计入丢弃，期望 +4，实际 +%d", got-before)
	}
}

func TestClosedEmitterReportsDroppedCoverage(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var mu sync.Mutex
	var events []Evidence
	emitter := newBoundedEmitter(func(event Evidence) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		if event.Kind == EvidenceKindProcess {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
	}, 2)

	emitter.send(Evidence{Kind: EvidenceKindProcess})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理")
	}
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	emitter.send(Evidence{Kind: EvidenceKindProcess}) // 队列满，丢弃 1 条
	if dropped := emitter.dropped.Load(); dropped != 1 {
		t.Fatalf("期望丢弃 1 条，实际 %d", dropped)
	}
	close(release)
	emitter.close()

	mu.Lock()
	got := append([]Evidence(nil), events...)
	mu.Unlock()
	found := false
	for _, event := range got {
		if event.Kind != EvidenceKindCoverage || event.Coverage == nil {
			continue
		}
		for _, field := range event.Coverage.Fields {
			if field.Path == "collector.dropped" {
				found = true
				if !strings.Contains(field.Reason, "丢弃 1 条") {
					t.Errorf("丢弃缺口说明异常: %s", field.Reason)
				}
			}
		}
	}
	if !found {
		t.Error("关闭时应上报 collector.dropped 覆盖缺口")
	}
}

func TestFileNotificationsRemainNonBlocking(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	probe := &fakeProbe{}
	closer, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: -1,
		SocketInterval:  -1,
		FileReconcile:   50 * time.Millisecond,
		Roots:           []string{t.TempDir()},
	}, func(Evidence) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	})
	if err != nil {
		t.Fatalf("启动采集失败: %v", err)
	}
	defer func() {
		close(release)
		closer.Close()
	}()
	if probe.watcher == nil {
		t.Fatal("未启动文件观察")
	}

	// 第一条通知被消费端取走后阻塞在 emit，后续通知必须立即返回并丢弃。
	probe.watcher.onChange(FileEvent{PathHash: "sha256:first", Operation: FileWrite})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("消费端未开始处理文件通知")
	}

	done := make(chan struct{})
	var elapsed time.Duration
	go func() {
		defer close(done)
		start := time.Now()
		for index := 0; index < 400; index++ {
			probe.watcher.onChange(FileEvent{PathHash: fmt.Sprintf("sha256:%d", index), Operation: FileWrite})
		}
		elapsed = time.Since(start)
	}()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("文件通知被慢消费端阻塞")
	}
	if elapsed > 200*time.Millisecond {
		t.Errorf("文件通知应非阻塞，实际耗时 %s", elapsed)
	}
	if dropped := closer.(*collector).Dropped(); dropped == 0 {
		t.Error("慢消费端下文件通知应计入丢弃")
	}
}
