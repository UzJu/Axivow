//go:build !darwin

package platform

// CodeSignatureStable always reports true outside macOS: no code requirement
// gates file access across binary replacement there.
func CodeSignatureStable(string) (bool, string) { return true, "" }
