package platform

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProbe 是可编排的 Probe 实现，用于验证采集编排行为。
type fakeProbe struct {
	processes []Process
	sockets   []Socket
	procErr   error
	sockErr   error

	watcher   *fakeWatcher
	watchErr  error
	watchOpts WatchOptions
}

func (p *fakeProbe) OS() string { return "fake" }

func (p *fakeProbe) Capabilities() []Capability { return nil }

func (p *fakeProbe) EnumerateProcesses(context.Context) ([]Process, error) {
	return p.processes, p.procErr
}

func (p *fakeProbe) ListSockets(context.Context) ([]Socket, error) {
	return p.sockets, p.sockErr
}

func (p *fakeProbe) WatchFiles(_ context.Context, opts WatchOptions, onChange func(FileEvent)) (Watcher, error) {
	if p.watchErr != nil {
		return nil, p.watchErr
	}
	p.watchOpts = opts
	p.watcher = &fakeWatcher{onChange: onChange, done: make(chan struct{})}
	return p.watcher, nil
}

type fakeWatcher struct {
	onChange func(FileEvent)
	done     chan struct{}
	once     sync.Once
}

func (w *fakeWatcher) Close() error {
	w.once.Do(func() { close(w.done) })
	return nil
}

func TestStartCollectorsEmitsProcessesSocketsAndFiles(t *testing.T) {
	probe := &fakeProbe{
		processes: []Process{{PID: 123, PPID: 1, Name: "claude"}},
		sockets:   []Socket{{Protocol: "tcp", LocalAddr: "127.0.0.1:8080", PID: 123}},
	}
	evidence := make(chan Evidence, 16)
	closer, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: 20 * time.Millisecond,
		SocketInterval:  20 * time.Millisecond,
		FileReconcile:   20 * time.Millisecond,
		Roots:           []string{t.TempDir()},
	}, func(event Evidence) { evidence <- event })
	if err != nil {
		t.Fatalf("启动采集失败: %v", err)
	}

	// 文件观察必须把 Roots 与对账间隔传给 Probe。
	if probe.watcher == nil {
		t.Fatal("未启动文件观察")
	}
	if len(probe.watchOpts.Roots) != 1 || probe.watchOpts.Interval != 20*time.Millisecond {
		t.Errorf("文件观察参数异常: %+v", probe.watchOpts)
	}
	probe.watcher.onChange(FileEvent{PathHash: "sha256:abc", Operation: FileWrite})

	// 进程与 socket 循环并发启动，证据顺序不固定；逐个种类等待。
	deadline := time.After(2 * time.Second)
	var sawProcess, sawSocket, sawFile bool
	for !(sawProcess && sawSocket && sawFile) {
		select {
		case event := <-evidence:
			switch event.Kind {
			case EvidenceKindProcess:
				if event.Process == nil || event.Process.PID != 123 {
					t.Errorf("进程证据异常: %+v", event)
				}
				sawProcess = true
			case EvidenceKindSocket:
				if event.Socket == nil || event.Socket.PID != 123 {
					t.Errorf("socket 证据异常: %+v", event)
				}
				sawSocket = true
			case EvidenceKindFile:
				if event.File == nil || event.File.Operation != FileWrite {
					t.Errorf("文件证据异常: %+v", event)
				}
				if event.ObservedAt.IsZero() {
					t.Errorf("文件证据缺少时间")
				}
				sawFile = true
			default:
				t.Errorf("未知证据类别: %+v", event)
			}
		case <-deadline:
			t.Fatalf("等待证据超时: process=%v socket=%v file=%v", sawProcess, sawSocket, sawFile)
		}
	}

	if err := closer.Close(); err != nil {
		t.Fatalf("关闭采集失败: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("关闭采集应幂等，第二次返回 %v", err)
	}
}

func TestStartCollectorsSurvivesProbeErrors(t *testing.T) {
	probe := &fakeProbe{
		procErr: errors.New("boom"),
		sockErr: ErrPermissionDenied,
	}
	var emitted atomic.Int64
	closer, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: 10 * time.Millisecond,
		SocketInterval:  10 * time.Millisecond,
	}, func(Evidence) { emitted.Add(1) })
	if err != nil {
		t.Fatalf("采集失败不应阻止启动: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if emitted.Load() != 0 {
		t.Errorf("采集失败时不应伪造证据，实际 emit %d 次", emitted.Load())
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("关闭采集失败: %v", err)
	}
}

func TestStartCollectorsNegativeIntervalDisables(t *testing.T) {
	probe := &fakeProbe{processes: []Process{{PID: 1}}, sockets: []Socket{{Protocol: "tcp"}}}
	var emitted atomic.Int64
	closer, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: -1,
		SocketInterval:  -1,
		FileReconcile:   -1,
		Roots:           []string{t.TempDir()},
	}, func(Evidence) { emitted.Add(1) })
	if err != nil {
		t.Fatalf("启动采集失败: %v", err)
	}
	if probe.watcher != nil {
		t.Errorf("负间隔应关闭文件观察")
	}
	time.Sleep(30 * time.Millisecond)
	if emitted.Load() != 0 {
		t.Errorf("负间隔应关闭采集，实际 emit %d 次", emitted.Load())
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("关闭采集失败: %v", err)
	}
}

func TestStartCollectorsValidation(t *testing.T) {
	if _, err := StartCollectors(context.Background(), nil, CollectorOptions{}, func(Evidence) {}); err == nil {
		t.Errorf("缺少 probe 时应报错")
	}
	if _, err := StartCollectors(context.Background(), &fakeProbe{}, CollectorOptions{}, nil); err == nil {
		t.Errorf("缺少 emit 时应报错")
	}
}

func TestStartCollectorsWatcherErrorCleansUp(t *testing.T) {
	probe := &fakeProbe{watchErr: ErrPermissionDenied}
	_, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: 10 * time.Millisecond,
		Roots:           []string{"/blocked"},
	}, func(Evidence) {})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("期望 permission_denied，实际 %v", err)
	}
}

func TestBoundedEmitterDropsInsteadOfBlocking(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	emitter := newBoundedEmitter(func(Evidence) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}, 1)

	// 第 1 条被消费端取走后阻塞在 emit，第 2 条占满队列，第 3/4 条应被丢弃。
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	<-started
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	emitter.send(Evidence{Kind: EvidenceKindProcess})
	if got := emitter.dropped.Load(); got < 2 {
		t.Errorf("队列满时至少应丢弃 2 条，实际 %d", got)
	}
	close(release)
	emitter.close()
	before := emitter.dropped.Load()
	emitter.send(Evidence{Kind: EvidenceKindProcess}) // 关闭后 send 只能丢弃，不能 panic
	if emitter.dropped.Load() != before+1 {
		t.Errorf("关闭后 send 应计入丢弃")
	}
}

func TestCollectorCloseStopsEmit(t *testing.T) {
	probe := &fakeProbe{processes: []Process{{PID: 1}}}
	var emitted atomic.Int64
	closer, err := StartCollectors(context.Background(), probe, CollectorOptions{
		ProcessInterval: 5 * time.Millisecond,
		SocketInterval:  -1,
	}, func(Evidence) { emitted.Add(1) })
	if err != nil {
		t.Fatalf("启动采集失败: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := closer.Close(); err != nil {
		t.Fatalf("关闭采集失败: %v", err)
	}
	after := emitted.Load()
	time.Sleep(30 * time.Millisecond)
	if emitted.Load() != after {
		t.Errorf("Close 返回后仍有 emit 调用：%d -> %d", after, emitted.Load())
	}
}
