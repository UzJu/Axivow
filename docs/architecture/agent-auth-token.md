# Agent 认证：每 Agent 随机令牌（替代 CA/mTLS）

- 状态：已确认（产品决策）
- 背景：CA + CSR + 客户端证书 + mTLS 对首阶段过重。改为**每台 Agent 一个随机令牌**，平台按令牌识别设备；不再签发/轮换客户端证书。

## 契约

1. `POST /api/v1/enrollment-tokens`（管理员，`endpoints:enroll`）：生成一次性注册码（15 分钟、单次）。不变。
2. `POST /api/v1/agent/enroll`：请求头 `X-Enrollment-Code: <code>`，体
   `{os, architecture, agent_version, hostname, installation_id}`（不再需要 CSR；`installation_id` 为客户端稳定设备标识，见 [agent-enrollment.md](agent-enrollment.md)）。
   服务端单事务：消费注册码 → 创建 Endpoint + AgentInstallation → 生成 32 字节随机
   **agent_token**（hex），只存 SHA-256 → 返回
   `{endpoint_id, installation_id, organization_id, agent_token, policy_version, policy_public_key}`。令牌只返回一次。
3. Agent 后续请求一律带 `Authorization: Bearer <agent_token>`：
   - `PUT /api/v1/agent/skill-contents/{sha256}`
   - gRPC `Connect`：metadata `authorization: Bearer <token>`；首帧 `AgentHello.installation_id`
     必须与令牌绑定的安装一致。
   - 令牌无效/被撤销 → HTTP 401 / gRPC `Unauthenticated`。
4. 撤销：`POST /api/v1/endpoints/{id}/revoke` 置 `revoked` 并清空令牌；不提供远程卸载成功语义。
5. 删除：客户端证书、CA、续期端点（`/agent/renew`）、CRL/OCSP、`agent_ca` 配置、
   mTLS 客户端证书校验、`GetAgentInstallationByCertificate`。
6. TLS：服务端可选（Agent 控制流用 `grpc_tls.enabled` + 服务端证书文件；HTTP 用 `tls.enabled`，
   生产通常由 NGINX 或前置负载均衡终止浏览器侧 TLS）；本地开发默认明文。令牌是唯一凭证，
   不得进入 URL、日志、事件或命令行参数；仅存于受控文件（0600）。

## 数据模型

`agent_installations` 增加 `token_hash text UNIQUE`（可为空；撤销时清空）。
`cert_serial` 列保留但不再使用（避免破坏已有迁移链）。
