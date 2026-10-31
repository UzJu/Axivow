package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	Backend   BackendConfig   `yaml:"backend"`
	State     StateConfig     `yaml:"state"`
	Discovery DiscoveryConfig `yaml:"discovery"`
}

// DiscoveryConfig lists extra workspace roots to scan for project-level
// settings, MCP declarations, Skills and prompts.
type DiscoveryConfig struct {
	WorkspaceRoots []string `yaml:"workspace_roots"`
}

type BackendConfig struct {
	// Endpoint is the HTTPS base URL of the Control Plane (enrollment, upload).
	Endpoint string `yaml:"endpoint"`
	// GRPCAddr is the host:port of the Agent gRPC control stream. The Agent
	// authenticates each RPC with its Bearer token; no client certificate is used.
	GRPCAddr string `yaml:"grpc_addr"`
}

// StateConfig holds local state paths. Relative paths are resolved against the
// config file's directory; identity material and the policy cache are written
// with 0600 permissions.
type StateConfig struct {
	IdentityDir     string `yaml:"identity_dir"`
	PolicyCacheFile string `yaml:"policy_cache_file"`
	EventSpoolFile  string `yaml:"event_spool_file"`
}

// Resolved paths, populated by Load.
func (c Config) IdentityDirPath() string { return c.State.IdentityDir }
func (c Config) PolicyCachePath() string { return c.State.PolicyCacheFile }
func (c Config) EventSpoolPath() string  { return c.State.EventSpoolFile }

func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("打开配置文件 %q: %w", path, err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)

	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("解析 YAML 配置文件 %q: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, fmt.Errorf("配置文件 %q 只能包含一个 YAML 文档", path)
		}
		return Config{}, fmt.Errorf("读取配置文件 %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("校验配置文件 %q: %w", path, err)
	}
	base := filepath.Dir(path)
	cfg.State.IdentityDir = resolve(base, cfg.State.IdentityDir)
	cfg.State.PolicyCacheFile = resolve(base, cfg.State.PolicyCacheFile)
	cfg.State.EventSpoolFile = resolve(base, cfg.State.EventSpoolFile)
	for i, root := range cfg.Discovery.WorkspaceRoots {
		cfg.Discovery.WorkspaceRoots[i] = resolve(base, root)
	}
	return cfg, nil
}

func resolve(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func (c Config) Validate() error {
	endpoint, err := url.ParseRequestURI(c.Backend.Endpoint)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return fmt.Errorf("backend.endpoint 必须是包含主机名且不含凭证、查询参数的 http/https URL")
	}
	if err := validateHostPort(c.Backend.GRPCAddr); err != nil {
		return err
	}
	if c.State.IdentityDir == "" || c.State.PolicyCacheFile == "" || c.State.EventSpoolFile == "" {
		return fmt.Errorf("state 缺少 identity_dir/policy_cache_file/event_spool_file")
	}
	return nil
}

func validateHostPort(addr string) error {
	if addr == "" {
		return errors.New("backend.grpc_addr 为必填项")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return fmt.Errorf("backend.grpc_addr 格式无效: %v", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("backend.grpc_addr 端口必须在 1 到 65535 之间")
	}
	return nil
}
