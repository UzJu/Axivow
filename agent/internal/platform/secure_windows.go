//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// securityMaxSIDLen 对应 Windows SECURITY_MAX_SID_SIZE。
const securityMaxSIDLen = 68

// SecureCurrentUserFile protects evidence written by the login user while
// permitting read-only discovery by the LocalSystem service.
func SecureCurrentUserFile(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	return setDACL(path, fmt.Sprintf("D:P(A;;FR;;;SY)(A;;FA;;;%s)", user.User.Sid))
}

// SecurePrivateDir 把目录 DACL 收紧为仅 SYSTEM 与 Administrators 完全控制，
// 并由新建子项继承。Windows 没有 0600 语义：默认继承 ProgramData 的
// BUILTIN\Users 读取权限，令牌、队列密钥等文件必须显式收紧。
func SecurePrivateDir(dir string) error {
	const sddl = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	return setDACL(dir, sddl)
}

// SecureUserFile 把 handoff 文件收紧为 SYSTEM、Administrators 与该 home 对应的
// 本机用户。home 不在系统 Users 目录下（测试或非常规主目录）时跳过，保留原
// 有继承行为。
func SecureUserFile(path, home string) error {
	home = longPath(filepath.Clean(home))
	if !underUsersRoot(home) {
		return nil
	}
	// home 可能是 C:\Users\<user> 本身，也可能是其下的临时目录（测试夹具）；
	// 用户名始终是 Users 根下的第一段，而不是路径最后一段。
	username := filepath.Base(home)
	systemDrive := os.Getenv("SystemDrive")
	if systemDrive == "" {
		systemDrive = "C:"
	}
	usersRoot := filepath.Clean(filepath.Join(systemDrive+string(filepath.Separator), "Users"))
	if rel, err := filepath.Rel(usersRoot, filepath.Clean(home)); err == nil {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 0 && parts[0] != "" && parts[0] != "." && parts[0] != ".." {
			username = parts[0]
		}
	}
	if username == "" || username == "." || username == string(filepath.Separator) {
		return fmt.Errorf("无法从 home 解析用户名: %q", home)
	}
	sid, err := lookupUserSID(username)
	if err != nil {
		return fmt.Errorf("解析用户 %s 的 SID: %w", username, err)
	}
	sddl := fmt.Sprintf("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;%s)", sid)
	return setDACL(path, sddl)
}

// underUsersRoot 判断 home 是否位于 %SystemDrive%\Users 之下。
func underUsersRoot(home string) bool {
	systemDrive := os.Getenv("SystemDrive")
	if systemDrive == "" {
		systemDrive = "C:"
	}
	root := filepath.Clean(filepath.Join(systemDrive+string(filepath.Separator), "Users"))
	clean := filepath.Clean(home)
	return strings.HasPrefix(strings.ToLower(clean), strings.ToLower(root)+string(filepath.Separator))
}

func lookupUserSID(username string) (string, error) {
	name, err := windows.UTF16PtrFromString(username)
	if err != nil {
		return "", err
	}
	var sidBuf [securityMaxSIDLen]byte
	sidLen := uint32(len(sidBuf))
	var domain [256]uint16
	domainLen := uint32(len(domain))
	var use uint32
	sid := (*windows.SID)(unsafe.Pointer(&sidBuf[0]))
	if err := windows.LookupAccountName(nil, name, sid, &sidLen, &domain[0], &domainLen, &use); err != nil {
		return "", err
	}
	return sid.String(), nil
}

func setDACL(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("构造 ACL 失败: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("读取 ACL 失败: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil,
	); err != nil {
		return fmt.Errorf("设置 %s 的 ACL 失败: %w", path, err)
	}
	return nil
}
