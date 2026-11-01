// Package hookcmd 提供各产品 Hook 安装器共享的命令转义工具。
//
// 命令字符串仍由各 adapter 自行构造：Claude Code 用环境变量标记
// `AXIVOW_MANAGED_HOOK=1` 表达所有权，Codex 用 `--managed-by axivow`
// 参数标记。共享构造器会改变某个产品的命令格式，因此这里只提供引号处理。
package hookcmd

import "strings"

// ShellQuote 用单引号包裹 s，供 POSIX shell（sh/bash/zsh）解析。
// 单引号内的任何字符都不会被展开；内部的单引号会被转义后拼接。
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// WindowsQuote 用双引号包裹 s，供 cmd.exe 解析。
// cmd.exe 用连续两个双引号表示一个字面双引号。
func WindowsQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// PowerShellQuote 用单引号包裹 s，供 PowerShell 解析。PowerShell 单引号
// 字符串不做变量展开，内部的单引号用连续两个单引号转义；空格与非 ASCII
// 字符原样保留。
func PowerShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
