//go:build windows

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/UzJu/Axivow/agent/internal/update"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	updateServiceStopTimeout  = 60 * time.Second
	updateServiceStartTimeout = 30 * time.Second
	updateSwapRetryInterval   = time.Second
	updateServicePollInterval = 200 * time.Millisecond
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

// applyUpdateFiles 等待服务真正停止后再换文件，启动失败时恢复旧二进制并
// 确保服务重新运行。Windows 的 sc.exe stop 只是发起停止请求，若立即
// sc start 会得到 1056（服务仍在运行/停止中），旧实现因此会把服务留在
// STOPPED 且不产生任何升级结果。
func applyUpdateFiles(target, newPath, previous, pending, service string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(service)
	if err != nil {
		return fmt.Errorf("打开服务 %s 失败: %w", service, err)
	}
	defer s.Close()

	const helperTask = "AxivowAgentHelper"
	if exec.Command("schtasks.exe", "/End", "/TN", helperTask).Run() == nil {
		defer exec.Command("schtasks.exe", "/Run", "/TN", helperTask).Run()
	}
	if err := stopService(s); err != nil {
		return err
	}
	if err := swapBinary(target, newPath, previous, pending); err != nil {
		_ = startService(s)
		return err
	}
	if err := startCandidate(s, pending); err != nil {
		// 新版本无法启动：恢复旧二进制，再尝试把服务拉回运行。
		if stopErr := stopService(s); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		_ = os.Remove(target)
		restoreErr := os.Rename(previous, target)
		if restoreErr != nil {
			return fmt.Errorf("启动新版本失败且恢复旧版本失败: %v; 启动错误: %w", restoreErr, err)
		}
		if markerErr := os.Rename(pending, target+".rolled-back"); markerErr != nil {
			fmt.Fprintln(os.Stderr, markerErr)
		}
		if startErr := startService(s); startErr != nil {
			return fmt.Errorf("启动新版本失败，已回滚但服务无法启动: %v; 回滚启动错误: %w", err, startErr)
		}
		return fmt.Errorf("启动新版本失败（已回滚并恢复服务）: %w", err)
	}
	return nil
}

func startCandidate(s *mgr.Service, pending string) error {
	if err := startService(s); err != nil {
		return err
	}
	deadline := time.Now().Add(update.ReadinessTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(pending); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == svc.Stopped {
			return errors.New("候选版本未确认就绪即退出")
		}
		time.Sleep(updateServicePollInterval)
	}
	return errors.New("候选版本就绪超时")
}

// stopService 主动停止服务并轮询到 STOPPED；已停止时直接返回。
func stopService(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}
	if st.State == svc.Stopped {
		return nil
	}
	if st.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return fmt.Errorf("停止服务失败: %w", err)
		}
	}
	deadline := time.Now().Add(updateServiceStopTimeout)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return fmt.Errorf("查询服务状态失败: %w", err)
		}
		if st.State == svc.Stopped {
			return nil
		}
		time.Sleep(updateServicePollInterval)
	}
	return errors.New("等待服务停止超时")
}

// startService 启动服务并轮询到 RUNNING；已在运行视为成功。
func startService(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}
	if st.State == svc.Running {
		return nil
	}
	var startErr error
	if st.State != svc.StartPending {
		if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			startErr = err
		}
	}
	deadline := time.Now().Add(updateServiceStartTimeout)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err == nil && st.State == svc.Running {
			return nil
		}
		time.Sleep(updateServicePollInterval)
	}
	if startErr != nil {
		return fmt.Errorf("启动服务失败: %w", startErr)
	}
	return errors.New("等待服务启动超时")
}

// swapBinary 反复尝试原子换文件，失败时保留可回滚的上一代槽位。
func swapBinary(target, newPath, previous, pending string) error {
	deadline := time.Now().Add(updateServiceStopTimeout)
	var lastErr error
	for {
		if err := trySwap(target, newPath, previous); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			_ = os.Remove(pending)
			return fmt.Errorf("替换可执行文件超时: %w", lastErr)
		}
		time.Sleep(updateSwapRetryInterval)
	}
}

// trySwap 把 target 移到 previous，再把 new 移到 target。原有的上一代回滚槽位
// 先改名为 .old 保留，只有新文件成功就位后才删除；任一步失败都会还原，
// 避免“回滚槽位已删、target 尚未备份”的窗口。
func trySwap(target, newPath, previous string) error {
	slotBackup := previous + ".old"
	_ = os.Remove(slotBackup)
	hadPrevious := os.Rename(previous, slotBackup) == nil
	if err := os.Rename(target, previous); err != nil {
		if hadPrevious {
			_ = os.Rename(slotBackup, previous)
		}
		return fmt.Errorf("备份当前可执行文件失败: %w", err)
	}
	if err := os.Rename(newPath, target); err != nil {
		_ = os.Rename(previous, target)
		if hadPrevious {
			_ = os.Rename(slotBackup, previous)
		}
		return fmt.Errorf("替换可执行文件失败: %w", err)
	}
	_ = os.Remove(slotBackup)
	return nil
}
