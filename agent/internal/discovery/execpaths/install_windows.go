package execpaths

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func Privileged() bool {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	return err != nil || token.IsElevated() || user.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

// ServiceAccount reports whether the process runs as a Windows service account
// without a user profile. An elevated administrator token is still the user's
// own session (same user SID, same USERPROFILE/APPDATA), so it must not be
// treated as non-interactive for per-user plugin management.
func ServiceAccount() bool {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return true
	}
	sid := user.User.Sid
	return sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinLocalServiceSid) ||
		sid.IsWellKnown(windows.WinNetworkServiceSid)
}

const profilesKey = "SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\ProfileList"
const uninstallKey = "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall"

func userRegistry(home string) (registry.Key, string) {
	if current, err := os.UserHomeDir(); err == nil && strings.EqualFold(filepath.Clean(current), filepath.Clean(home)) {
		return registry.CURRENT_USER, ""
	}
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, profilesKey, registry.READ)
	if err != nil {
		return 0, ""
	}
	defer root.Close()
	names, _ := root.ReadSubKeyNames(-1)
	for _, sid := range names {
		path := registryString(root, sid, "ProfileImagePath")
		if path != "" && strings.EqualFold(filepath.Clean(path), filepath.Clean(home)) {
			return registry.USERS, sid + "\\"
		}
	}
	return 0, ""
}

func registryString(root registry.Key, key, name string) string {
	return registryStringForHome(root, key, name, "")
}

func registryStringForHome(root registry.Key, key, name, home string) string {
	if root == 0 {
		return ""
	}
	branch, err := registry.OpenKey(root, key, registry.READ)
	if err != nil {
		return ""
	}
	defer branch.Close()
	value, typ, err := branch.GetStringValue(name)
	if err != nil {
		return ""
	}
	if typ == registry.EXPAND_SZ {
		if home != "" {
			value = expandHomeVars(value, home)
		}
		value, _ = registry.ExpandString(value)
	}
	return value
}

func RegistryBinDirs(home string) []string {
	root, prefix := userRegistry(home)
	var dirs []string
	for _, raw := range []string{
		registryString(registry.LOCAL_MACHINE, "SYSTEM\\CurrentControlSet\\Control\\Session Manager\\Environment", "Path"),
		registryStringForHome(root, prefix+"Environment", "Path", home),
		registryStringForHome(root, prefix+"Environment", "NPM_CONFIG_PREFIX", home),
		registryString(registry.LOCAL_MACHINE, "SYSTEM\\CurrentControlSet\\Control\\Session Manager\\Environment", "NPM_CONFIG_PREFIX"),
	} {
		for _, dir := range strings.Split(raw, ";") {
			dir = strings.Trim(strings.TrimSpace(dir), "\"")
			if filepath.IsAbs(dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	if data, err := fsread.ReadFileLimit(filepath.Join(home, ".npmrc"), 64<<10); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "prefix") {
				if dir := strings.Trim(strings.TrimSpace(value), "\"'"); filepath.IsAbs(dir) {
					dirs = append(dirs, dir)
				}
			}
		}
	}
	return dirs
}

func RegistryDesktop(home, name, exe string) []DesktopCandidate {
	userRoot, userPrefix := userRegistry(home)
	var out []DesktopCandidate
	for _, item := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, uninstallKey},
		{registry.LOCAL_MACHINE, "Software\\WOW6432Node\\Microsoft\\Windows\\CurrentVersion\\Uninstall"},
		{userRoot, userPrefix + uninstallKey},
	} {
		if item.root == 0 {
			continue
		}
		root, err := registry.OpenKey(item.root, item.path, registry.READ)
		if err != nil {
			continue
		}
		entries, _ := root.ReadSubKeyNames(-1)
		for _, entry := range entries {
			if !strings.EqualFold(registryString(root, entry, "DisplayName"), name) {
				continue
			}
			dir := registryString(root, entry, "InstallLocation")
			version := registryString(root, entry, "DisplayVersion")
			if filepath.IsAbs(dir) {
				out = append(out, DesktopCandidate{Path: filepath.Join(dir, exe), Version: version})
			}
			icon, _, _ := strings.Cut(registryString(root, entry, "DisplayIcon"), ",")
			icon = strings.Trim(strings.TrimSpace(icon), "\"")
			if filepath.IsAbs(icon) && strings.EqualFold(filepath.Base(icon), exe) {
				out = append(out, DesktopCandidate{Path: icon, Version: version})
			}
		}
		root.Close()
	}
	return out
}

// PEFileVersion reads the fixed-file version without loading the image.
func PEFileVersion(path string) string {
	var handle windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &handle)
	if err != nil || size == 0 || size > 1<<20 {
		return ""
	}
	buffer := make([]byte, size)
	base := unsafe.Pointer(&buffer[0])
	if windows.GetFileVersionInfo(path, 0, size, base) != nil {
		return ""
	}
	var info *[13]uint32
	var length uint32
	if windows.VerQueryValue(base, "\\", unsafe.Pointer(&info), &length) != nil ||
		info == nil || length < 52 || info[0] != 0xfeef04bd || info[2]|info[3] == 0 {
		return ""
	}
	version := fmt.Sprintf("%d.%d.%d", info[2]>>16, info[2]&0xffff, info[3]>>16)
	if build := info[3] & 0xffff; build != 0 {
		version += fmt.Sprintf(".%d", build)
	}
	return version
}

func expandHomeVars(value, home string) string {
	var out strings.Builder
	for {
		prefix, tail, ok := strings.Cut(value, "%")
		out.WriteString(prefix)
		if !ok {
			break
		}
		name, next, ok := strings.Cut(tail, "%")
		if !ok {
			out.WriteString("%" + tail)
			break
		}
		switch strings.ToUpper(name) {
		case "USERPROFILE":
			out.WriteString(home)
		case "APPDATA":
			out.WriteString(filepath.Join(home, "AppData", "Roaming"))
		case "LOCALAPPDATA":
			out.WriteString(filepath.Join(home, "AppData", "Local"))
		default:
			out.WriteString("%" + name + "%")
		}
		value = next
	}
	return out.String()
}
