//go:build !linux

package platform

// UserSpoolReclaimByHelper 在非 Linux 平台返回 false：机器服务可写用户 home，
// 继续由 eventLoop 直接回收用户 spool。
func UserSpoolReclaimByHelper() bool { return false }
