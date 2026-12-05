package helper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestKiloFallbackPassesNoHelper 固定插件契约：CLI 回退不再二次调用 helper。
func TestKiloFallbackPassesNoHelper(t *testing.T) {
	path := filepath.Join("..", "..", "mods", "kilocode", "plugin.js")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取插件失败: %v", err)
	}
	src := string(data)
	if !strings.Contains(src, `"--no-helper"`) {
		t.Fatal("Kilo fallback 必须带 --no-helper")
	}
	if !strings.Contains(src, `"x-axivow-request-id"`) {
		t.Fatal("Kilo 同步请求必须携带 x-axivow-request-id")
	}
}
