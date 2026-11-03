# AI Security Gateway Runbook

## 启动

1. 准备 `/etc/axivow/gateway.yaml`（参考 `configs/gateway.yaml`）。
2. 将控制面令牌、Bundle 公钥、KEK、Key HMAC secret 放入 `/etc/axivow/secrets`，权限 0600。
3. 启动：

```bash
docker compose -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
```

## 健康检查

```bash
curl -fsS https://gateway.local:8443/livez
curl -fsS https://gateway.local:8443/readyz
curl -fsS https://gateway.local:8443/metrics | head
```

`/readyz` 返回 503 表示 Bundle 未加载或已过期；先检查控制面与 `/var/lib/axivow/gateway/bundle.lkg`。

## 证书轮换

替换证书与私钥文件后调用 `TLSReloader.Reload`（当前版本在下次启动时生效；热更新入口见 `server/tls.go`）。

## 控制面不可用

网关继续使用 last-known-good。检查：

```bash
tail -100 /var/log/axivow-gateway.log
```

若 Bundle 过期且 `failureMode` 为 `closed`，请求会被拒绝；恢复控制面后等待一个轮询周期。

## 控制面接入

1. Backend `configs/backend.yaml` 配置 `gateway.token_file`，写入一个高熵随机串（0600）；未配置或文件缺失时 `/api/v1/gateway/bundles` 禁用。
2. 网关 `controlPlane.tokenFile` 指向内容相同的 Secret 文件；`controlPlane.baseURL` 指向 Backend。
3. 网关 `controlPlane.bundlePublicKeyFile` 使用 Backend `policy_signing.key_file` 对应的公钥（与 Agent 策略公钥是同一把），导出方式：

```bash
openssl pkey -in configs/secrets/policy-signing-key.pem -pubout -out /etc/axivow/secrets/bundle.pub
```

4. `secrets.keyHMACFile` 必须指向与 Backend `policy_signing.key_file` 内容相同的文件（同一份密钥材料用于虚拟 Key 的 HMAC 校验）；不一致会导致所有虚拟 Key 校验失败。
5. 在控制台发布策略后，网关在 `pollInterval` 内拉取 `/api/v1/gateway/bundles`；响应带 `ETag` 与 `X-Axivow-Signature`，网关校验签名后才应用。

## Provider 凭证

- Backend `gateway.kek_file` 指向 32 字节 KEK Secret（0600）；网关不持有 KEK。
- 控制台或 API 写入凭证（会话 + `gateway:write`）：

```bash
curl -X PUT https://backend/api/v1/gateway/credentials/openai \
  -H "X-CSRF-Token: <token>" --cookie "<session>" \
  -d '{"credential":"sk-..."}'
```

- Bundle 中 Provider 配 `credentialRef: openai` 与 `authHeader`（默认 `Authorization`，可设 `x-api-key`）。网关按 provider 拉取并注入，同时剥离客户端自带的 `Authorization`/`x-api-key`/`api-key`；凭证拉取失败按 502 失败关闭，不回落使用客户端密钥。

## 按 Key 配额

- `limits.defaultKeyRpm` / `defaultKeyTpm` 启用每虚拟 Key 的请求与 Token 限额；0 表示关闭。
- 超限返回 429 `quota_exceeded`。请求前按 `Content-Length/4` 预留 Token，响应后按 provider 实际上报的 usage 结算并回补差额；provider 未上报 usage 时保留预留（标记为未知，不伪造）。
- 多副本部署时每个实例独立执行配额，总量约为配置值 × 副本数。

## PostgreSQL 分区与保留期

- 网关默认只在进程内存保留 trace 与 DLP 发现；要让控制台「可观测」「敏感数据事件」看到 Gateway 数据，配置 `trace.storage`：

```yaml
trace:
  storage:
    enabled: true
    queueSize: 10000
```

- 数据面只入队，由后台 worker 批量 POST 到 Backend 的 `/api/v1/gateway/ingest/traces` 与 `/ingest/events`（Bearer 服务令牌），由 Backend 写入 `gateway_traces` 与 `runtime_events(source='gateway')`。数据面不直连 PostgreSQL，`scripts/ci/gateway-import-boundary.sh` 会强制检查。队列满时丢弃并计数，不会阻塞请求。未启用时控制台对应页面为空。
- 原始 trace 分区按天创建，过期分区 `DROP`，不要对大表执行 `DELETE`。
- 聚合表保留 90 天（建议值，按配置调整）。
- 磁盘超过 80% 时告警；扩容前先确认保留期配置。

## 上游故障

按 Provider 熔断；检查 `/metrics` 的 `gateway_requests_total` 与上游错误率。恢复后半开探测。

## 回滚

1. 控制面回滚到上一 revision 并发布。
2. 等待网关轮询生效（默认 15s）。
3. 验证 `/readyz` 与 `/metrics` 的配置版本。
4. 紧急情况下切回直连（与 egress-control 的旁路开关一致）。

## 已知限制

- 多副本配额按实例分摊，总配额可能略超，实例故障份额闲置。
- 正文捕获默认关闭；开启后仅保存脱敏内容。
- WebSocket/Realtime 当前只允许/拒绝，不做内容检测（候选能力，未实现）。
