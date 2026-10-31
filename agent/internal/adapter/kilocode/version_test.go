package kilocode

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func writeVersionScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kilo")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatalf("写入测试脚本: %v", err)
	}
	return path
}

func TestDetectVersionParsesKiloOutput(t *testing.T) {
	cases := []struct {
		name       string
		output     string
		want       string
		wantReason string
	}{
		{name: "kilo 输出", output: "kilo 7.8.18\n", want: "7.8.18"},
		{name: "kilocode v 前缀", output: "kilocode v7.8.18\n", want: "7.8.18"},
		{name: "预发布版本", output: "kilo 7.8.25-rc.1\n", want: "7.8.25-rc.1"},
		{name: "取首个匹配", output: "kilo 7.8.18 (plugin 7.9.0)\n", want: "7.8.18"},
		{name: "空输出", output: "", wantReason: "空"},
		{name: "非法输出", output: "kilo build unknown\n", wantReason: "没有版本号"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			version, reason := parseVersionOutput([]byte(tc.output))
			if version != tc.want {
				t.Fatalf("version = %q，期望 %q（reason=%q）", version, tc.want, reason)
			}
			if tc.wantReason != "" && !strings.Contains(reason, tc.wantReason) {
				t.Fatalf("reason = %q，应包含 %q", reason, tc.wantReason)
			}
		})
	}
}

func TestParseVersionOutputTruncatesTo64(t *testing.T) {
	output := "kilo 7.8.18-" + strings.Repeat("a", 120) + "\n"
	version, _ := parseVersionOutput([]byte(output))
	if len(version) != versionMaxLen {
		t.Fatalf("版本长度 = %d，期望截断为 %d（version=%q）", len(version), versionMaxLen, version)
	}
}

func TestDetectVersionTimeout(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("依赖 /bin/sh 睡眠脚本")
	}
	path := writeVersionScript(t, "exec sleep 2")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	version, reason := detectVersionFrom(ctx, path)
	if version != "" {
		t.Fatalf("超时应返回空版本，得到 %q", version)
	}
	if !strings.Contains(reason, "超时") {
		t.Fatalf("reason = %q，应说明超时", reason)
	}
}

func TestDetectVersionUsesBinaryPathOverride(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("依赖 /bin/sh 测试脚本")
	}
	path := writeVersionScript(t, `echo "kilo 7.8.18"`)
	version, reason := DetectVersion(path)
	if version != "7.8.18" || reason != "" {
		t.Fatalf("DetectVersion = (%q, %q)，期望 (7.8.18, \"\")", version, reason)
	}
}

func TestDetectVersionWithoutBinaryReturnsReason(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	version, reason := DetectVersion("")
	if version != "" {
		t.Fatalf("未安装时应返回空版本，得到 %q", version)
	}
	if reason == "" {
		t.Fatal("探测失败必须返回原因，不能猜测版本")
	}
}

func TestKiloVersionFloor(t *testing.T) {
	cases := map[string]bool{
		"7.8.0":   true,
		"7.8.18":  true,
		"7.9.0":   true,
		"8.0.0":   true,
		"7.7.9":   false,
		"7.7.99":  false,
		"7.8":     false,
		"":        false,
		"garbage": false,
	}
	for version, want := range cases {
		if got := SupportsVersion(version); got != want {
			t.Fatalf("SupportsVersion(%q) = %v，期望 %v", version, got, want)
		}
	}
	if got := versionState(""); got != adapter.CapabilityUnknown {
		t.Fatalf("空版本状态 = %q，期望 unknown", got)
	}
	if got := versionState("7.7.9"); got != adapter.CapabilityUnsupported {
		t.Fatalf("7.7.9 状态 = %q，期望 unsupported", got)
	}
	if got := versionState("7.8.18"); got != adapter.CapabilitySupported {
		t.Fatalf("7.8.18 状态 = %q，期望 supported", got)
	}
}
