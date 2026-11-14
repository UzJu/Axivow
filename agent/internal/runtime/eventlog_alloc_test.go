//go:build !race

package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestReadEventRecordsWindowAllocationBounded 用 benchmark 断言尾窗读取的
// 单次分配与窗口大小相关，而不是与整个文件大小相关。
// race 检测器会注入额外分配，因此该用例只在非 race 构建下运行。
func TestReadEventRecordsWindowAllocationBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	pad := strings.Repeat("p", 512)
	for i := 0; i < 14000; i++ {
		rec := EventRecord{
			EventID: fmt.Sprintf("e-%05d", i), NativeEventName: "x",
			Fields: map[string]any{"pad": pad}, ObservedAt: time.Now().UTC(),
		}
		if err := appendEventRecord(path, rec, 1<<40); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	window := int64(1 << 20)
	if info.Size() < 4*window {
		t.Fatalf("测试文件 %d 字节不足以区分整文件读取", info.Size())
	}
	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			recs, _, _, err := ReadEventRecordsWindow(path, 0, window)
			if err != nil {
				b.Fatalf("读取失败: %v", err)
			}
			if len(recs) == 0 {
				b.Fatal("窗口内应有记录")
			}
		}
	})
	if got := res.AllocedBytesPerOp(); got > 4*window {
		t.Fatalf("尾窗读取分配 %d 字节，超过 4×窗口 %d（文件 %d 字节）", got, 4*window, info.Size())
	} else {
		t.Logf("尾窗读取分配 %d 字节/次（窗口 %d，文件 %d）", got, window, info.Size())
	}
}
