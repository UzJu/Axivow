package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"go.yaml.in/yaml/v3"
)

type configuration struct {
	Listen       string `yaml:"listen"`
	CertFile     string `yaml:"cert_file"`
	KeyFile      string `yaml:"key_file"`
	ClientCAFile string `yaml:"client_ca_file"`
	Docker       string `yaml:"docker"`
	Image        string `yaml:"image"`
	ModelsFile   string `yaml:"models_file"`
	ModelProfile string `yaml:"model_profile"`
	// Concurrency 是同一 Runner 进程允许并行执行的容器数；0 使用默认值 2。
	Concurrency int `yaml:"concurrency"`
}

func run(ctx context.Context, path string) error {
	if runtime.GOOS != "linux" {
		return errors.New("Runner 仅支持专用 Linux 节点")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := yaml.NewDecoder(io.LimitReader(file, 128<<10))
	decoder.KnownFields(true)
	var c configuration
	if err := decoder.Decode(&c); err != nil {
		return errors.New("Runner 配置无效")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("Runner 配置包含多个文档")
	}
	if c.Listen == "" || c.CertFile == "" || c.KeyFile == "" || c.ClientCAFile == "" || c.ModelsFile == "" {
		return errors.New("Runner 缺少监听、TLS 或模型配置")
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(filepath.Dir(path), p)
	}
	ca, err := os.ReadFile(resolve(c.ClientCAFile))
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return errors.New("客户端 CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(resolve(c.CertFile), resolve(c.KeyFile))
	if err != nil {
		return errors.New("Runner 证书不可读取")
	}
	models, err := modelprovider.NewManager(resolve(c.ModelsFile), modelprovider.Config{})
	if err != nil {
		return err
	}
	concurrency := c.Concurrency
	if concurrency == 0 {
		concurrency = sandbox.DefaultConcurrency
	}
	if concurrency < 1 || concurrency > sandbox.MaxConcurrency {
		return fmt.Errorf("Runner concurrency 必须在 1 到 %d 之间，实际 %d", sandbox.MaxConcurrency, concurrency)
	}
	runner, err := sandbox.NewRunner(c.Docker, c.Image, c.ModelProfile, models, concurrency)
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := runner.ValidateCapacity(startup); err != nil {
		return err
	}
	if err := runner.Cleanup(startup); err != nil {
		return errors.New("Runner 容器对账失败")
	}
	server := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Addr: c.Listen, Handler: runner.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 6 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}}
	go func() {
		<-ctx.Done()
		shutdown, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		_ = server.Shutdown(shutdown)
	}()
	err = server.ListenAndServeTLS("", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func main() {
	path := flag.String("config", "configs/sandbox-runner.yaml", "Runner YAML 配置")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path); err != nil {
		slog.Error("Runner 启动或运行失败", "error", err)
		os.Exit(1)
	}
}
