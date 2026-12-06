package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/sandbox/egress"
)

type configuration struct {
	Listen         string          `yaml:"listen"`
	TimeoutSeconds int             `yaml:"timeout_seconds"`
	Policies       []egress.Policy `yaml:"policies"`
	Manager        managerConfig   `yaml:"manager"`
}

type managerConfig struct {
	URL             string `yaml:"url"`
	CAFile          string `yaml:"ca_file"`
	CertFile        string `yaml:"cert_file"`
	KeyFile         string `yaml:"key_file"`
	TimeoutSeconds  int    `yaml:"timeout_seconds"`
	CacheTTLSeconds int    `yaml:"cache_ttl_seconds"`
}

func loadConfiguration(path string) (configuration, error) {
	f, err := os.Open(path)
	if err != nil {
		return configuration{}, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	var cfg configuration
	if err := dec.Decode(&cfg); err != nil {
		return configuration{}, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return configuration{}, errors.New("配置文件只能包含一个 YAML 文档")
	}
	if cfg.Listen == "" {
		return configuration{}, errors.New("listen 必填")
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = 30
	}
	if cfg.TimeoutSeconds < 1 || cfg.TimeoutSeconds > 300 {
		return configuration{}, errors.New("timeout_seconds 必须在 1 到 300 之间")
	}
	base := filepath.Dir(path)
	cfg.Manager.CAFile = resolve(base, cfg.Manager.CAFile)
	cfg.Manager.CertFile = resolve(base, cfg.Manager.CertFile)
	cfg.Manager.KeyFile = resolve(base, cfg.Manager.KeyFile)
	if cfg.Manager.URL != "" {
		if cfg.Manager.TimeoutSeconds == 0 {
			cfg.Manager.TimeoutSeconds = 5
		}
		if cfg.Manager.CacheTTLSeconds == 0 {
			cfg.Manager.CacheTTLSeconds = 30
		}
		if cfg.Manager.CAFile == "" || cfg.Manager.CertFile == "" || cfg.Manager.KeyFile == "" {
			return configuration{}, errors.New("manager URL 配置时 ca_file、cert_file、key_file 必填")
		}
		if cfg.Manager.TimeoutSeconds < 1 || cfg.Manager.TimeoutSeconds > 30 {
			return configuration{}, errors.New("manager timeout_seconds 必须在 1 到 30 之间")
		}
		if cfg.Manager.CacheTTLSeconds < 1 || cfg.Manager.CacheTTLSeconds > 300 {
			return configuration{}, errors.New("manager cache_ttl_seconds 必须在 1 到 300 之间")
		}
	}
	return cfg, nil
}

func resolve(base, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func main() {
	configPath := flag.String("config", "configs/egress-gateway.yaml", "YAML 配置文件路径")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfiguration(*configPath)
	if err != nil {
		logger.Error("加载 Egress Gateway 配置失败", "error", err)
		os.Exit(2)
	}
	proxy := &egress.Proxy{Engine: egress.NewEngine(cfg.Policies), Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second}
	if cfg.Manager.URL != "" {
		source, err := egress.NewManagerSource(egress.ManagerSourceConfig{
			URL: cfg.Manager.URL, CAFile: cfg.Manager.CAFile, CertFile: cfg.Manager.CertFile,
			KeyFile: cfg.Manager.KeyFile, Timeout: time.Duration(cfg.Manager.TimeoutSeconds) * time.Second,
			CacheTTL: time.Duration(cfg.Manager.CacheTTLSeconds) * time.Second,
		})
		if err != nil {
			logger.Error("初始化 Egress 策略源失败", "error", err)
			os.Exit(2)
		}
		proxy.Engine.SetSource(source)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(proxy.Engine.MetricsText()))
	})
	mux.Handle("/", proxy)
	server := &http.Server{Addr: cfg.Listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		logger.Info("Egress Gateway 启动", "listen", cfg.Listen, "policies", len(cfg.Policies))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("Egress Gateway 退出", "error", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}
