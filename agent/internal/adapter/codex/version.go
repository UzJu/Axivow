// Codex hooks 的版本门槛。
//
// hooks 在 Codex 0.124.0 正式 stable；更低版本（含 0.114.0 的 experimental
// engine，仅支持 SessionStart/Stop）不能安装完整事件目录。无法探测版本时
// 同样拒绝安装，不能把未知版本当作支持。
package codex

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// minHooksVersion 是 hooks 正式 stable 的最低 Codex 版本。
const minHooksVersion = "0.124.0"

// SupportsHooks 报告版本是否达到 hooks 稳定门槛。无法解析的版本返回 false。
func SupportsHooks(version string) bool {
	return compareSemver(version, minHooksVersion) >= 0
}

// CheckHookVersion 校验 DetectVersion 的结果；无法探测或版本不足时返回
// 面向诊断的明确错误，调用方必须因此拒绝写 hooks.json。两种错误都包装
// ErrProductUnsupported，安装汇总据此报告 skipped 而不是失败。
func CheckHookVersion(version, reason string) error {
	if version == "" {
		msg := "无法确认 Codex 版本，拒绝安装 hooks.json"
		if reason != "" {
			msg += "：" + reason
		}
		return fmt.Errorf("%w: %s", adapter.ErrProductUnsupported, msg)
	}
	if !SupportsHooks(version) {
		return fmt.Errorf("%w: Codex 版本 %s 不支持 hooks，需要 ≥ %s", adapter.ErrProductUnsupported, version, minHooksVersion)
	}
	return nil
}

// compareSemver 比较两个版本号的 major/minor/patch。非语义化版本或缺少
// 版本号时按 0.0.0 处理，从而低于任何真实门槛。
func compareSemver(a, b string) int {
	left := versionParts(a)
	right := versionParts(b)
	for i := 0; i < 3; i++ {
		switch {
		case left[i] < right[i]:
			return -1
		case left[i] > right[i]:
			return 1
		}
	}
	return 0
}

// versionParts 从字符串中提取 semver 数字段，忽略预发布/构建元数据。
func versionParts(version string) [3]int {
	var parts [3]int
	match := versionPattern.FindString(version)
	if match == "" {
		return parts
	}
	if i := strings.IndexAny(match, "-+"); i >= 0 {
		match = match[:i]
	}
	for i, field := range strings.Split(match, ".") {
		if i > 2 {
			break
		}
		value, err := strconv.Atoi(field)
		if err != nil {
			return [3]int{}
		}
		parts[i] = value
	}
	return parts
}
