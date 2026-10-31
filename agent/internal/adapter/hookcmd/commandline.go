package hookcmd

import "strings"

// CommandLineQuote 把单个参数转义为「产品自行拆分命令行」时可还原的形式。
//
// 它不面向 shell 执行，不能与 ShellQuote/WindowsQuote 互换：Hermes 用
// hermes_cli._subprocess_compat.split_command_line 解析 command 字符串，
// 且 shell=False。POSIX 上该函数就是 shlex.split(posix=True)，Windows 上是
// shlex.split(posix=False) 再剥掉一层成对引号。
//
//   - POSIX：用双引号包裹，只把 `\` 和 `"` 写成 shlex 的转义形式。shlex 在
//     双引号内不展开 `$` 或反引号（没有 shell），对它们加反斜杠反而会多出
//     一个字面反斜杠并破坏路径；
//   - Windows：用双引号包裹并转义内部 `"`，保留反斜杠路径原样（否则
//     C:\dir\exe 会被破坏）。Win32 路径本身不允许包含 `"`，这一分支只用于
//     防御非法输入。
func CommandLineQuote(s string, windows bool) string {
	if windows {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}
