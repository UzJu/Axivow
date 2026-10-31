package hookcmd

import "testing"

func TestShellQuote(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"/usr/local/bin/axivow-agent", "'/usr/local/bin/axivow-agent'"},
		{"/Users/A B Library/agent", "'/Users/A B Library/agent'"},
		{"/home/it's/agent", `'/home/it'\''s/agent'`},
		{"", "''"},
	}
	for _, tc := range tests {
		if got := ShellQuote(tc.in); got != tc.want {
			t.Errorf("ShellQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWindowsQuote(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{`C:\Program Files\Axivow\agent.exe`, `"C:\Program Files\Axivow\agent.exe"`},
		{`C:\odd"name\agent.exe`, `"C:\odd""name\agent.exe"`},
		{"", `""`},
	}
	for _, tc := range tests {
		if got := WindowsQuote(tc.in); got != tc.want {
			t.Errorf("WindowsQuote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
