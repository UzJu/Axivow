//go:build !windows

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/UzJu/Axivow/agent/internal/config"
)

// serviceName matches the Windows service name used by the install script.
const serviceName = "AxivowAgent"

// isWindowsServiceMode is always false outside Windows.
func isWindowsServiceMode() bool { return false }

// runWindowsService is a no-op outside Windows.
func runWindowsService(string, *slog.Logger, func(context.Context) error) (bool, error) {
	return false, nil
}

// newServiceLogger is only used in Windows service mode.
func newServiceLogger(config.Config) (*slog.Logger, func(), error) {
	return nil, func() {}, errors.New("仅 Windows 服务模式支持文件日志")
}
