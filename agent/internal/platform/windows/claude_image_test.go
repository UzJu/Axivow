//go:build windows

package windows

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMappedProcessImageRejectsFileReplacedAfterStart(t *testing.T) {
	if os.Getenv("AXIVOW_MAPPED_IMAGE_TEST_CHILD") == "1" {
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "claude.exe")
	old := filepath.Join(dir, "original.exe")
	content, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(path, "-test.run=^TestMappedProcessImageRejectsFileReplacedAfterStart$")
	child.Env = append(os.Environ(), "AXIVOW_MAPPED_IMAGE_TEST_CHILD=1")
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = child.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		ready <- s.Scan() && s.Text() == "ready"
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("test subprocess did not start")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("test subprocess startup timed out")
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, uint32(child.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(proc)
	matches := func(p string) bool {
		t.Helper()
		name, err := windows.UTF16PtrFromString(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_EXECUTE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(f)
		return sameProcessImage(proc, f)
	}
	if !matches(path) {
		t.Fatal("kernel did not match the actual running image")
	}
	if path, id := pinnedClaudeImage(proc, path); path != "" || id != "" {
		t.Fatal("renamed Axivow test image was accepted as Claude")
	}
	if err := os.Rename(path, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if matches(path) || !matches(old) {
		t.Fatal("kernel confused the original mapped image with an identical replacement")
	}
	t.Log("original file matched, byte-identical replacement rejected, unsigned lookalike rejected")
}
