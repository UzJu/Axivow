package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store 以版本槽位管理已安装版本，维护 current / previous 指针。
//
// 该类型仅保留用于发布清单和版本槽位的兼容校验；端点上的实际升级、
// 待验证标记和回滚以 Installer 为准。
type Store struct {
	dir string
}

// NewStore 创建版本槽位存储。
func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) currentPath() string        { return filepath.Join(s.dir, "current") }
func (s *Store) previousPath() string       { return filepath.Join(s.dir, "previous") }
func (s *Store) versionDir(v string) string { return filepath.Join(s.dir, "versions", v) }

// CurrentVersion 返回当前版本，无则空字符串。
func (s *Store) CurrentVersion() (string, error) {
	b, err := os.ReadFile(s.currentPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Apply 安装新版本：写入版本槽位，把 current 指针前移到新版本，previous 指向旧版本。
func (s *Store) Apply(version, agentVersion string, artifact []byte) error {
	if version == "" {
		return errors.New("版本号不能为空")
	}
	current, err := s.CurrentVersion()
	if err != nil {
		return err
	}
	if current == version {
		return errors.New("目标版本与当前版本相同")
	}
	// 版本单调性：拒绝降级（回滚走 Rollback）。
	if current != "" && compareVersion(version, current) <= 0 {
		return fmt.Errorf("目标版本 %s 不高于当前 %s", version, current)
	}
	if err := os.MkdirAll(s.versionDir(version), 0o755); err != nil {
		return err
	}
	if len(artifact) > 0 {
		if err := os.WriteFile(filepath.Join(s.versionDir(version), "axivow-agent"), artifact, 0o755); err != nil {
			return err
		}
	}
	_ = agentVersion
	// 记录旧版本为 previous（用于回滚），然后写入新 current。
	if current != "" {
		if err := os.WriteFile(s.previousPath(), []byte(current), 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(s.currentPath(), []byte(version), 0o600)
}

// Rollback 回滚到 previous 版本；无 previous 时返回错误。
func (s *Store) Rollback() (string, error) {
	prev, err := os.ReadFile(s.previousPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("无可回滚的旧版本")
	}
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(prev))
	if version == "" {
		return "", errors.New("无可回滚的旧版本")
	}
	if _, err := os.Stat(s.versionDir(version)); err != nil {
		return "", fmt.Errorf("旧版本 %s 槽位不存在", version)
	}
	return version, os.WriteFile(s.currentPath(), []byte(version), 0o600)
}
