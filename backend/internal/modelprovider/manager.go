package modelprovider

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

var ErrConfigConflict = errors.New("model_configuration_conflict")

// Manager owns the dedicated YAML file, never rewrites backend.yaml, and loads
// atomically published revisions in both API and Worker. Secrets stay in files.
type Manager struct {
	ledger  BudgetLedger
	mu      sync.Mutex
	path    string
	service *Service
	digest  string
}

type EditableConfiguration struct {
	ConfigurationView
	YAML     string `json:"yaml"`
	ETag     string `json:"etag"`
	Editable bool   `json:"editable"`
}

func NewManager(path string, initial Config) (*Manager, error) {
	service, err := New(initial)
	if err != nil {
		return nil, err
	}
	m := &Manager{path: path, service: service}
	if path != "" {
		if _, err := m.Current(); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func ParseConfig(raw []byte, root string) (Config, error) {
	var c Config
	if len(raw) > 128<<10 {
		return c, errors.New("模型配置超过大小限制")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil {
		return c, errors.New("模型 YAML 格式或字段无效")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return c, errors.New("模型配置必须为单个 YAML 文档")
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		// UI may reference only secrets inside the dedicated models directory.
		if filepath.IsAbs(p.SecretFile) {
			return c, errors.New("模型 Secret 必须使用配置目录内相对路径")
		}
		full := filepath.Join(root, p.SecretFile)
		real, err := filepath.EvalSymlinks(full)
		if err != nil {
			return c, errors.New("模型 Secret 文件不存在")
		}
		rootReal, err := filepath.EvalSymlinks(root)
		if err != nil {
			return c, errors.New("模型配置目录不存在")
		}
		rel, err := filepath.Rel(rootReal, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return c, errors.New("模型 Secret 超出配置目录")
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return c, errors.New("模型 Secret 文件类型、大小或权限无效")
		}
		secret, err := os.ReadFile(real)
		if err != nil {
			return c, errors.New("模型 Secret 不可读取")
		}
		p.Secret = strings.TrimSpace(string(secret))
		if p.Secret == "" || strings.ContainsAny(p.Secret, "\r\n") {
			return c, errors.New("模型 Secret 内容无效")
		}
		if p.CAFile != "" {
			if filepath.IsAbs(p.CAFile) {
				return c, errors.New("模型 CA 必须使用配置目录内相对路径")
			}
			caReal, caErr := filepath.EvalSymlinks(filepath.Join(root, p.CAFile))
			if caErr != nil {
				return c, errors.New("模型 CA 文件不存在")
			}
			caRel, caRelErr := filepath.Rel(rootReal, caReal)
			if caRelErr != nil || caRel == ".." || strings.HasPrefix(caRel, ".."+string(filepath.Separator)) {
				return c, errors.New("模型 CA 超出配置目录")
			}
			caInfo, caStatErr := os.Stat(caReal)
			if caStatErr != nil || !caInfo.Mode().IsRegular() || caInfo.Size() > 1<<20 {
				return c, errors.New("模型 CA 文件类型或大小无效")
			}
			caPEM, caReadErr := os.ReadFile(caReal)
			if caReadErr != nil {
				return c, errors.New("模型 CA 不可读取")
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(caPEM) {
				return c, errors.New("模型 CA PEM 无效")
			}
			p.CAPEM = caPEM
		}
	}
	return c, nil
}

func (m *Manager) loadLocked() error {
	if m.path == "" {
		return nil
	}
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return errors.New("模型配置文件不可读取")
	}
	digest := sha256.Sum256(raw)
	etag := hex.EncodeToString(digest[:])
	if etag == m.digest {
		return nil
	}
	config, err := ParseConfig(raw, filepath.Dir(m.path))
	if err != nil {
		return err
	}
	service, err := New(config)
	if err != nil {
		return err
	}
	service.ledger = m.ledger
	m.service = service
	m.digest = etag
	return nil
}
func (m *Manager) Current() (*Service, error) {
	if m == nil {
		return nil, ErrNotConfigured
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(); err != nil {
		return nil, err
	}
	return m.service, nil
}
func (m *Manager) View() (EditableConfiguration, error) {
	if m == nil {
		return EditableConfiguration{}, ErrNotConfigured
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(); err != nil {
		return EditableConfiguration{}, err
	}
	// Marshal the loaded object rather than untrusted raw YAML. Secret fields
	// are excluded by yaml tags even if the file contained comments with secrets.
	raw, err := yaml.Marshal(m.service.config)
	if err != nil {
		return EditableConfiguration{}, err
	}
	return EditableConfiguration{m.service.View(), string(raw), m.digest, m.path != ""}, nil
}
func (m *Manager) Save(raw []byte, expected string) (EditableConfiguration, error) {
	if m == nil {
		return EditableConfiguration{}, ErrNotConfigured
	}
	m.mu.Lock()
	if m.path == "" {
		m.mu.Unlock()
		return EditableConfiguration{}, errors.New("未配置 models_file，模型配置只读")
	}
	if err := m.loadLocked(); err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	unlock, err := configurationLock(m.path)
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	defer unlock()
	// A second API process may have published while this process waited.
	if err := m.loadLocked(); err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	if expected == "" || expected != m.digest {
		m.mu.Unlock()
		return EditableConfiguration{}, ErrConfigConflict
	}
	config, err := ParseConfig(raw, filepath.Dir(m.path))
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	if config.Revision == m.service.config.Revision {
		m.mu.Unlock()
		return EditableConfiguration{}, errors.New("保存时必须更新 revision")
	}
	service, err := New(config)
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	canonical, err := yaml.Marshal(config)
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, err
	}
	file, err := os.CreateTemp(filepath.Dir(m.path), ".models-*.yaml")
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, errors.New("无法创建模型配置文件")
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(canonical)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, m.path)
	}
	if err != nil {
		m.mu.Unlock()
		return EditableConfiguration{}, errors.New("模型配置原子保存失败")
	}
	service.ledger = m.ledger
	m.service = service
	digest := sha256.Sum256(canonical)
	m.digest = hex.EncodeToString(digest[:])
	m.mu.Unlock()
	return m.View()
}

func (m *Manager) WithLedger(ledger BudgetLedger) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ledger = ledger
	m.service.ledger = ledger
	return m
}
