//go:build !linux && !darwin

package main

// readPlatformMetrics 在不支持的平台返回未知值；soak 门禁以 Linux 为准。
func readPlatformMetrics() procMetrics {
	return procMetrics{RSSKB: -1, FDs: -1}
}
