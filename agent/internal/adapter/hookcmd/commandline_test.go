package hookcmd

import "testing"

func TestCommandLineQuote(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		windows bool
		want    string
	}{
		{
			name:  "POSIX 普通路径",
			input: "/usr/local/bin/axivow-agent",
			want:  `"/usr/local/bin/axivow-agent"`,
		},
		{
			name:  "POSIX 含空格",
			input: "/opt/Axivow Agent/axivow-agent",
			want:  `"/opt/Axivow Agent/axivow-agent"`,
		},
		{
			name:  "POSIX 转义双引号",
			input: `/tmp/a"b`,
			want:  `"/tmp/a\"b"`,
		},
		{
			name:  "POSIX 转义反斜杠",
			input: `/tmp/a\b`,
			want:  `"/tmp/a\\b"`,
		},
		{
			// shlex 在双引号内不展开 `$` 或反引号；加反斜杠会多出字面反斜杠。
			name:  "POSIX 保留美元与反引号",
			input: "/tmp/$HOME/`id`",
			want:  "\"/tmp/$HOME/`id`\"",
		},
		{
			name:    "Windows 保留反斜杠路径",
			input:   `C:\Program Files\Axivow\axivow-agent.exe`,
			windows: true,
			want:    `"C:\Program Files\Axivow\axivow-agent.exe"`,
		},
		{
			name:    "Windows 转义内部双引号",
			input:   `C:\a"b`,
			windows: true,
			want:    `"C:\a\"b"`,
		},
		{
			name:  "空字符串",
			input: "",
			want:  `""`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CommandLineQuote(tc.input, tc.windows); got != tc.want {
				t.Fatalf("CommandLineQuote(%q, %v) = %q，期望 %q", tc.input, tc.windows, got, tc.want)
			}
		})
	}
}

// 既有 shell 转义行为不得因新增函数而改变。
func TestShellQuotesUnchanged(t *testing.T) {
	if got := ShellQuote(`a'b`); got != `'a'\''b'` {
		t.Fatalf("ShellQuote = %q", got)
	}
	if got := WindowsQuote(`a"b`); got != `"a""b"` {
		t.Fatalf("WindowsQuote = %q", got)
	}
}
