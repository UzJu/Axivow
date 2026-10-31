//go:build !darwin

package platform

// FullDiskAccessState mirrors the darwin probe on platforms without TCC.
type FullDiskAccessState string

const (
	FullDiskAccessGranted       FullDiskAccessState = "granted"
	FullDiskAccessDenied        FullDiskAccessState = "denied"
	FullDiskAccessUnknown       FullDiskAccessState = "unknown"
	FullDiskAccessNotApplicable FullDiskAccessState = "not_applicable"
)

func FullDiskAccess(home string) (FullDiskAccessState, string) {
	return FullDiskAccessNotApplicable, "当前平台没有完全磁盘访问权限概念"
}
