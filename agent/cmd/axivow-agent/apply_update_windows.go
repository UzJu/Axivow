//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// runApplyUpdate is the detached updater entry point. It is intentionally not
// documented in normal usage: the Agent starts it with a staged binary.
func runApplyUpdate(args []string) {
	fs := flag.NewFlagSet("__apply-update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	target := fs.String("target", "", "目标可执行文件")
	newPath := fs.String("new", "", "暂存的新版本")
	previous := fs.String("previous", "", "回滚槽位")
	pending := fs.String("pending", "", "待验证标记")
	service := fs.String("service", "AxivowAgent", "Windows 服务名")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if *target == "" || *newPath == "" || *previous == "" || *pending == "" {
		fmt.Fprintln(os.Stderr, "Axivow 更新：缺少参数")
		os.Exit(2)
	}
	if err := applyUpdateFiles(*target, *newPath, *previous, *pending, *service); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow 更新失败：", err)
		os.Exit(1)
	}
}

func applyUpdateFiles(target, newPath, previous, pending, service string) error {
	run := func(name string, args ...string) error {
		cmd := exec.Command(name, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Run()
	}
	_ = run("sc.exe", "stop", service)

	// Wait until the service releases the executable, then move it aside. The
	// pending marker stays in place on success so the new binary can confirm
	// the version; it is removed on every failure path.
	deadline := time.Now().Add(60 * time.Second)
	for {
		_ = os.Remove(previous)
		if err := os.Rename(target, previous); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = run("sc.exe", "start", service)
			return fmt.Errorf("等待服务停止超时")
		}
		time.Sleep(time.Second)
	}
	if err := os.Rename(newPath, target); err != nil {
		_ = os.Rename(previous, target)
		_ = os.Remove(pending)
		_ = run("sc.exe", "start", service)
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	if err := run("sc.exe", "start", service); err != nil {
		_ = os.Remove(target)
		_ = os.Rename(previous, target)
		_ = os.Remove(pending)
		_ = run("sc.exe", "start", service)
		return fmt.Errorf("启动服务失败: %w", err)
	}
	return nil
}
