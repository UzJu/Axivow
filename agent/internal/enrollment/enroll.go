package enrollment

import (
	"context"
	"crypto/x509"
	"errors"
	"runtime"
	"strings"
)

// Run 执行完整注册：生成密钥/CSR → 用一次性 code 换设备证书 → 保存身份与私钥。
// code 只经 HTTP header 传递一次，绝不写入文件、日志或命令参数。caPEM 是部署的
// Agent CA 证书（安装器提供），用于验证服务端 TLS。
func Run(ctx context.Context, backendURL, code, agentVersion, hostname, identityDir string, caPEM []byte) (Identity, error) {
	privPEM, csrPEM, err := GenerateKeyAndCSR()
	if err != nil {
		return Identity{}, err
	}
	client, err := BuildClient(caPEM, nil, nil)
	if err != nil {
		return Identity{}, err
	}
	identity, err := Enroll(ctx, client, backendURL, code, EnrollRequest{
		OS:           runtime.GOOS,
		Architecture: runtime.GOARCH,
		AgentVersion: agentVersion,
		Hostname:     hostname,
		CSR:          string(csrPEM),
	})
	if err != nil {
		return Identity{}, err
	}
	if err := ValidateIdentity(identity); err != nil {
		return Identity{}, err
	}
	if _, _, err := StoreIdentity(identityDir, identity); err != nil {
		return Identity{}, err
	}
	if _, err := StorePrivateKey(identityDir, privPEM); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

// DefaultIdentityDir 返回当前 OS 的默认身份目录（受控权限）。
func DefaultIdentityDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/Axivow/identity"
	case "windows":
		return `C:\ProgramData\Axivow\identity`
	default:
		return "/var/lib/axivow/identity"
	}
}

// DescribeTLS classifies TLS handshake errors so agent logs explain the cause
// instead of surfacing a bare "certificate signed by unknown authority".
func DescribeTLS(err error) string {
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	switch {
	case errors.As(err, &unknownAuthority):
		return "服务端证书不受信任：Agent CA 不匹配或未安装部署 CA（请使用本部署的 ca.pem）"
	case errors.As(err, &hostnameErr):
		return "服务端证书与配置的主机名不匹配"
	case errors.As(err, &invalidErr) && invalidErr.Reason == x509.Expired:
		return "证书已过期（客户端证书过期请续期，服务端证书过期请联系管理员）"
	case strings.Contains(err.Error(), "certificate signed by unknown authority"):
		return "服务端证书不受信任：CA 不匹配"
	case strings.Contains(err.Error(), "bad certificate"):
		return "客户端证书被拒绝：未注册或已撤销"
	case strings.Contains(err.Error(), "certificate expired"):
		return "证书已过期"
	}
	return err.Error()
}
