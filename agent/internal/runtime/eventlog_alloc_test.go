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
	// 文件必须明显大于下面的分配上限（6×window），否则“读整个文件”也不会
	// 超出断言，用例就失去区分力。
	if info.Size() < 8*window {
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
	// 每条记录解码后约为原始 JSON 的 4 倍（map、字符串与结构体开销），实测
	// 三个平台的单窗分配稳定在 4.0–4.2×window。若退化为整文件读取，解码
	// 约 9×window 的原始字节会分配 ~36×window，6×window 仍能区分。
	if got, max := res.AllocedBytesPerOp(), 6*window; got > max {
		t.Fatalf("尾窗读取分配 %d 字节，超过 %d（文件 %d 字节）", got, max, info.Size())
	} else {
		t.Logf("尾窗读取分配 %d 字节/次（窗口 %d，文件 %d）", got, window, info.Size())
	}
}
