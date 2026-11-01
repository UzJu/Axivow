//go:build windows

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"golang.org/x/sys/windows/svc"
)

// serviceName must match the service registered by the backend install script.
const serviceName = "AxivowAgent"

// serviceStopTimeout bounds how long a stop/shutdown request may take before
// the handler reports the service as stopped with an error.
const serviceStopTimeout = 20 * time.Second

// isWindowsServiceMode reports whether the process was started by the SCM.
func isWindowsServiceMode() bool {
	isService, err := svc.IsWindowsService()
	return err == nil && isService
}

// runWindowsService runs run under the Windows service control manager when
// the process was started as a service. The bool result reports whether the
// process ran as a service; when false the caller keeps console behavior.
func runWindowsService(name string, logger *slog.Logger, run func(context.Context) error) (bool, error) {
	if !isWindowsServiceMode() {
		return false, nil
	}
	handler := &serviceHandler{logger: logger, run: run}
	if err := svc.Run(name, handler); err != nil {
		return true, fmt.Errorf("运行 Windows 服务 %q：%w", name, err)
	}
	return true, handler.runErr()
}

// newServiceLogger writes JSON logs to stdout and appends to the agent.log
// next to the policy cache, because the SCM discards service stdout.
func newServiceLogger(cfg config.Config) (*slog.Logger, func(), error) {
	dir := filepath.Dir(cfg.PolicyCachePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, func() {}, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "agent.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, func() {}, err
	}
	handler := slog.NewMultiHandler(
		slog.NewJSONHandler(os.Stdout, nil),
		slog.NewJSONHandler(file, nil),
	)
	return slog.New(handler), func() { _ = file.Close() }, nil
}

// serviceHandler maps the Agent lifecycle onto SCM status transitions.
type serviceHandler struct {
	logger *slog.Logger
	run    func(context.Context) error
	mu     sync.Mutex
	err    error
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()

	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- current
	for {
		select {
		case err := <-done:
			return h.stopped(status, err)
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- current
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case err := <-done:
					return h.stopped(status, err)
				case <-time.After(serviceStopTimeout):
					err := fmt.Errorf("等待 Agent 退出超过 %s", serviceStopTimeout)
					h.setRunErr(err)
					h.logger.Error("Windows 服务停止超时", "error", err)
					status <- svc.Status{State: svc.Stopped, Win32ExitCode: 1}
					return false, 1
				}
			}
		}
	}
}

func (h *serviceHandler) stopped(status chan<- svc.Status, err error) (bool, uint32) {
	if err != nil {
		h.setRunErr(err)
		h.logger.Error("Agent 服务退出", "error", err)
		status <- svc.Status{State: svc.Stopped, Win32ExitCode: 1}
		return false, 1
	}
	h.logger.Info("Agent 服务已停止")
	status <- svc.Status{State: svc.Stopped}
	return false, 0
}

func (h *serviceHandler) setRunErr(err error) {
	h.mu.Lock()
	h.err = err
	h.mu.Unlock()
}

func (h *serviceHandler) runErr() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}
