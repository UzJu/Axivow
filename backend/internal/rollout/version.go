// Package rollout 实现 Agent 升级计划（rollout）的预检、波次划分与状态流转。
// 包内纯函数不访问存储或网络，便于表驱动测试。
package rollout

import "strings"

// CompareVersions compares two dotted numeric versions segment by segment.
// A leading "v"/"V" prefix is ignored on both sides so "v0.5.0" and "0.5.0"
// compare equal. Non-numeric segments compare as 0, matching the installer's
// behavior so the control plane and installer never disagree about ordering.
// An empty version (unknown installed version) sorts before any numeric
// version.
func CompareVersions(a, b string) int {
	if strings.TrimSpace(a) == "" && strings.TrimSpace(b) == "" {
		return 0
	}
	as := strings.Split(normalizeVersion(a), ".")
	bs := strings.Split(normalizeVersion(b), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		x := segmentValue(as, i)
		y := segmentValue(bs, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// normalizeVersion trims surrounding whitespace and a single optional "v"/"V"
// prefix. It is shared by version ordering and exact verified comparisons so
// the two never disagree about the same reported version.
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	return strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
}

// versionsEqual reports whether two version strings identify the same release
// after normalization. Empty values never compare equal.
func versionsEqual(a, b string) bool {
	na, nb := normalizeVersion(a), normalizeVersion(b)
	return na != "" && nb != "" && na == nb
}

func segmentValue(parts []string, i int) int {
	if i >= len(parts) || parts[i] == "" {
		return 0
	}
	value := 0
	for _, r := range parts[i] {
		if r < '0' || r > '9' {
			return 0
		}
		value = value*10 + int(r-'0')
	}
	return value
}
