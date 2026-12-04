package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// The spool is user-writable telemetry. It is never read as authorization.
func authorizeMachinePurge(privileged bool, home string) error {
	if privileged {
		return nil
	}
	denied := "机器级卸载需要系统管理员权限。请通过 sudo 或管理员 PowerShell 重新发起。"
	if home == "" {
		return fmt.Errorf("%s 无法定位本用户事件缓冲。", denied)
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return fmt.Errorf("%s 无法生成告警 ID: %w", denied, err)
	}
	err := runtime.AppendEventRecord(filepath.Join(home, ".axivow", "events.jsonl"), runtime.EventRecord{
		EventID:         "local-uninstall-" + hex.EncodeToString(id[:]),
		NativeEventName: "AxivowLocalUninstallDenied",
		Surface:         "cli",
		Fields:          map[string]any{"reason": "os_admin_required"},
		ObservedAt:      time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("%s 告警缓冲写入失败: %w", denied, err)
	}
	return fmt.Errorf("%s 拒绝事件已写入本用户缓冲，端点联机时会补报。", denied)
}

func checkMachinePurgePrivilege(privileged bool) error {
	if privileged {
		return nil
	}
	home, _ := os.UserHomeDir()
	return authorizeMachinePurge(false, home)
}
