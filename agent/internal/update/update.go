// Package update 实现 Agent 升级：manifest 验签、版本槽位应用与回滚。
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Manifest 是签名的版本化发布清单，字段对齐 Task 3 release manifest。
type Manifest struct {
	Version          string `json:"version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	Artifact         string `json:"artifact"`
	FileSHA256       string `json:"file_sha256"`
	SigningIdentity  string `json:"signing_identity"`
	MinAgentVersion  string `json:"min_agent_version"`
	ModsBundleSHA256 string `json:"mods_bundle_sha256"`
	ReleaseNotes     string `json:"release_notes"`
}

// Sign 对 manifest 的规范化 JSON 做 Ed25519 签名（detached）。
func (m Manifest) Sign(priv ed25519.PrivateKey) ([]byte, error) {
	canonical, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(priv, canonical), nil
}

// Verify 校验签名、OS/arch、以及（提供 artifact 时）SHA-256 摘要。
func (m Manifest) Verify(pub ed25519.PublicKey, sig []byte, osName, arch string, artifact []byte) error {
	canonical, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, canonical, sig) {
		return errors.New("manifest 签名校验失败")
	}
	if m.OS != osName {
		return fmt.Errorf("manifest OS %q 与当前 %q 不匹配", m.OS, osName)
	}
	if m.Arch != arch {
		return fmt.Errorf("manifest arch %q 与当前 %q 不匹配", m.Arch, arch)
	}
	if len(artifact) > 0 {
		sum := sha256.Sum256(artifact)
		if hex.EncodeToString(sum[:]) != m.FileSHA256 {
			return errors.New("artifact SHA-256 与 manifest 不一致")
		}
	}
	return nil
}

// Store 以版本槽位管理已安装版本，维护 current / previous 指针。
type Store struct {
	dir string
}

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

// compareVersion 比较两个点分版本号，返回 -1/0/1。
func compareVersion(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var an, bn int
		if i < len(as) {
			an, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bn, _ = strconv.Atoi(bs[i])
		}
		if an < bn {
			return -1
		}
		if an > bn {
			return 1
		}
	}
	return 0
}
