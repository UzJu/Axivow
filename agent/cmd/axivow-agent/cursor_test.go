package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration"
)

// captureStdout runs f with os.Stdout redirected to a pipe and returns what was
// written. Tests in this package do not use t.Parallel, so the swap is safe.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道: %v", err)
	}
	os.Stdout = w
	f()
	if err := w.Close(); err != nil {
		os.Stdout = old
		t.Fatalf("关闭管道: %v", err)
	}
	os.Stdout = old
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("读取输出: %v", err)
	}
	return string(data)
}

func TestPrintInstallOutcome(t *testing.T) {
	cases := []struct {
		name    string
		outcome integration.InstallOutcome
		want    []string
	}{
		{
			name:    "installed",
			outcome: integration.InstallOutcome{Status: integration.InstallStatusInstalled, Paths: []string{"/home/u/.cursor/hooks.json", "/repo/.cursor/hooks.json"}},
			want:    []string{"  ok    Cursor", "/home/u/.cursor/hooks.json", "/repo/.cursor/hooks.json"},
		},
		{
			name:    "installed-without-paths",
			outcome: integration.InstallOutcome{Status: integration.InstallStatusInstalled},
			want:    []string{"  ok    Cursor"},
		},
		{
			name:    "skipped",
			outcome: integration.InstallOutcome{Status: integration.InstallStatusSkipped, Reason: "Cursor version is below 3.0.0"},
			want:    []string{"  skip  Cursor", "Cursor version is below 3.0.0"},
		},
		{
			name:    "partial",
			outcome: integration.InstallOutcome{Status: integration.InstallStatusPartial, Paths: []string{"/repo/.cursor/hooks.json"}, Reason: "/bad: permission denied"},
			want:    []string{"  warn  Cursor", "/repo/.cursor/hooks.json", "permission denied"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := captureStdout(t, func() { printInstallOutcome("Cursor", tc.outcome) })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("输出 %q 缺少 %q", out, want)
				}
			}
			if tc.outcome.Status == integration.InstallStatusSkipped && strings.Contains(out, "  ok") {
				t.Fatalf("skipped 不得打印已安装: %q", out)
			}
		})
	}
}
