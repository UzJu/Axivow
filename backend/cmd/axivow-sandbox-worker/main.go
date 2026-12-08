package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox/netd"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
	"github.com/UzJu/Axivow/backend/internal/sandbox/worker"
)

type configuration struct {
	Listen           string               `yaml:"listen"`
	CertFile         string               `yaml:"cert_file"`
	KeyFile          string               `yaml:"key_file"`
	ClientCAFile     string               `yaml:"client_ca_file"`
	ManagerURL       string               `yaml:"manager_url"`
	AdvertiseURL     string               `yaml:"advertise_url"`
	WorkerID         string               `yaml:"worker_id"`
	HeartbeatSeconds int                  `yaml:"heartbeat_seconds"`
	Docker           string               `yaml:"docker"`
	Runtimes         []string             `yaml:"runtimes"`
	Image            string               `yaml:"image"`
	ModelsFile       string               `yaml:"models_file"`
	Models           modelprovider.Config `yaml:"models"`
	ModelProfile     string               `yaml:"model_profile"`
	Concurrency      int                  `yaml:"concurrency"`
	MaxSandboxes     int                  `yaml:"max_sandboxes"`
	ImageAllowlist   []string             `yaml:"image_allowlist"`
	SeccompProfile   string               `yaml:"seccomp_profile"`
	AppArmorProfile  string               `yaml:"apparmor_profile"`
	WorkspaceRoot    string               `yaml:"workspace_root"`
	EgressNetwork    string               `yaml:"egress_network"`
	EgressProxy      string               `yaml:"egress_proxy"`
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
	base := filepath.Dir(path)
	cfg.CertFile = resolve(base, cfg.CertFile)
	cfg.KeyFile = resolve(base, cfg.KeyFile)
	cfg.ClientCAFile = resolve(base, cfg.ClientCAFile)
	if cfg.ModelsFile != "" {
		cfg.ModelsFile = resolve(base, cfg.ModelsFile)
	}
	if cfg.Docker == "" {
		cfg.Docker = "/usr/bin/docker"
	}
	if cfg.HeartbeatSeconds == 0 {
		cfg.HeartbeatSeconds = 15
	}
	if cfg.MaxSandboxes <= 0 {
		cfg.MaxSandboxes = 4
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	if cfg.Listen == "" || cfg.CertFile == "" || cfg.KeyFile == "" || cfg.ClientCAFile == "" {
		return configuration{}, errors.New("listen、cert_file、key_file、client_ca_file 必填")
	}
	if cfg.ManagerURL == "" || cfg.AdvertiseURL == "" || cfg.WorkerID == "" {
		return configuration{}, errors.New("manager_url、advertise_url、worker_id 必填")
	}
	if !strings.HasPrefix(cfg.ManagerURL, "https://") || !strings.HasPrefix(cfg.AdvertiseURL, "https://") {
		return configuration{}, errors.New("manager_url 与 advertise_url 必须是 https")
	}
	if cfg.HeartbeatSeconds < 5 || cfg.HeartbeatSeconds > 60 {
		return configuration{}, errors.New("heartbeat_seconds 必须在 5 到 60 之间")
	}
	if len(cfg.Runtimes) == 0 || len(cfg.ImageAllowlist) == 0 || cfg.ModelProfile == "" {
		return configuration{}, errors.New("runtimes、image_allowlist、model_profile 必填")
	}
	if cfg.WorkspaceRoot == "" {
		return configuration{}, errors.New("workspace_root 必填（Session/Persistent 工作区不能落到进程当前目录）")
	}
	if (cfg.EgressNetwork == "") != (cfg.EgressProxy == "") {
		return configuration{}, errors.New("egress_network 与 egress_proxy 必须同时配置或同时留空")
	}
	if cfg.EgressProxy != "" {
		u, err := url.Parse(cfg.EgressProxy)
		if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" || u.User != nil {
			return configuration{}, errors.New("egress_proxy 必须是不含凭据、带端口的 http 代理地址")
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
	configPath := flag.String("config", "configs/sandbox-worker.yaml", "YAML 配置文件路径")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfiguration(*configPath)
	if err != nil {
		logger.Error("加载 Sandbox Worker 配置失败", "error", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runtimeInfo := map[string]protocol.RuntimeInfo{}
	var capabilities []string
	selfTestImage := cfg.ImageAllowlist[0]
	for _, name := range cfg.Runtimes {
		info, err := worker.VerifyRuntime(ctx, cfg.Docker, name, selfTestImage)
		if err != nil {
			logger.Warn("runtime 校验失败，能力被禁用", "runtime", name, "error", err)
			continue
		}
		runtimeInfo[name] = info
		// runc 与 kata 都支持 task/session/persistent；差异在隔离强度，
		// 不在工作区挂载能力。
		capabilities = append(capabilities, name, "task", "session", "persistent")
	}
	if len(runtimeInfo) == 0 {
		logger.Error("没有可用 runtime，Worker 拒绝启动")
		os.Exit(1)
	}
	if cfg.EgressNetwork != "" && cfg.EgressProxy != "" {
		capabilities = append(capabilities, "egress")
	}
	executor, err := worker.NewExecutor(cfg.Docker, cfg.Runtimes, cfg.ImageAllowlist)
	if err != nil {
		logger.Error("初始化执行器失败", "error", err)
		os.Exit(1)
	}
	for name, info := range runtimeInfo {
		executor.SetRuntimeInfo(name, info)
	}
	for _, name := range cfg.Runtimes {
		_, ok := runtimeInfo[name]
		executor.MarkRuntimeVerify(ok)
	}
	executor.SetSecurityProfiles(cfg.SeccompProfile, cfg.AppArmorProfile)
	executor.SetWorkspaceRoot(cfg.WorkspaceRoot)
	executor.SetEgressNetwork(cfg.EgressNetwork, cfg.EgressProxy)
	executor.SetNetd(netd.New())
	models, err := modelprovider.NewManager(cfg.ModelsFile, cfg.Models)
	if err != nil {
		logger.Error("加载模型配置失败", "error", err)
		os.Exit(1)
	}
	harnessRuntime := "runc"
	if _, ok := runtimeInfo["runc"]; !ok {
		harnessRuntime = "kata"
	}
	harness, err := worker.NewHarness(cfg.Docker, cfg.ImageAllowlist[0], cfg.ModelProfile, models, cfg.Concurrency, harnessRuntime)
	if err != nil {
		logger.Error("初始化评估 Harness 失败", "error", err)
		os.Exit(1)
	}
	if err := harness.ValidateCapacity(ctx); err != nil {
		logger.Error("Sandbox Worker 节点容量不足", "error", err)
		os.Exit(1)
	}
	status := func(context.Context) (protocol.WorkerStatus, error) {
		primary := protocol.RuntimeInfo{}
		if info, ok := runtimeInfo["runc"]; ok {
			primary = info
		} else {
			primary = runtimeInfo["kata"]
		}
		return protocol.WorkerStatus{
			ID: cfg.WorkerID, State: "ready", Runtime: primary, Runtimes: runtimeInfo,
			Capabilities: capabilities, MaxSandboxes: cfg.MaxSandboxes,
			ActiveSandboxes: activeSandboxes(ctx, cfg.Docker), LastHeartbeat: time.Now(),
		}, nil
	}
	handler := worker.NewHandler(logger, executor, harness, status)
	tlsConfig, err := workerTLS(cfg.CertFile, cfg.KeyFile, cfg.ClientCAFile)
	if err != nil {
		logger.Error("加载 Worker TLS 失败", "error", err)
		os.Exit(1)
	}
	server := &http.Server{Addr: cfg.Listen, Handler: handler, TLSConfig: tlsConfig,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 10 * time.Minute, IdleTimeout: 30 * time.Second}
	go func() {
		logger.Info("Sandbox Worker 启动", "listen", cfg.Listen, "runtimes", capabilities)
		if err := server.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("Sandbox Worker 退出", "error", err)
			stop()
		}
	}()
	client, err := managerHTTPClient(cfg.ClientCAFile, cfg.CertFile, cfg.KeyFile)
	if err != nil {
		logger.Error("初始化 Manager 客户端失败", "error", err)
		os.Exit(1)
	}
	heartbeat := func() {
		st, _ := status(ctx)
		st.Address = cfg.AdvertiseURL
		st.NodeName = hostname()
		if err := worker.Register(ctx, client, cfg.ManagerURL, st); err != nil {
			logger.Warn("Worker 注册/心跳失败", "error", err)
			return
		}
		executor.MarkHeartbeat()
	}
	heartbeat()
	ticker := time.NewTicker(time.Duration(cfg.HeartbeatSeconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdown)
			return
		case <-ticker.C:
			heartbeat()
		}
	}
}

func activeSandboxes(ctx context.Context, docker string) int {
	cmd := exec.CommandContext(ctx, docker, "ps", "-q", "--filter", "label=axivow.sandbox=true")
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	return len(strings.Fields(string(out)))
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

func managerHTTPClient(caFile, certFile, keyFile string) (*http.Client, error) {
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert}}},
		Timeout: 30 * time.Second}, nil
}

func workerTLS(certFile, keyFile, clientCAFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(clientCAFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("客户端 CA 无效")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}, nil
}
