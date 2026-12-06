//go:build windows

package app

import (
	"os"
	"strings"
	"testing"
)

// TestProfileListSIDResolvesUserProfile 验证从 ProfileList 能按 profile 目录
// 反查到用户 SID；Windows 上部分 profile 目录属主是 SYSTEM，不能只看 ACL。
func TestProfileListSIDResolvesUserProfile(t *testing.T) {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		t.Skip("USERPROFILE 未设置")
	}
	sid, ok := profileListSID(home)
	if !ok {
		t.Skipf("ProfileList 中找不到 %s 对应的用户 SID（测试账户可能没有注册 profile）", home)
	}
	if sid == "S-1-5-18" || !strings.HasPrefix(sid, "S-1-") {
		t.Fatalf("ProfileList 返回的 SID = %q，不是普通用户 SID", sid)
	}
}

func TestHomeOwnerOSUserIDReadsWindowsSID(t *testing.T) {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		t.Skip("USERPROFILE 未设置")
	}
	sid, ok := homeOwnerOSUserID(home)
	if !ok {
		t.Fatalf("无法从 %s 推导用户 SID", home)
	}
	if !strings.HasPrefix(sid, "S-1-") {
		t.Fatalf("用户 SID = %q，不是合法的 Windows SID", sid)
	}
}

func TestHomeOwnerOSUserIDRejectsMissingPath(t *testing.T) {
	if sid, ok := homeOwnerOSUserID(`C:\Users\axivow-nonexistent-user-xyz`); ok {
		t.Fatalf("不存在的路径不应返回 SID，实际 %q", sid)
	}
}
