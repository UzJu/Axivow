//go:build linux

package platform

// UserSpoolReclaimByHelper 报告机器服务是否必须把用户 spool 回收交给
// per-user helper：Linux 主服务带 ProtectHome=read-only，不能写用户 home。
func UserSpoolReclaimByHelper() bool { return true }
