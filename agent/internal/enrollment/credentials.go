// Package enrollment 实现 Agent 的一次性注册：本机生成 Ed25519 密钥与 CSR，
// 用一次性 code 经 TLS 换取设备客户端证书。私钥与 code 绝不上传、绝不落盘明文。
package enrollment

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
)

// Identity 是已注册设备的身份材料。
type Identity struct {
	EndpointID         string
	InstallationID     string
	ClientCertPEM      []byte
	ServerCAPEM        []byte
	PolicyPublicKeyPEM []byte
}

// GenerateKeyAndCSR 生成 Ed25519 私钥与对应 CSR（PEM）。私钥只返回给调用方
// 以受控权限落盘，绝不包含在 CSR 中。
func GenerateKeyAndCSR() (privateKeyPEM, csrPEM []byte, err error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	privateKeyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})

	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "axivow-agent"},
	}, priv)
	if err != nil {
		return nil, nil, err
	}
	csrPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	return privateKeyPEM, csrPEM, nil
}

// StoreIdentity 将身份材料写入目录（0600 权限，目录 0700）。返回存储路径。
func StoreIdentity(dir string, id Identity) (certPath, caPath string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	certPath = filepath.Join(dir, "client.pem")
	caPath = filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(certPath, id.ClientCertPEM, 0o600); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(caPath, id.ServerCAPEM, 0o600); err != nil {
		return "", "", err
	}
	// 安装 ID 是 AgentHello 的身份声明，持久化供 daemon 读取。
	if err := os.WriteFile(filepath.Join(dir, "installation.id"), []byte(id.InstallationID), 0o600); err != nil {
		return "", "", err
	}
	if len(id.PolicyPublicKeyPEM) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "policy_public_key.pem"), id.PolicyPublicKeyPEM, 0o600); err != nil {
			return "", "", err
		}
	}
	return certPath, caPath, nil
}

// StorePrivateKey 将私钥以 0600 权限落盘。私钥不写入 YAML、日志或事件。
func StorePrivateKey(dir string, privateKeyPEM []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "private.pem")
	return path, os.WriteFile(path, privateKeyPEM, 0o600)
}

// ValidateIdentity 校验入参不为空，避免把空凭证写入受控目录。
func ValidateIdentity(id Identity) error {
	switch {
	case id.EndpointID == "":
		return errors.New("缺少 endpoint_id")
	case id.InstallationID == "":
		return errors.New("缺少 installation_id")
	case len(id.ClientCertPEM) == 0:
		return errors.New("缺少客户端证书")
	case len(id.ServerCAPEM) == 0:
		return errors.New("缺少服务器 CA")
	}
	return nil
}
