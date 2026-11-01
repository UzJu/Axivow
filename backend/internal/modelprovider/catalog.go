package modelprovider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Catalog is a business-neutral management DTO. Credential values are write-only
// and are published as restrictive Secret files; YAML stores references only.
type Catalog struct {
	Providers      []Provider        `json:"providers"`
	Profiles       []Profile         `json:"profiles"`
	DefaultProfile string            `json:"default_profile"`
	Credentials    map[string]string `json:"credentials,omitempty"`
}

func (m *Manager) SaveCatalog(c Catalog, expected string) (EditableConfiguration, error) {
	if m == nil || m.path == "" {
		return EditableConfiguration{}, errors.New("全局模型配置为只读")
	}
	current, err := m.View()
	if err != nil {
		return EditableConfiguration{}, err
	}
	if expected == "" || expected != current.ETag {
		return EditableConfiguration{}, ErrConfigConflict
	}
	known := map[string]bool{}
	for _, p := range c.Providers {
		if !identifier.MatchString(p.ID) || known[p.ID] {
			return EditableConfiguration{}, errors.New("供应商标识无效或重复")
		}
		known[p.ID] = true
	}
	for id, secret := range c.Credentials {
		if !known[id] || strings.TrimSpace(secret) == "" || len(secret) > 16384 || strings.ContainsAny(secret, "\r\n") {
			return EditableConfiguration{}, errors.New("供应商凭据无效")
		}
	}
	var created []string
	committed := false
	defer func() {
		if !committed {
			for _, file := range created {
				_ = os.Remove(file)
			}
		}
	}()
	for i := range c.Providers {
		p := &c.Providers[i]
		if p.Secret != "" {
			return EditableConfiguration{}, errors.New("不接受配置对象中的密钥原文")
		}
		if secret, ok := c.Credentials[p.ID]; ok {
			dir := filepath.Join(filepath.Dir(m.path), "secrets")
			if err := os.MkdirAll(dir, 0700); err != nil {
				return EditableConfiguration{}, errors.New("无法创建凭据目录")
			}
			root, err := filepath.EvalSymlinks(filepath.Dir(m.path))
			if err != nil {
				return EditableConfiguration{}, err
			}
			real, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return EditableConfiguration{}, err
			}
			rel, err := filepath.Rel(root, real)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return EditableConfiguration{}, errors.New("凭据目录越界")
			}
			f, err := os.CreateTemp(real, "model-"+p.ID+"-*.key")
			if err != nil {
				return EditableConfiguration{}, errors.New("无法创建凭据文件")
			}
			created = append(created, f.Name())
			if err = f.Chmod(0600); err == nil {
				_, err = f.WriteString(strings.TrimSpace(secret))
			}
			if err == nil {
				err = f.Sync()
			}
			closeErr := f.Close()
			if err == nil {
				err = closeErr
			}
			if err != nil {
				return EditableConfiguration{}, errors.New("无法保存凭据")
			}
			p.SecretFile = filepath.Join("secrets", filepath.Base(f.Name()))
		} else if p.SecretFile == "" {
			for _, existing := range current.Providers {
				if existing.ID == p.ID {
					p.SecretFile = existing.SecretFile
				}
			}
		}
	}
	config := Config{Providers: c.Providers, Profiles: c.Profiles, DefaultProfile: c.DefaultProfile, Revision: "models-" + fmt.Sprint(time.Now().UnixNano())}
	raw, err := yaml.Marshal(config)
	if err != nil {
		return EditableConfiguration{}, err
	}
	result, err := m.Save(raw, expected)
	if err != nil {
		return EditableConfiguration{}, err
	}
	committed = true
	return result, nil
}
