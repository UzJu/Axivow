// Package versiontext 规范化 Adapter 与资产发现上报的版本标识。
package versiontext

import "regexp"

var productVersionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.+-]+)?$`)

// VersionText accepts only bounded version identifiers before they enter the spool.
func VersionText(value string) string {
	if len(value) > 80 || !productVersionPattern.MatchString(value) {
		return ""
	}
	return value
}
