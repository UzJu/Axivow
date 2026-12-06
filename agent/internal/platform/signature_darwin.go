//go:build darwin

package platform

import (
	"os/exec"
	"strings"
)

// CodeSignatureStable reports whether the executable's code signature has a
// designated requirement that survives binary replacement. macOS TCC records
// the designated requirement when the operator grants Full Disk Access: an
// ad-hoc or linker-signed binary pins the cdhash, so every upgrade invalidates
// the grant. A build signed with a stable identity keeps the requirement tied
// to the certificate and identifier instead of the binary contents.
func CodeSignatureStable(exe string) (bool, string) {
	out, err := exec.Command("/usr/bin/codesign", "-d", "-r-", exe).CombinedOutput()
	req := strings.TrimSpace(string(out))
	if err != nil {
		// Unsigned binaries lose the grant on replacement as well.
		return false, req
	}
	return signatureRequirementStable(req), req
}

// signatureRequirementStable rejects the cdhash-based requirement produced by
// ad-hoc signatures; identity-based requirements stay valid across builds.
func signatureRequirementStable(requirement string) bool {
	return strings.Contains(requirement, "designated =>") &&
		!strings.Contains(requirement, "cdhash H")
}
