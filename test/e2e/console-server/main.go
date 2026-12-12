// Command console-server serves the built console and reverse-proxies /api to
// one Backend origin. It exists for cross-platform E2E: the same binary runs on
// Linux, Windows and macOS without Node or a container runtime.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type config struct {
	Listen    string `yaml:"listen"`
	StaticDir string `yaml:"static_dir"`
	APIOrigin string `yaml:"api_origin"`
}

func main() {
	configPath := flag.String("config", "console.yaml", "YAML 配置文件路径")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := loadConfig(*configPath)
	if err != nil {
		logger.Error("加载控制台配置失败", "error", err)
		os.Exit(2)
	}
	handler, err := newHandler(cfg)
	if err != nil {
		logger.Error("构建控制台 handler 失败", "error", err)
		os.Exit(2)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	logger.Info("控制台边缘服务已启动", "listen", cfg.Listen, "static", cfg.StaticDir, "api", cfg.APIOrigin)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("控制台边缘服务退出", "error", err)
		os.Exit(1)
	}
}

func loadConfig(path string) (config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return config{}, fmt.Errorf("读取 %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var cfg config
	if err := dec.Decode(&cfg); err != nil {
		return config{}, fmt.Errorf("解析 %s: %w", path, err)
	}
	if cfg.Listen == "" || cfg.StaticDir == "" || cfg.APIOrigin == "" {
		return config{}, fmt.Errorf("listen、static_dir、api_origin 均为必填")
	}
	origin, err := url.Parse(cfg.APIOrigin)
	if err != nil || origin.Scheme == "" || origin.Host == "" {
		return config{}, fmt.Errorf("api_origin 必须是绝对 URL")
	}
	return cfg, nil
}

func newHandler(cfg config) (http.Handler, error) {
	origin, err := url.Parse(cfg.APIOrigin)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(origin)
	fileServer := http.FileServer(http.Dir(cfg.StaticDir))
	mux := http.NewServeMux()
	mux.Handle("/api/", proxy)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// SPA 路由回退到 index.html；真实文件直接返回。
		clean := filepath.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		target := filepath.Join(cfg.StaticDir, clean)
		if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(cfg.StaticDir, "index.html"))
	})
	return mux, nil
}
