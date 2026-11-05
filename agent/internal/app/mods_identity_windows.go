//go:build windows

package app

// homeOwnerOSUserID 在 Windows 上无法从目录路径可靠推导用户 SID（需要
// ACL/对象安全信息查询），因此返回 ok=false；调用方必须记录覆盖缺口，
// 不得用守护进程（LocalSystem）SID 代替真实用户身份。
func homeOwnerOSUserID(string) (string, bool) {
	return "", false
}
