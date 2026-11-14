// spoolharness 在真实平台上验证 FileSpool 的单实例锁、原子元数据替换与
// 非正常退出恢复。Windows 上这些依赖独占句柄、ReplaceFile 语义和 NTFS fsync，
// 单元测试无法覆盖。输出一行 JSON 供 VM 断言脚本解析。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
)

func main() {
	dir := flag.String("dir", "", "spool 目录（必填）")
	mode := flag.String("mode", "cycle", "cycle|hold|open|crash")
	hold := flag.Duration("hold", 20*time.Second, "hold 模式持续时间")
	flag.Parse()
	if *dir == "" {
		fail("缺少 -dir")
	}
	os.MkdirAll(*dir, 0o700)

	var result map[string]any
	var err error
	switch *mode {
	case "cycle":
		result, err = cycle(*dir)
	case "hold":
		result, err = holdLock(*dir, *hold)
	case "open":
		result, err = openOnce(*dir)
	case "inspect":
		result, err = inspect(*dir)
	case "crash":
		err = crash(*dir)
	default:
		fail("未知 mode")
	}
	if err != nil {
		fail(err.Error())
	}
	printJSON(result)
}

// cycle 覆盖写入、ACK 删段、关闭重开、以及同进程内重复打开的锁语义。
func cycle(dir string) (map[string]any, error) {
	s, err := spool.OpenFileSpool(dir, 64<<20)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 200; i++ {
		if _, err := s.AppendFunc(func(seq uint64) []byte {
			return []byte(fmt.Sprintf(`{"seq":%d}`, seq))
		}); err != nil {
			s.Close()
			return nil, err
		}
	}
	if err := s.Ack(120); err != nil {
		s.Close()
		return nil, err
	}
	depthBefore := s.Depth()
	last := s.LastAcked()
	if err := s.Close(); err != nil {
		return nil, err
	}

	reopened, err := spool.OpenFileSpool(dir, 64<<20)
	if err != nil {
		return nil, err
	}
	defer reopened.Close()
	pending, err := reopened.Pending(0, 0)
	if err != nil {
		return nil, err
	}
	firstSeq := uint64(0)
	if len(pending) > 0 {
		firstSeq = pending[0].Sequence
	}

	// 同一目录第二次打开必须被独占锁拒绝。
	_, lockErr := spool.OpenFileSpool(dir, 64<<20)
	locked := errors.Is(lockErr, spool.ErrQueueLocked)

	return map[string]any{
		"mode":          "cycle",
		"depth_before":  depthBefore,
		"last_acked":    last,
		"pending":       len(pending),
		"first_seq":     firstSeq,
		"lock_rejected": locked,
	}, nil
}

// holdLock 持有队列锁一段时间，供第二个进程验证跨进程互斥。
func holdLock(dir string, d time.Duration) (map[string]any, error) {
	s, err := spool.OpenFileSpool(dir, 64<<20)
	if err != nil {
		return nil, err
	}
	time.Sleep(d)
	if err := s.Close(); err != nil {
		return nil, err
	}
	return map[string]any{"mode": "hold", "held": d.String()}, nil
}

// openOnce 只尝试打开一次，用于跨进程锁验证。
func openOnce(dir string) (map[string]any, error) {
	s, err := spool.OpenFileSpool(dir, 64<<20)
	if errors.Is(err, spool.ErrQueueLocked) {
		return map[string]any{"mode": "open", "locked": true}, nil
	}
	if err != nil {
		return nil, err
	}
	s.Close()
	return map[string]any{"mode": "open", "locked": false}, nil
}

// inspect 打开现有队列并报告恢复后的深度与统计，用于崩溃重启验证。
func inspect(dir string) (map[string]any, error) {
	s, err := spool.OpenFileSpool(dir, 64<<20)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	pending, err := s.Pending(0, 0)
	if err != nil {
		return nil, err
	}
	st := s.Stats()
	return map[string]any{
		"mode":         "inspect",
		"pending":      len(pending),
		"depth":        s.Depth(),
		"last_acked":   s.LastAcked(),
		"write_failed": st.WriteFailed,
		"lost_tail":    st.LostTail,
		"corrupt":      st.CorruptRetired,
	}, nil
}

// crash 写入后不 Close 直接退出，模拟掉电/强杀，验证下次打开能恢复段。
func crash(dir string) error {
	s, err := spool.OpenFileSpool(dir, 64<<20)
	if err != nil {
		return err
	}
	for i := 0; i < 50; i++ {
		if _, err := s.AppendFunc(func(seq uint64) []byte {
			return []byte(fmt.Sprintf(`{"seq":%d}`, seq))
		}); err != nil {
			return err
		}
	}
	// 不 Close、不 fsync：由操作系统在进程退出时处理。
	os.Exit(0)
	return nil
}

func fail(msg string) {
	printJSON(map[string]any{"error": msg})
	os.Exit(1)
}

func printJSON(v map[string]any) {
	if v == nil {
		v = map[string]any{}
	}
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Println(`{"error":"json marshal failed"}`)
		return
	}
	fmt.Println(string(data))
}
