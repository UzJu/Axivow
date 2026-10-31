package update

import (
	"strconv"
	"strings"
)

// CompareVersion 比较点分数字版本号，返回 -1（a<b）、0（相等）或 1（a>b）。
// 支持可选的 "v" 前缀；非数字段按 0 处理。
func CompareVersion(a, b string) int {
	as := strings.Split(normalizeVersion(a), ".")
	bs := strings.Split(normalizeVersion(b), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var an, bn int
		if i < len(as) {
			an, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bn, _ = strconv.Atoi(bs[i])
		}
		if an < bn {
			return -1
		}
		if an > bn {
			return 1
		}
	}
	return 0
}

// VersionGreater 报告 a 是否严格高于 b。
func VersionGreater(a, b string) bool { return CompareVersion(a, b) > 0 }

// compareVersion 保留旧内部名称，行为与 CompareVersion 一致。
func compareVersion(a, b string) int { return CompareVersion(a, b) }

// normalizeVersion 去除首尾空白和可选的 "v"/"V" 前缀。
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	return strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
}
