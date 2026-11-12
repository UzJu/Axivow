package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeKEKFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadGatewayKEKsRotation(t *testing.T) {
	dir := t.TempDir()
	wantCurrent := bytes.Repeat([]byte{0x01}, 32)
	wantPrevious := bytes.Repeat([]byte{0x02}, 32)
	currentPath := writeKEKFile(t, dir, "current-kek", wantCurrent)
	previousPath := writeKEKFile(t, dir, "previous-kek", wantPrevious)

	current, previous, err := loadGatewayKEKs(currentPath, previousPath)
	if err != nil {
		t.Fatalf("loadGatewayKEKs: %v", err)
	}
	if !bytes.Equal(current, wantCurrent) {
		t.Fatal("current KEK 读取不一致")
	}
	if len(previous) != 1 || !bytes.Equal(previous[0], wantPrevious) {
		t.Fatalf("previous KEK = %v", previous)
	}
}

func TestLoadGatewayKEKsDisabled(t *testing.T) {
	current, previous, err := loadGatewayKEKs("", "")
	if err != nil {
		t.Fatalf("loadGatewayKEKs: %v", err)
	}
	if current != nil || previous != nil {
		t.Fatalf("未配置 KEK 时应返回空: %v %v", current, previous)
	}
}

func TestLoadGatewayKEKsPreviousMissingFails(t *testing.T) {
	dir := t.TempDir()
	currentPath := writeKEKFile(t, dir, "current-kek", bytes.Repeat([]byte{0x01}, 32))
	_, _, err := loadGatewayKEKs(currentPath, filepath.Join(dir, "missing-kek"))
	if err == nil || !strings.Contains(err.Error(), "gateway.previous_kek_file") {
		t.Fatalf("缺失 previous KEK 文件应启动失败，得到 %v", err)
	}
}

func TestLoadGatewayKEKsPreviousInvalidFails(t *testing.T) {
	dir := t.TempDir()
	currentPath := writeKEKFile(t, dir, "current-kek", bytes.Repeat([]byte{0x01}, 32))
	previousPath := writeKEKFile(t, dir, "previous-kek", bytes.Repeat([]byte{0x02}, 31))
	_, _, err := loadGatewayKEKs(currentPath, previousPath)
	if err == nil || !strings.Contains(err.Error(), "gateway.previous_kek_file") {
		t.Fatalf("非法 previous KEK 应启动失败，得到 %v", err)
	}
}

func TestLoadGatewayKEKsCurrentInvalidFails(t *testing.T) {
	dir := t.TempDir()
	currentPath := writeKEKFile(t, dir, "current-kek", []byte("not-a-kek"))
	_, _, err := loadGatewayKEKs(currentPath, "")
	if err == nil || !strings.Contains(err.Error(), "gateway.kek_file") {
		t.Fatalf("非法 current KEK 应启动失败，得到 %v", err)
	}
}

func TestLoadGatewayKEKsPreviousWithoutCurrentFails(t *testing.T) {
	dir := t.TempDir()
	previousPath := writeKEKFile(t, dir, "previous-kek", bytes.Repeat([]byte{0x02}, 32))
	_, _, err := loadGatewayKEKs("", previousPath)
	if err == nil || !strings.Contains(err.Error(), "previous_kek_file") {
		t.Fatalf("仅配置 previous KEK 应启动失败，得到 %v", err)
	}
}
