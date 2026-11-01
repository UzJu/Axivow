package helper

import (
	"fmt"
	"os"
	"time"
)

// executableCheckInterval bounds how long a long-running helper can keep
// serving stale DLP code after the binary is replaced by an installer, a
// package upgrade or a manual copy. The platform upgrade path also restarts
// helpers explicitly; this watcher covers every other replacement path.
const executableCheckInterval = 30 * time.Second

// startExecutableWatch re-execs the helper when its own executable changes.
// The helper keeps detector code in memory, so a replaced binary would
// otherwise keep answering Hook decisions with stale rules until logout.
func (s *Server) startExecutableWatch() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	before, err := os.Stat(exe)
	if err != nil {
		return
	}
	go func() {
		ticker := time.NewTicker(executableCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopWatch:
				return
			case <-ticker.C:
				current, err := os.Stat(exe)
				if err != nil || !executableChanged(before, current) {
					continue
				}
				fmt.Fprintln(os.Stderr, "Axivow Helper：检测到可执行文件已更新，重启 helper 以加载新代码")
				// 给覆盖写留出落盘时间；原子 rename 不受影响。
				time.Sleep(time.Second)
				select {
				case <-s.stopWatch:
					return
				default:
				}
				if err := restartHelperProcess(exe); err != nil {
					// 保留旧的 stat，下次 tick 重试；升级流程也会显式重启 helper。
					fmt.Fprintf(os.Stderr, "Axivow Helper：自动重启失败: %v\n", err)
					continue
				}
				return
			}
		}
	}()
}

// executableChanged 以大小与修改时间判断二进制是否被替换。升级通常是原子
// rename 或覆盖写，两者都会改变其中一个属性。
func executableChanged(before, after os.FileInfo) bool {
	if before == nil || after == nil {
		return false
	}
	return before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())
}
