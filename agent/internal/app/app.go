package app

import (
	"context"
	"log/slog"

	"github.com/UzJu/Axivow/agent/internal/config"
)

// App 装配 Agent 的通用生命周期与 adapter 注册表。
type App struct {
	logger  *slog.Logger
	version string
	config  config.Config
}

func New(logger *slog.Logger, version string, cfg config.Config) *App {
	if logger == nil {
		logger = slog.Default()
	}
	return &App{logger: logger, version: version, config: cfg}
}

// Run 启动 Agent 生命周期。具体发现、策略、采集和上报能力由后续模块提供。
func (a *App) Run(ctx context.Context) error {
	a.logger.Info("Axivow Agent 基础进程已启动", "version", a.version, "backend_endpoint", a.config.Backend.Endpoint)
	<-ctx.Done()
	a.logger.Info("Axivow Agent 正在退出")
	return nil
}
