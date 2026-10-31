package enrollment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// EnrollRequest 是发给 Backend 的注册请求体。csr 只含公钥，绝不含私钥。
type EnrollRequest struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	AgentVersion string `json:"agent_version"`
	Hostname     string `json:"hostname"`
	CSR          string `json:"csr"`
}

type enrollResponse struct {
	EndpointID      string `json:"endpoint_id"`
	InstallationID  string `json:"installation_id"`
	ClientCert      string `json:"client_certificate"`
	ServerCA        string `json:"server_ca"`
	PolicyPublicKey string `json:"policy_public_key"`
}

// Enroll 用一次性 code 换取设备身份。code 只放在 X-Enrollment-Code header，绝不进入
// URL query、日志或落盘文件。client 必须信任部署的 Agent CA。
func Enroll(ctx context.Context, client *http.Client, baseURL, code string, req EnrollRequest) (Identity, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Identity{}, err
	}
	url := strings.TrimRight(baseURL, "/") + "/api/v1/agent/enroll"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Identity{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Enrollment-Code", code)

	resp, err := client.Do(httpReq)
	if err != nil {
		return Identity{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var errBody struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		return Identity{}, fmt.Errorf("注册失败（%d %s）：%s", resp.StatusCode, errBody.Code, errBody.Message)
	}
	var er enrollResponse
	if err := json.NewDecoder(resp.Body).Decode(&er); err != nil {
		return Identity{}, err
	}
	return Identity{
		EndpointID:         er.EndpointID,
		InstallationID:     er.InstallationID,
		ClientCertPEM:      []byte(er.ClientCert),
		ServerCAPEM:        []byte(er.ServerCA),
		PolicyPublicKeyPEM: []byte(er.PolicyPublicKey),
	}, nil
}
