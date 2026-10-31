package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/config"
	httptransport "github.com/UzJu/Axivow/backend/internal/transport/http"
)

func RunAPI(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if logger == nil {
		logger = slog.Default()
	}
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httptransport.NewRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("Backend API 基础服务已启动", "address", cfg.HTTPAddr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func RunWorker(ctx context.Context, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("Backend Worker 基础进程已启动；尚未装配后台任务")
	<-ctx.Done()
	logger.Info("Backend Worker 正在退出")
	return nil
}
