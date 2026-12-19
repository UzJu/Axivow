package spool

// fileCacheDropper 由真实文件句柄实现：在数据已 fsync 或读取完成后释放该文件
// 留在页缓存中的副本。Linux cgroup 会把页缓存计入服务内存上限，不释放会让
// spool 队列把整个容量算进 MemoryCurrent。测试用的内存文件系统不实现该接口。
type fileCacheDropper interface {
	DropCache() error
}

// dropAppendCache 释放追加句柄对应文件已落盘的页缓存（best-effort）。
func dropAppendCache(f appendFile) error {
	if d, ok := f.(fileCacheDropper); ok {
		return d.DropCache()
	}
	return nil
}

// dropReadCache 释放只读句柄对应文件的页缓存（best-effort）。
func dropReadCache(f readFile) error {
	if d, ok := f.(fileCacheDropper); ok {
		return d.DropCache()
	}
	return nil
}

// closeReadDroppingCache 在完整读取结束后关闭只读句柄前释放页缓存；释放失败
// 不阻断关闭。部分读取或读取出错时调用方应直接 Close，避免重试时反复回读磁盘。
func closeReadDroppingCache(f readFile) error {
	_ = dropReadCache(f)
	return f.Close()
}
