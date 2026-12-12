//go:build windows

package app

// pathOwnerOSUserID 返回 spool 路径属主的 SID。文件的属主可能不是 profile
// 用户（例如由 SYSTEM 创建），此时返回 ok=false，缺口按机器级处理。
func pathOwnerOSUserID(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	return directoryOwnerSID(path)
}
