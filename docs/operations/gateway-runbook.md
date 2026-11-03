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

## PostgreSQL 分区与保留期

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
