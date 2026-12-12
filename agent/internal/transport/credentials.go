package transport

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/grpc/credentials"
)

// bearerCredentials 把每 Agent 的随机令牌以 `authorization: Bearer <token>` 附加到
// 每个 RPC 的 metadata 上。令牌是唯一凭证，不进入日志、事件或 URL。
type bearerCredentials struct {
	token string
}

func (b bearerCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + b.token}, nil
}

// RequireTransportSecurity 返回 false：本地开发默认明文 gRPC，令牌本身即凭证。
func (b bearerCredentials) RequireTransportSecurity() bool { return false }

// NewBearerCredentials 构造发送 Bearer 令牌的 PerRPCCredentials。令牌为空时报错，
// 避免 Agent 在无凭证状态下连接 Backend。
func NewBearerCredentials(token string) (credentials.PerRPCCredentials, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("缺少 agent_token，请先运行 `axivow-agent enroll`")
	}
	return bearerCredentials{token: token}, nil
}

// NewBearerCredentialsFunc 构造每次 RPC 调用前重新读取令牌的凭证。重新 enroll
// 后无需重启 daemon：下一次连接/调用自动使用新令牌。
func NewBearerCredentialsFunc(token func() string) (credentials.PerRPCCredentials, error) {
	if token == nil || strings.TrimSpace(token()) == "" {
		return nil, errors.New("缺少 agent_token，请先运行 `axivow-agent enroll`")
	}
	return bearerCredentialsFunc(token), nil
}

type bearerCredentialsFunc func() string

func (b bearerCredentialsFunc) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + strings.TrimSpace(b())}, nil
}

// RequireTransportSecurity 返回 false：本地开发默认明文 gRPC，令牌本身即凭证。
func (b bearerCredentialsFunc) RequireTransportSecurity() bool { return false }
