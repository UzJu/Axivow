package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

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

	cfg.applyDefaults()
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

	resolveTLSPaths(path, &cfg.TLS)
	resolveTLSPaths(path, &cfg.GRPCTLS)

	if cfg.PolicySigning.KeyFile == "" {
		return Config{}, fmt.Errorf("配置文件 %q 缺少 policy_signing.key_file", path)
	}
	policyKey := cfg.PolicySigning.KeyFile
	if !filepath.IsAbs(policyKey) {
		policyKey = filepath.Join(filepath.Dir(path), policyKey)
	}
	cfg.PolicySigning.KeyPath = filepath.Clean(policyKey)
	if cfg.Gateway.TokenFile != "" {
		tokenPath := cfg.Gateway.TokenFile
		if !filepath.IsAbs(tokenPath) {
			tokenPath = filepath.Join(filepath.Dir(path), tokenPath)
		}
		cfg.Gateway.TokenPath = filepath.Clean(tokenPath)
	}
	base := filepath.Dir(path)
	bundleToken, err := resolveScopedToken(base, "bundle_token_file", cfg.Gateway.BundleTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.BundleTokenPath = bundleToken
	credentialToken, err := resolveScopedToken(base, "credential_token_file", cfg.Gateway.CredentialTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.CredentialTokenPath = credentialToken
	ingestToken, err := resolveScopedToken(base, "ingest_token_file", cfg.Gateway.IngestTokenFile)
	if err != nil {
		return Config{}, err
	}
	cfg.Gateway.IngestTokenPath = ingestToken
	if cfg.Gateway.KEKFile != "" {
		kekPath := cfg.Gateway.KEKFile
		if !filepath.IsAbs(kekPath) {
			kekPath = filepath.Join(filepath.Dir(path), kekPath)
		}
		cfg.Gateway.KEKPath = filepath.Clean(kekPath)
	}
	if cfg.Gateway.PreviousKEKFile != "" {
		cfg.Gateway.PreviousKEKPath = resolvePath(filepath.Dir(path), cfg.Gateway.PreviousKEKFile)
	}
	if cfg.AgentReleases.Dir != "" {
		relDir := cfg.AgentReleases.Dir
		if !filepath.IsAbs(relDir) {
			relDir = filepath.Join(filepath.Dir(path), relDir)
		}
		cfg.AgentReleases.DirPath = filepath.Clean(relDir)
	}
	if cfg.AgentReleases.UploadsDir != "" {
		upDir := cfg.AgentReleases.UploadsDir
		if !filepath.IsAbs(upDir) {
			upDir = filepath.Join(filepath.Dir(path), upDir)
		}
		cfg.AgentReleases.UploadsDirPath = filepath.Clean(upDir)
	}
	if cfg.AgentReleases.PublicKeyFile != "" {
		keyPath := resolvePath(filepath.Dir(path), cfg.AgentReleases.PublicKeyFile)
		if _, err := os.Stat(keyPath); err != nil {
			return Config{}, fmt.Errorf("读取 agent_releases.public_key_file: %w", err)
		}
		cfg.AgentReleases.PublicKeyPath = keyPath
	}
	if cfg.Installer.SecretFile != "" {
		secretPath := cfg.Installer.SecretFile
		if !filepath.IsAbs(secretPath) {
			secretPath = filepath.Join(filepath.Dir(path), secretPath)
		}
		cfg.Installer.SecretPath = filepath.Clean(secretPath)
	} else {
		cfg.Installer.SecretPath = filepath.Join(filepath.Dir(path), "install-key-secret")
	}
	if cfg.Audit.ExportDir != "" {
		cfg.Audit.ExportDirPath = filepath.Clean(cfg.Audit.ExportDir)
	}

	if cfg.Sandbox.Manager.URL != "" {
		base := filepath.Dir(path)
		cfg.Sandbox.Manager.CAFile = resolvePath(base, cfg.Sandbox.Manager.CAFile)
		cfg.Sandbox.Manager.CertFile = resolvePath(base, cfg.Sandbox.Manager.CertFile)
		cfg.Sandbox.Manager.KeyFile = resolvePath(base, cfg.Sandbox.Manager.KeyFile)
	}
	if err := cfg.loadModels(path); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// resolveTLSPaths makes certificate paths relative to the config file and
// stores the cleaned absolute paths used at startup.
func resolveTLSPaths(configPath string, t *TLS) {
	if !t.Enabled {
		return
	}
	base := filepath.Dir(configPath)
	t.CertPath = resolvePath(base, t.CertFile)
	t.KeyPath = resolvePath(base, t.KeyFile)
}

func resolvePath(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(base, p))
}

// resolveScopedToken resolves an optional gateway scoped token file and
// verifies it can be read and is non-empty at startup. An empty configured
// path means "not configured" and returns "" so the caller falls back to the
// main control token; a configured but missing/empty file is an error rather
// than a silent fallback.
func resolveScopedToken(base, field, path string) (string, error) {
	if path == "" {
		return "", nil
	}
	resolved := resolvePath(base, path)
	if _, err := readSecret(resolved); err != nil {
		return "", fmt.Errorf("读取 gateway.%s %s: %w", field, resolved, err)
	}
	return resolved, nil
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
