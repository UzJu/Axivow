//go:build windows

package claudecode

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Verify the installed file from a fixed system executable while holding the
// image open without write or delete sharing. This is installation evidence.
func signedClaudePE(ctx context.Context, path string) string {
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return ""
	}
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	f, err := windows.CreateFile(target, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(f)
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	script := `$p=$env:AXIVOW_INSTALL_IMAGE; $s=Get-AuthenticodeSignature -LiteralPath $p; if ($s.Status -eq 'Valid' -and $s.SignerCertificate.GetNameInfo([Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false) -eq 'Anthropic, PBC') { $v=[Diagnostics.FileVersionInfo]::GetVersionInfo($p); if ($v.ProductName -eq 'Claude Code') { $v.ProductVersion | ConvertTo-Json -Compress } }`
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(cmd.Environ(), "AXIVOW_INSTALL_IMAGE="+path)
	data, err := cmd.Output()
	var version string
	if err != nil || json.Unmarshal(data, &version) != nil {
		return ""
	}
	return version
}
