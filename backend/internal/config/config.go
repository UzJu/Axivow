package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	HTTPAddr string `yaml:"http_addr"`
}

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
	if cfg.HTTPAddr == "" {
		return Config{}, fmt.Errorf("配置文件 %q 缺少必填项 http_addr", path)
	}
	_, port, err := net.SplitHostPort(cfg.HTTPAddr)
	if err != nil {
		return Config{}, fmt.Errorf("配置文件 %q 的 http_addr 格式无效: %w", path, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return Config{}, fmt.Errorf("配置文件 %q 的 http_addr 端口必须在 1 到 65535 之间", path)
	}
	return cfg, nil
}
