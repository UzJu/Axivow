//go:build windows

package runtime

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// openEventLogForRead 打开事件段用于读取。Windows 上写者可能同时在轮转或
// 截断同一文件，短暂的共享/范围锁冲突（ERROR_SHARING_VIOLATION /
// ERROR_LOCK_VIOLATION）不应被当作持久读失败。
func openEventLogForRead(path string) (*os.File, error) {
	var err error
	for attempt := 0; attempt < 20; attempt++ {
		var f *os.File
		f, err = os.Open(path)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil, err
}
