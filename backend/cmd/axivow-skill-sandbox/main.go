package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox/worker"
	"go.yaml.in/yaml/v3"
)

const backendUID = 65532

type configuration struct {
	Socket       string `yaml:"socket"`
	Image        string `yaml:"image"`
	ModelsFile   string `yaml:"models_file"`
	ModelProfile string `yaml:"model_profile"`
	Concurrency  int    `yaml:"concurrency"`
}

func main() {
	path := flag.String("config", "/etc/axivow/skill-sandbox.yaml", "YAML 配置文件")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *path, logger); err != nil {
		logger.Error("Skill 沙箱 Runner 退出", "error", err)
		os.Exit(1)
	}
}

func loadConfig(path string) (configuration, error) {
	var cfg configuration
	file, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer file.Close()
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return cfg, errors.New("Skill 沙箱配置必须为单个 YAML 文档")
	}
	if !filepath.IsAbs(cfg.Socket) || len(cfg.Socket) > 100 || !filepath.IsAbs(cfg.ModelsFile) || cfg.Concurrency < 1 {
		return cfg, errors.New("请配置 socket 与 models_file 的绝对路径及正数 concurrency")
	}
	return cfg, nil
}

func run(ctx context.Context, path string, logger *slog.Logger) error {
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	const docker = "/usr/local/bin/docker"
	models, err := modelprovider.NewManager(cfg.ModelsFile, modelprovider.Config{})
	if err != nil {
		return err
	}
	harness, err := worker.NewHarness(docker, cfg.Image, cfg.ModelProfile, models, cfg.Concurrency, "runc")
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := worker.VerifyRuntime(startup, docker, "runc", ""); err != nil {
		return err
	}
	if err := harness.ValidateCapacity(startup); err != nil {
		return err
	}
	if err := harness.CheckImage(startup); err != nil {
		return err
	}
	listener, err := listen(cfg.Socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{
		Handler: worker.NewAssessmentRunner(harness), BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 7 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	go publishRunnerStatus(ctx, cfg.Socket, harness, logger)
	logger.Info("Skill 沙箱 Runner 就绪", "concurrency", cfg.Concurrency, "image", cfg.Image)
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, done := context.WithTimeout(context.Background(), 80*time.Second)
		defer done()
		return server.Shutdown(shutdown)
	}
}

func listen(path string) (net.Listener, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("Runner socket 路径已被普通文件占用")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			conn.Close()
			return nil, errors.New("已有 Runner 使用该 socket")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chown(path, backendUID, backendUID); err == nil {
		err = os.Chmod(path, 0o660)
	}
	if err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}
