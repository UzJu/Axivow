# 敏感数据事件「脱敏前后对照」设计（原文样本 + 授权查看）

状态：已实现（简化方案）。产品确认：不需要加密通道，Agent 直接上报原文样本，控制台提供小眼睛按钮，只有具备权限的用户点击后才能看到。

## 1. 数据流

1. 产品默认开启：未收到平台敏感策略时，Agent 用内置规则集检测并默认保存命中原文样本（`defaultPolicyDetectorSet`）；Backend 配置 `dlp.capture_original` 决定控制台开关的默认值和首次保存/新建策略时写入 `spec.captureOriginal` 的值。
2. Agent 解析策略后，在脱敏每个命中前保存**首个匹配的原文样本**（每个“字段 + 分类”一条，最多 512 字节，按 UTF-8 边界截断），写入 `_axivow_dlp.detections[].original` 和 `truncated`。策略显式携带 `captureOriginal: false` 且有检测器时以策略为准。
3. 事件照常通过 gRPC 上报并存储在 `runtime_events.normalized_fields`。
4. 控制台列表接口**不返回**原文；具备 `dlp:reveal` 权限的用户在抽屉里点击小眼睛，调用专用接口读取原文，成功后写入审计。

## 2. 安全边界

- 这是产品层的明确取舍：原文样本以明文随事件存储，不再是“原文绝不上传”。默认开启（Agent 内置规则集默认采集；示例配置 `capture_original: true`），需要关闭时在控制台“敏感信息防护”关闭开关并发布策略。
- **所有通用事件 API 必须剥离原文**：`runtime.ProjectEvents` 在返回 Session/Trace/Endpoint 事件前删除 `_axivow_dlp.detections[].original`（解析失败时删除整个 `_axivow_dlp`，宁可丢失分类也不泄露原文）。
- 敏感事件列表的 `SensitiveDetection.Original` 使用 `json:"-"`，不会出现在 `GET /api/v1/sensitive-events`。
- 原文只通过 `POST /api/v1/sensitive-events/{event_id}/reveal` 返回，要求 `dlp:reveal` 权限（首版仅 `platform_admin`），响应 `Cache-Control: no-store`，并写入审计。
- 每次查看记录 actor、事件 ID、字段、分类、请求 ID 与结果；不记录原文。审计写入失败时接口拒绝返回原文（fail closed）。
- 控制台只在内存中短暂展示原文，60 秒后自动隐藏，关闭抽屉立即清空。
- per-user helper 是常驻进程，会保留启动时的 DLP 代码；helper 现在会监视自身可执行文件，替换后自动 re-exec（最多 30 秒），平台升级流程也会主动重启 helper。手工替换二进制不再需要额外 kickstart。
- 数据库备份、访问控制与保留期必须按“可能包含敏感原文”重新评估。
- 开启 captureOriginal 时生产环境必须启用 Agent gRPC TLS（`grpc_tls.enabled`），否则原文样本会以明文经过网络；Backend 启动时会打印告警。

## 3. 配置与发布

Backend YAML：

```yaml
dlp:
  # 高风险：Agent 会上报命中原文样本（最多 512 字节），明文写入事件存储。
  capture_original: true
```

- 修改配置后重启 Backend。未发布敏感策略时，Agent 已按产品默认采集原文，无需额外操作；**保存并发布**敏感信息防护策略后，以策略中的 `captureOriginal` 为准。
- 关闭配置并重新发布策略（或在控制台关闭“采集命中原文样本”后发布），Agent 停止上报原文；历史事件中的样本仍按事件保留期存在。

## 4. 接口

```
POST /api/v1/sensitive-events/{event_id}/reveal
权限: dlp:reveal
Body: { "field": "payload.text", "category": "pii.email" }
200:  { "value": "...", "truncated": false }   Cache-Control: no-store
404:  事件不存在 / 跨组织 / 无此字段分类
409:  命中存在但未上报原文样本（策略未开启 captureOriginal）
```

## 5. 控制台交互

- 事件抽屉的每个分类标签旁显示小眼睛按钮；无 `dlp:reveal` 权限时不渲染。
- 点击后调用 reveal 接口，在该字段卡片内展开“脱敏前 · <category>”区块，同时保留“脱敏后”的脱敏上下文，形成前后对照。
- 区块显示“已记录审计”、截断提示、复制原文与隐藏按钮；60 秒自动隐藏。
- 无样本时后端返回 409；事件抽屉在证据区给出“敏感信息防护”入口，说明开关只对之后的新事件生效、历史命中无法补采。

## 6. 验证

- Agent 单元测试：策略开启时 `original` 进入元数据、未开启时不进入、超过 512 字节截断。
- Backend 单元测试：`ProjectEvents` 在两种模式下都剥离原文；reveal 权限与审计由 HTTP 测试覆盖。
- 端到端需在专用 VM 上验证 Hook → 上报 → 存储 → 小眼睛 → 审计全链路。
- 风险：原文样本进入数据库与备份；请在客户环境中明确告知并限制 `dlp:reveal` 授权范围。
