package main

// procMetrics 是一次进程级资源采样。未知值用 -1 表示，判据会跳过未知项，
// 绝不把“无法测量”当成 0 或通过。
type procMetrics struct {
	RSSKB      int64
	FDs        int
	Goroutines int
}

// readPlatformMetrics 由各平台文件实现。
