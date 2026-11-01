# B：模型配置、调用与额度底座

## B0. 目标和边界

新增 `backend/internal/modelprovider/`；config 负责解析，modelprovider 负责调用，assessment/runtime 只依赖接口。首版 YAML 管理配置，控制台可查看和测试，不做 UI 密钥编辑；后续配置发布可以独立实施。外部模型和自托管模型使用相同授权模型。

## B1. 配置契约

在 `backend/internal/config/config.go` 新增 models，严格拒绝未知字段。建议结构：

```yaml
models:
  revision: models-001
  providers:
    - id: enterprise
      protocol: openai_compatible
      base_url: https://models.example.com/v1
      secret_file: secrets/model-key
      allowed_hosts: [models.example.com]
      data_policy: approved_skill_content
  profiles:
    - id: skill-review
      provider: enterprise
      model: configured-model-id
      timeout: 60s
      max_concurrency: 4
      max_input_tokens: 24000
      max_output_tokens: 4000
      daily_token_budget: 1000000
  bindings:
    skill_semantic: skill-review
```

数值是初始配置示例，不是模型能力承诺。增加组织授权范围、fallback profile 列表和数据驻留标记；未声明用途不得调用。sandbox_agent 绑定需符合 Agent 所用协议，不能将文本分类接口当 Agent API 代理。

校验：ID 唯一、引用存在、模型非空、HTTPS、超时与额度正数、secret 文件路径受控/权限符合要求；日志序列化显式排除密钥。私有模型通过部署 allowlist 明确批准，不能一律禁止私网，也不能默认信任任意内网地址。

## B2. 调用接口与错误模型

```go
type AnalyzeRequest struct {
    OrganizationID, Purpose, ProfileID, IdempotencyKey string
    Input []InputPart
    OutputSchema json.RawMessage
    MaxOutputTokens int
}
type Client interface {
    Analyze(context.Context, AnalyzeRequest) (AnalyzeResponse, error)
}
```

返回 parsed JSON、usage、provider_request_id、finish_reason、配置版本和响应 hash。错误类型区分 not_configured、policy_denied、budget_exceeded、rate_limited、timeout、invalid_output、provider_unavailable。领域层决定是否重试，不通过字符串判断。

文件拆分：`registry.go` 配置快照；`client.go` 接口；`openai.go/anthropic.go` 适配；`transport.go` 安全 HTTP；`limits.go` 并发/速率；`budget.go` 预留结算；`audit.go` 调用记录。先处理非流式 assessment，Broker 流式转发在 D 完成。

HTTP 禁止任意重定向；解析并校验目标地址，连接时复核；阻断元数据/未批准目标，限制响应大小，TLS 校验证书。模型输出是数据，绝不执行回复里的工具/URL。Schema 验证失败最多一次受限修复请求，修复仍失败即 invalid_output。

## B3. 持久化与可靠性

新增迁移包含：

- model_invocations：org/id/purpose/profile/config_revision/idempotency_key/status/provider_request_id/input_hash/response_hash/token_usage/latency/error_code/time；唯一键 org+idempotency_key+attempt。
- model_budget_reservations：org/profile/budget_window/reserved_tokens/settled_tokens/state/expires_at；事务锁住窗口余额后预留。
- model_connection_tests：org/profile/config_revision/actor/result/latency/capabilities/time，禁止正文与 key。

超时可能已经产生供应商费用，标 usage_unknown，保守保留额度再对账，不立即释放所有预留。进程崩溃由过期租约回收，但保留未知消耗记录。重试可能重复计费；调用侧只对明确可重试错误有限退避，最多 3 次，并设置总 deadline。fallback 必须在同一组织数据策略内显式配置。

## B4. 管理 API 与页面

沿用 OpenAPI 实际 base path，拟增相对资源：`GET /model-providers`、`GET /model-profiles`、`POST /model-profiles/{id}/tests`、`GET /model-tests/{id}`、`GET /model-usage`。测试 POST 返回 202 + test_id，由 Worker 发固定合成提示，不能传任意待测 endpoint 或用户自定义大段正文。

新增 models:read/test/usage:read 权限；测试限流与 CSRF。返回 base URL、协议、凭据是否配置、最后测试、用途、额度；不返回 secret 内容或内部文件全路径。页面区分“连通”“结构化输出可用”“允许用于该任务”，按钮测试不能把配置错误变成已启用。

## B5. 实施顺序与验收

1. 配置类型/校验/Secret 加载、快照 revision；无配置时既有 Backend 正常启动，检测明确 not_configured。
2. Client + 两个协议适配，使用 mock provider 验证请求/响应/取消/大小限制。
3. 额度预留、调用审计与 Worker 任务；并发预算竞争不超授权上限，崩溃可恢复。
4. API/RBAC/Console；跨组织查询与测试被拒绝。
5. 接入 C 的最小语义任务，验证全文不会进普通日志。

必测：401 不重试；429 按总 deadline 退避；坏 JSON 不产 clean；DNS/重定向 SSRF 被拒；取消请求关闭连接；缺 usage 保守结算；fallback 不跨数据政策；连接测试不允许自由代理。配置更新先完整校验再原子切换，已有任务固定旧 revision；失败保留旧配置并产生审计。
