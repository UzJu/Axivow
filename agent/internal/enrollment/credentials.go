// Package enrollment 实现 Agent 的一次性注册：用一次性注册码换取随机 Bearer
// 令牌。Agent 只持有令牌与安装 ID，不再生成或保存私钥、客户端证书和 CA。
package enrollment

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// 身份材料文件名。令牌只写入受控文件（0600），不进入 YAML、日志、事件或命令行参数。
const (
	AgentTokenFile     = "agent_token"
	InstallationIDFile = "installation.id"
	OrganizationIDFile = "organization.id"
	// EndpointIDFile 让守护进程在重启后仍能重算绑定 endpoint 的 v3 offer 载荷；
	// 旧安装没有该文件时保持为空，v3 能力不会上报。
	EndpointIDFile = "endpoint.id"
)

// Identity 是已注册设备的身份材料。
type Identity struct {
	EndpointID         string
	InstallationID     string
	OrganizationID     string
	AgentToken         string
	PolicyPublicKeyPEM []byte
}

// EnsureInstallationID returns a stable local installation id, creating one for
// offline mode when no backend enrollment exists. It never creates a token and
// therefore cannot be used to authenticate to a Control Plane.
func EnsureInstallationID(dir string) (string, error) {
	path := filepath.Join(dir, InstallationIDFile)
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); id != "" {
			return id, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := "local-" + hex.EncodeToString(b)
	if err := writeFileAtomic(path, []byte(id), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// EnsureEnrollmentID returns the stable device identity used for online
// enrollment, creating a UUID when none exists. Reinstalls reuse the same
// value so the Control Plane updates the existing endpoint instead of
// creating a duplicate device. The file is preserved across identity backups.
func EnsureEnrollmentID(dir string) (string, error) {
	path := filepath.Join(dir, InstallationIDFile)
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); id != "" {
			return id, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	if err := writeFileAtomic(path, []byte(id), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// StoreIdentity 将身份材料写入目录（0600 权限，目录 0700）。写入令牌后会清理
// 旧版 CA/mTLS 时代残留的客户端证书、私钥和 CA 文件。
func StoreIdentity(dir string, id Identity) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Windows 上没有 0600 语义；身份目录默认继承 ProgramData 的
	// BUILTIN\Users 读取权限，必须在写入令牌前显式收紧。
	if err := platform.SecurePrivateDir(dir); err != nil {
		return fmt.Errorf("收紧身份目录权限: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, AgentTokenFile), []byte(id.AgentToken), 0o600); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, InstallationIDFile), []byte(id.InstallationID), 0o600); err != nil {
		return err
	}
	if id.OrganizationID != "" {
		if err := writeFileAtomic(filepath.Join(dir, OrganizationIDFile), []byte(id.OrganizationID), 0o600); err != nil {
			return err
		}
	}
	if id.EndpointID != "" {
		if err := writeFileAtomic(filepath.Join(dir, EndpointIDFile), []byte(id.EndpointID), 0o600); err != nil {
			return err
		}
	}
	if len(id.PolicyPublicKeyPEM) > 0 {
		if err := writeFileAtomic(filepath.Join(dir, "policy_public_key.pem"), id.PolicyPublicKeyPEM, 0o600); err != nil {
			return err
		}
	}
	for _, legacy := range []string{"client.pem", "private.pem", "ca.pem"} {
		_ = os.Remove(filepath.Join(dir, legacy))
	}
	return nil
}

// LoadIdentity 读取注册时保存的 Agent 令牌与安装 ID。令牌缺失或为空时返回错误，
// daemon 不应在无凭证状态下启动。
func LoadIdentity(dir string) (Identity, error) {
	tokenData, err := os.ReadFile(filepath.Join(dir, AgentTokenFile))
	if err != nil {
		return Identity{}, fmt.Errorf("缺少 %s: %w", AgentTokenFile, err)
	}
	installationData, err := os.ReadFile(filepath.Join(dir, InstallationIDFile))
	if err != nil {
		return Identity{}, fmt.Errorf("缺少 %s: %w", InstallationIDFile, err)
	}
	id := Identity{
		InstallationID: strings.TrimSpace(string(installationData)),
		AgentToken:     strings.TrimSpace(string(tokenData)),
	}
	if orgData, err := os.ReadFile(filepath.Join(dir, OrganizationIDFile)); err == nil {
		id.OrganizationID = strings.TrimSpace(string(orgData))
	}
	if endpointData, err := os.ReadFile(filepath.Join(dir, EndpointIDFile)); err == nil {
		id.EndpointID = strings.TrimSpace(string(endpointData))
	}
	if id.InstallationID == "" {
		return Identity{}, errors.New("installation.id 为空")
	}
	if id.AgentToken == "" {
		return Identity{}, errors.New("agent_token 为空")
	}
	return id, nil
}

// ValidateIdentity 校验注册结果不为空，避免把空凭证写入受控目录。
func ValidateIdentity(id Identity) error {
	switch {
	case id.EndpointID == "":
		return errors.New("缺少 endpoint_id")
	case id.InstallationID == "":
		return errors.New("缺少 installation_id")
	case id.AgentToken == "":
		return errors.New("缺少 agent_token")
	}
	return nil
}

// writeFileAtomic 先写临时文件再重命名，避免中断时留下半个令牌文件。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".identity-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
