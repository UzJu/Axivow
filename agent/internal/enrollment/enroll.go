package enrollment

import (
	"context"
	"runtime"
)

// Run 执行完整注册：用一次性注册码换取 Agent Bearer 令牌并保存身份材料。
// code 只经 HTTP header 传递一次，绝不写入文件、日志或命令参数。
func Run(ctx context.Context, backendURL, code, agentVersion, hostname, identityDir string) (Identity, error) {
	installationID, err := EnsureEnrollmentID(identityDir)
	if err != nil {
		return Identity{}, err
	}
	identity, err := Enroll(ctx, NewHTTPClient(), backendURL, code, EnrollRequest{
		OS:             runtime.GOOS,
		Architecture:   runtime.GOARCH,
		AgentVersion:   agentVersion,
		Hostname:       hostname,
		InstallationID: installationID,
	})
	if err != nil {
		return Identity{}, err
	}
	if err := ValidateIdentity(identity); err != nil {
		return Identity{}, err
	}
	if err := StoreIdentity(identityDir, identity); err != nil {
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
