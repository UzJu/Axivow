package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
	"github.com/UzJu/Axivow/backend/internal/sandbox/worker"
)

func publishRunnerStatus(ctx context.Context, socket string, harness *worker.Harness, logger *slog.Logger) {
	path := sandbox.RunnerStatusPath(socket)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		status := harness.RunnerStatus(probe)
		cancel()
		if err := writeRunnerStatus(path, status); err != nil {
			logger.Warn("写入 Skill Runner 状态失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func writeRunnerStatus(path string, status protocol.WorkerStatus) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".status-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(status)
	if err == nil {
		err = file.Chmod(0644)
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
