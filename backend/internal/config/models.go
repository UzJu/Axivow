package config

import (
	"fmt"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (c *Config) loadModels(configPath string) error {
	if c.ModelsFile != "" {
		if len(c.Models.Providers) > 0 || len(c.Models.Profiles) > 0 || c.Models.Revision != "" {
			return fmt.Errorf("models 与 models_file 不能同时配置")
		}
		c.ModelsPath = resolvePath(filepath.Dir(configPath), c.ModelsFile)
		raw, err := os.ReadFile(c.ModelsPath)
		if err != nil {
			return fmt.Errorf("models_file 不可读取")
		}
		models, err := modelprovider.ParseConfig(raw, filepath.Dir(c.ModelsPath))
		if err != nil {
			return err
		}
		c.Models = models
		return nil
	}

	if err := c.Models.Validate(); err != nil {
		return fmt.Errorf("models 配置: %w", err)
	}
	for i := range c.Models.Providers {
		provider := &c.Models.Providers[i]
		secretPath := resolvePath(filepath.Dir(configPath), provider.SecretFile)
		info, err := os.Stat(secretPath)
		if err != nil {
			return fmt.Errorf("模型 %s 的 Secret 文件不可读取", provider.ID)
		}
		if !info.Mode().IsRegular() || info.Size() > 16384 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return fmt.Errorf("模型 %s 的 Secret 必须为至多 16KiB 的普通文件，Unix 权限不得开放给组或其他用户", provider.ID)
		}
		secret, err := readSecret(secretPath)
		if err != nil || strings.ContainsAny(secret, "\r\n") {
			return fmt.Errorf("模型 %s 的 Secret 内容无效", provider.ID)
		}
		provider.Secret = secret
	}
	return nil
}
