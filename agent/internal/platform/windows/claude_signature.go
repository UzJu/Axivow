//go:build windows

package windows

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	trustDLL       = windows.NewLazySystemDLL("wintrust.dll")
	providerData   = trustDLL.NewProc("WTHelperProvDataFromStateData")
	providerSigner = trustDLL.NewProc("WTHelperGetProvSignerFromChain")
	providerCert   = trustDLL.NewProc("WTHelperGetProvCertFromChain")
)

// claudePublisher verifies the pinned file and the leaf signer selected by
// Authenticode. All verification is local and the caller denies file mutation.
func claudePublisher(f windows.Handle, path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	file := windows.WinTrustFileInfo{FilePath: name, File: f}
	file.Size = uint32(unsafe.Sizeof(file))
	data := windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, UnionChoice: windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file), StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags: windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_DISABLE_MD2_MD4,
	}
	data.Size = uint32(unsafe.Sizeof(data))
	action := windows.WINTRUST_ACTION_GENERIC_VERIFY_V2
	err = windows.WinVerifyTrustEx(0, &action, &data)
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		_ = windows.WinVerifyTrustEx(0, &action, &data)
	}()
	if err != nil {
		return false
	}
	p, _, _ := providerData.Call(uintptr(data.StateData))
	if p == 0 {
		return false
	}
	s, _, _ := providerSigner.Call(p, 0, 0, 0)
	if s == 0 {
		return false
	}
	// CRYPT_PROVIDER_CERT starts with cbStruct and PCCERT_CONTEXT.
	return claudeSignerName(s)
}

//go:nocheckptr
func claudeSignerName(s uintptr) bool {
	address, _, _ := providerCert.Call(s, 0)
	if address == 0 {
		return false
	}
	cert := (*struct {
		Size    uint32
		Context *windows.CertContext
	})(uintptrToPointer(address))
	if cert.Context == nil {
		return false
	}
	var name [128]uint16
	n := windows.CertGetNameString(cert.Context, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &name[0], uint32(len(name)))
	return n > 0 && int(n) <= len(name) && windows.UTF16ToString(name[:n]) == "Anthropic, PBC"
}

// uintptrToPointer converts an address returned by a Win32 call. The value
// points into memory owned by wintrust.dll, not the Go heap, so the compiler's
// uintptr-to-pointer conversion check does not apply.
//
//go:nocheckptr
func uintptrToPointer(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func claudeProductName(path string) bool {
	var handle windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &handle)
	if err != nil || size == 0 || size > 65536 {
		return false
	}
	buf := make([]byte, size)
	base := unsafe.Pointer(&buf[0])
	if windows.GetFileVersionInfo(path, 0, size, base) != nil {
		return false
	}
	var translations *uint16
	var n uint32
	if windows.VerQueryValue(base, `\VarFileInfo\Translation`, unsafe.Pointer(&translations), &n) != nil || n == 0 || n%4 != 0 || n > size {
		return false
	}
	pairs := unsafe.Slice(translations, n/2)
	for i := 0; i < len(pairs); i += 2 {
		var name *uint16
		key := fmt.Sprintf(`\StringFileInfo\%04x%04x\ProductName`, pairs[i], pairs[i+1])
		if windows.VerQueryValue(base, key, unsafe.Pointer(&name), &n) == nil && n > 0 && n <= size/2 && windows.UTF16ToString(unsafe.Slice(name, n)) == "Claude Code" {
			return true
		}
	}
	return false
}

func canonicalImagePath(f windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(f, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ""
	}
	path := windows.UTF16ToString(buf[:n])
	if tail, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return filepath.Clean(`\\` + tail)
	}
	path = strings.TrimPrefix(path, `\\?\`)
	if !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}
