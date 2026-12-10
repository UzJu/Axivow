// Hermes 版本比较辅助：只处理 minSupportedVersion 门槛所需的语义版本比较。
// 与能力映射分离，避免 capabilities.go 超过单文件规模上限。

package hermes

import (
	"strconv"
	"strings"
)

// versionSupported 报告 version 是否达到 minSupportedVersion。无法解析的版本
// 按不支持处理，不猜测。
func versionSupported(version string) bool {
	return compareSemver(version, minSupportedVersion) >= 0
}

// compareSemver 比较两个语义版本，返回 -1/0/1；任一无法解析时返回 -1（不支持）。
// 预发布版本低于同号正式版本，构建元数据（+...）不参与比较。
func compareSemver(a, b string) int {
	am, an, ap, apre, aok := parseSemver(a)
	bm, bn, bp, bpre, bok := parseSemver(b)
	if !aok || !bok {
		return -1
	}
	switch {
	case am != bm:
		return sign(am - bm)
	case an != bn:
		return sign(an - bn)
	case ap != bp:
		return sign(ap - bp)
	}
	switch {
	case apre == "" && bpre != "":
		return 1
	case apre != "" && bpre == "":
		return -1
	case apre != bpre:
		return strings.Compare(apre, bpre)
	default:
		return 0
	}
}

// parseSemver 解析 major.minor.patch[-prerelease][+build]。versionPattern 已
// 保证输入形状；这里只处理比较所需的部分。
func parseSemver(version string) (major, minor, patch int, pre string, ok bool) {
	if version == "" {
		return 0, 0, 0, "", false
	}
	if i := strings.IndexByte(version, '+'); i >= 0 {
		version = version[:i]
	}
	if i := strings.IndexByte(version, '-'); i >= 0 {
		pre = version[i+1:]
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, 0, 0, "", false
	}
	numbers := make([]int, 3)
	for i, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return 0, 0, 0, "", false
		}
		numbers[i] = value
	}
	return numbers[0], numbers[1], numbers[2], pre, true
}

func sign(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}
