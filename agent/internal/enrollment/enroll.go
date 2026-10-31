package enrollment

import (
	"context"
	"runtime"
)

// Run 执行完整注册：生成密钥/CSR → 用一次性 code 换设备证书 → 保存身份与私钥。
// code 只经 HTTP header 传递一次，绝不写入文件、日志或命令参数。
func Run(ctx context.Context, backendURL, code, agentVersion, hostname, identityDir string) (Identity, error) {
	privPEM, csrPEM, err := GenerateKeyAndCSR()
	if err != nil {
		return Identity{}, err
	}
	identity, err := Enroll(ctx, backendURL, code, EnrollRequest{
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
