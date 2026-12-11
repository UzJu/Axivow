package platform

import (
	"strings"
	"testing"
)

func TestNormalizeDeviceName(t *testing.T) {
	if got := normalizeDeviceName("  mac\x00-1 \n"); got != "mac-1" {
		t.Fatalf("normalizeDeviceName = %q", got)
	}
	if got := normalizeDeviceName(strings.Repeat("电", 300)); len([]rune(got)) != 255 {
		t.Fatalf("应截断到 255 字符，得到 %d", len([]rune(got)))
	}
}

func TestHostnameCacheServesSameValue(t *testing.T) {
	calls := 0
	setRawHostnameForTest(func() string { calls++; return "box" })
	defer setRawHostnameForTest(nil)
	resetHostnameCacheForTest()
	_ = Hostname()
	_ = Hostname()
	if calls != 1 {
		t.Fatalf("缓存期内只应采集一次，实际 %d 次", calls)
	}
}
