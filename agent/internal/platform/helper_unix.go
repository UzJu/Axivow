//go:build !windows

package platform

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// RunsAsServiceAccount reports whether the current process is the machine
// service account (root). Its home must not receive per-user Hooks or helpers:
// no interactive session exists there and the profile may look "present" to a
// machine-wide product install.
func RunsAsServiceAccount() bool {
	return os.Geteuid() == 0
}

// homeOwnerUID resolves the owner of home from the filesystem. Usernames are
// never derived from the home path: a machine service registers helpers for
// whatever account actually owns the directory.
func homeOwnerUID(home string) (uid, gid int, err error) {
	info, err := os.Stat(home)
	if err != nil {
		return 0, 0, fmt.Errorf("stat %s: %w", home, err)
	}
	if !info.IsDir() {
		return 0, 0, fmt.Errorf("%s 不是目录", home)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, fmt.Errorf("无法读取 %s 的属主信息", home)
	}
	return int(stat.Uid), int(stat.Gid), nil
}

// ensureHelperDir makes sure dir exists. Only directories created by this call
// are chowned to the home owner; an existing directory keeps its owner. Every
// missing component is chowned individually so a root daemon does not leave
// root-owned intermediates inside the user's home.
func ensureHelperDir(dir string, uid, gid int) (created bool, err error) {
	var missing []string
	current := filepath.Clean(dir)
	for {
		info, statErr := os.Stat(current)
		if statErr == nil {
			if !info.IsDir() {
				return false, fmt.Errorf("%s 已存在但不是目录", current)
			}
			break
		}
		if !os.IsNotExist(statErr) {
			return false, fmt.Errorf("stat %s: %w", current, statErr)
		}
		missing = append(missing, current)
		parent := filepath.Dir(current)
		if parent == current {
			return false, fmt.Errorf("无法定位 %s 的已有父目录", dir)
		}
		current = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		component := missing[i]
		if err := os.Mkdir(component, 0o755); err != nil {
			return created, fmt.Errorf("创建 %s: %w", component, err)
		}
		created = true
		if err := os.Chown(component, uid, gid); err != nil {
			return created, fmt.Errorf("chown %s 给 %d:%d: %w", component, uid, gid, err)
		}
	}
	return created, nil
}

// writeHelperFile writes a per-user registration file owned by the home owner.
func writeHelperFile(path string, content []byte, uid, gid int) error {
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("写入 %s: %w", path, err)
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return fmt.Errorf("chown %s 给 %d:%d: %w", path, uid, gid, err)
	}
	return nil
}

// xmlEscape renders s safe for an XML plist string value.
func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
