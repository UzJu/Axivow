package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Duration parses a human-readable duration string (e.g. "30m", "12h") from
// YAML so the file stays readable while validation stays strict.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("无效的时长 %q: %w", s, err)
	}
	if parsed <= 0 {
		return fmt.Errorf("时长必须为正数: %q", s)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) D() time.Duration { return time.Duration(d) }

// Config is the Backend runtime configuration, loaded exclusively from a
// strictly validated YAML file. No environment variable overrides it.
type Config struct {
	HTTPAddr   string     `yaml:"http_addr"`
	Database   Database   `yaml:"database"`
	Session    Session    `yaml:"session"`
	Auth       Auth       `yaml:"auth"`
	Enrollment Enrollment `yaml:"enrollment"`
	Assets     Assets     `yaml:"assets"`
}

// Database holds the PostgreSQL connection. Password is never stored in YAML;
// it is read at startup from a permission-restricted secret file referenced by
// PasswordFile.
type Database struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Name         string `yaml:"name"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	SSLMode      string `yaml:"ssl_mode"`
	// Password is populated by Load from PasswordFile; never decoded from YAML.
	Password string `yaml:"-"`
}

// Session controls web session lifetime and idle timeout.
type Session struct {
	IdleTimeout     Duration `yaml:"idle_timeout"`
	AbsoluteTimeout Duration `yaml:"absolute_timeout"`
}

// Auth controls login rate limiting and lockout.
type Auth struct {
	LoginMaxFailures   int      `yaml:"login_max_failures"`
	LoginFailureWindow Duration `yaml:"login_failure_window"`
	LoginLockDuration  Duration `yaml:"login_lock_duration"`
}

// Enrollment controls one-time enrollment token lifetime.
type Enrollment struct {
	TokenTTL Duration `yaml:"token_ttl"`
}

// Assets controls Skill content upload limits.
type Assets struct {
	SkillUploadMaxBytes int64 `yaml:"skill_upload_max_bytes"`
}

// Load reads and strictly validates the YAML config at path, then loads the
// database password from the referenced secret file (resolved relative to the
// config file's directory).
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

	if err := cfg.validate(path); err != nil {
		return Config{}, err
	}

	secretPath := cfg.Database.PasswordFile
	if !filepath.IsAbs(secretPath) {
		secretPath = filepath.Join(filepath.Dir(path), secretPath)
	}
	password, err := readSecret(secretPath)
	if err != nil {
		return Config{}, fmt.Errorf("读取数据库密码 Secret 文件: %w", err)
	}
	cfg.Database.Password = password

	return cfg, nil
}

func (c Config) validate(path string) error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("配置文件 %q 缺少必填项 http_addr", path)
	}
	_, port, err := net.SplitHostPort(c.HTTPAddr)
	if err != nil {
		return fmt.Errorf("配置文件 %q 的 http_addr 格式无效: %w", path, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("配置文件 %q 的 http_addr 端口必须在 1 到 65535 之间", path)
	}

	if c.Database.Host == "" || c.Database.Name == "" || c.Database.User == "" {
		return fmt.Errorf("配置文件 %q 的 database 缺少 host/name/user 必填项", path)
	}
	if c.Database.Port < 1 || c.Database.Port > 65535 {
		return fmt.Errorf("配置文件 %q 的 database.port 必须在 1 到 65535 之间", path)
	}
	if c.Database.PasswordFile == "" {
		return fmt.Errorf("配置文件 %q 的 database.password_file 为必填项", path)
	}
	if c.Database.SSLMode == "" {
		return fmt.Errorf("配置文件 %q 的 database.ssl_mode 为必填项", path)
	}

	if c.Session.IdleTimeout.D() <= 0 || c.Session.AbsoluteTimeout.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 session 时长必须为正数", path)
	}
	if c.Session.AbsoluteTimeout.D() < c.Session.IdleTimeout.D() {
		return fmt.Errorf("配置文件 %q 的 session.absolute_timeout 不能小于 idle_timeout", path)
	}

	if c.Auth.LoginMaxFailures <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth.login_max_failures 必须为正数", path)
	}
	if c.Auth.LoginFailureWindow.D() <= 0 || c.Auth.LoginLockDuration.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth 时长必须为正数", path)
	}
	if c.Enrollment.TokenTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 enrollment.token_ttl 必须为正数", path)
	}
	if c.Assets.SkillUploadMaxBytes <= 0 {
		return fmt.Errorf("配置文件 %q 的 assets.skill_upload_max_bytes 必须为正数", path)
	}
	return nil
}

// readSecret reads a secret file, trimming surrounding whitespace and
// rejecting empty content.
func readSecret(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return "", fmt.Errorf("Secret 文件 %q 内容为空", path)
	}
	return value, nil
}
