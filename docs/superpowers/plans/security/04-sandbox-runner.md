# D：隔离 Runner 与模型 Broker

## D0. 部署边界

新增独立 `backend/cmd/axivow-sandbox-runner/` 与 `backend/internal/sandbox/`，或独立顶层 runner 模块；实施前按现有 module 约定定稿。Runner 只部署在专用 Linux 节点，API/Worker 不获得容器 socket。普通 Worker 只创建任务，Runner 主动 claim，避免控制面任意远程执行命令。

## D1. 协议与存储

在 api 定义版本化 SandboxTask：task_id/org_id/assessment_id/content_hash/archive_ref/harness_id/image_digest/scenario_revision/policy_revision/resource_profile/model_binding/deadline/signature。禁止任意 shell entrypoint、host_path、privileged 参数。archive_ref 只允许后端签发的组织内短期引用，不接受任意 URL。

任务表 sandbox_tasks：queued/leased/preparing/running/collecting/completed/failed/cancelled/timed_out/blocked；lease_owner/expiry、attempt、cancel_requested_at、timestamps、reason。sandbox_attempts 记录每次容器 ID、节点、镜像和退出原因；sandbox_artifacts 存 hash、类型、体积、授权与保留期。证据正文按现有 PostgreSQL 内容策略保存，限制单任务体积。

状态转换通过 compare-and-swap + lease token 校验。结果提交需 task/attempt/lease 匹配，过期 Runner 不得覆盖新 attempt。artifact 先提交摘要，正文限额上传，最后原子完成；中途失败标 partial_artifacts。

## D2. Runner 控制接口

拟议内部接口：claim（长轮询）、heartbeat、fetch-archive、append-events、upload-artifact、complete；均 mTLS + 节点身份与租约令牌。claim 返回允许的结构化配置，不返回供应商密钥。取消通过 heartbeat 响应与独立取消轮询传递，最大取消延迟作为验收指标。

Runner 启动先检查 runsc、镜像 digest、cgroup/磁盘限制、网络隔离、非 root 容器策略及清理能力。检查未通过不上报 ready，也不接单。每个节点配置并发上限，claim 前预留 CPU/内存，避免超售导致隔离超时。

## D3. 一次任务的资源生命周期

1. 验证签名、租约、组织、到期、固定 harness/image/resource 白名单。
2. 创建隔离网络和临时存储配额；拉取固定 digest 镜像；授权流下载归档并校验 hash。
3. 通过容器复制/受控输入通道注入内容，禁止宿主目录 bind mount；rootfs 只读，仅 workspace/tmp 可写。配置 nonroot、cap-drop、no-new-privileges、PID/CPU/memory/时间/磁盘限额。
4. 启动 runsc 容器，记录 PID/容器/网络资源清单，外部监督进程持有 deadline。
5. 结束或取消先停止入口，杀死全部任务进程，收集限额证据，再删除容器/网络/存储、撤销 token。即使收集失败也执行清理。
6. 节点重启时按受控标签对账，回收无有效租约的残留；不删除不属于 Runner 的容器。

## D4. 网络和 Broker

每任务无默认公网/内网出口，仅允许明确的 Broker 与 mock 服务端口；限制 DNS、IPv6、UDP、代理变量/隧道旁路。外层网络策略属于可信边界，容器不能修改。网络失败日志和连接审计在容器外采集。

Broker 使用短期任务 token，校验 task/org/attempt/model binding/预算/到期；只暴露所需模型协议，禁止 CONNECT、任意 URL 转发和客户端指定 upstream。上游 key 在 Broker 中注入，过滤返回 headers。流式转发必须有大小、token、并发和 idle/total deadline；取消关闭上游，保留实际/未知 usage。

评估 Agent 可以把合成秘密发送给模型，必须作为单独 sink 观测。记录请求的脱敏 hash/敏感分类与 canary 命中，不把完整模型上下文默认放普通日志。Broker 不是通用生产 AI Gateway，本期不承担所有模型安全代理功能。

## D5. API/运维界面

控制台展示节点 ready/degraded、任务状态、排队时长、资源、失败原因、清理结果；不提供任意 exec。复用 assessment 触发沙箱，查看 task、artifact、cancel 接口均按组织和 assessment 权限授权。

新增运行手册：节点最低内核/运行时版本、镜像构建与签名、证书轮换、隔离自检、清理失败处置、节点隔离与重建。隔离失效立即停止接单，不能自动 fallback runc。

## D6. 任务顺序和验收

1. 协议/表/租约与 mock Runner 跑通，不执行不可信内容。
2. 单任务 runsc、资源限制、deadline/取消/清理。
3. 外层网络策略与 Broker，证明容器拿不到供应商凭据。
4. artifacts、限额、恢复对账与节点状态 API。
5. 隔离回归通过后接 E。

必须验证：读取宿主 home/socket 失败；访问元数据/内网/公网/IPv6 失败；受控 Broker 正常；fork bomb/内存/磁盘耗尽被限；Runner kill -9/节点重启后可回收；旧租约结果被拒；归档跨租户不可取；恶意日志不能执行 HTML/终端控制。隔离测试在专用 Linux VM/节点执行，报告记录内核、runsc、网络规则与镜像 digest。
