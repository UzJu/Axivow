//go:build windows

package app

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// profileListKey 把用户 SID 映射到 profile 目录（ProfileImagePath）。这是
// Windows 上由系统维护的身份索引，也是目录属主不可靠时的权威来源。
const profileListKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

// homeOwnerOSUserID 返回拥有该 home 的用户 SID，等价于 Unix 上按目录属主
// 读取 uid。Claude Code 的 Mods 插件不提供用户 ID，而 Windows 的 home 路径
// 本身不含 SID。Mods 事件可能由以 LocalSystem 运行的机器服务处理：若推导
// 失败会把会话归到 S-1-5-18，与 Settings Hook（以真实用户身份运行）拆成
// 两个 agent_session。先查 ProfileList（系统维护的 profile→SID 映射），
// 再回退到目录安全描述符的属主（部分 profile 目录属主是 SYSTEM）。失败时
// 返回 ok=false，调用方必须记录覆盖缺口，不得用守护进程身份静默代替。
func homeOwnerOSUserID(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	if sid, ok := profileListSID(path); ok {
		return sid, true
	}
	return directoryOwnerSID(path)
}

func profileListSID(home string) (string, bool) {
	want := filepath.Clean(home)
	key, err := registry.OpenKey(
		registry.LOCAL_MACHINE, profileListKey, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		return "", false
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return "", false
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "S-1-") {
			continue
		}
		sub, err := registry.OpenKey(key, name, registry.READ)
		if err != nil {
			continue
		}
		value, _, err := sub.GetStringValue("ProfileImagePath")
		sub.Close()
		if err != nil {
			continue
		}
		if strings.EqualFold(filepath.Clean(value), want) {
			return name, true
		}
	}
	return "", false
}

func directoryOwnerSID(path string) (string, bool) {
	sd, err := windows.GetNamedSecurityInfo(
		path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return "", false
	}
	sid := owner.String()
	if sid == "" {
		return "", false
	}
	return sid, true
}
