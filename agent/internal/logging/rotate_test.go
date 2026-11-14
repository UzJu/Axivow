package logging

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRotatingWriterRotatesAndKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	w, err := NewRotatingWriter(path, 1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	chunk := bytes.Repeat([]byte("a"), 400)
	for i := 0; i < 10; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > 1024 {
		t.Fatalf("当前文件超过上限: %v %v", info, err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("缺少 .1 备份: %v", err)
	}
	if _, err := os.Stat(path + ".2"); err != nil {
		t.Fatalf("缺少 .2 备份: %v", err)
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Fatal("备份数超过 maxBackups=2")
	}
}

func TestRotatingWriterDefaultsAndReopen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	if err := os.WriteFile(path, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewRotatingWriter(path, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w.maxBytes != defaultMaxBytes || w.maxBackups != defaultMaxBackups {
		t.Fatalf("默认值 = %d/%d", w.maxBytes, w.maxBackups)
	}
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "existingx" {
		t.Fatalf("内容 = %q，期望追加到已有文件", data)
	}
}

func TestRotatingWriterConcurrentWritesStayBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	w, err := NewRotatingWriter(path, 4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			line := bytes.Repeat([]byte("b"), 100)
			for j := 0; j < 200; j++ {
				if _, err := w.Write(line); err != nil {
					t.Errorf("write: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 4096+100 {
		t.Fatalf("并发写入后当前文件 %d 字节，超过上限", info.Size())
	}
	for i := 1; i <= 2; i++ {
		if _, err := os.Stat(path + "." + string(rune('0'+i))); err != nil {
			t.Fatalf("缺少 .%d 备份: %v", i, err)
		}
	}
}
