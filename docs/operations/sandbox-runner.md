# Skill 沙箱 Runner 运维手册

- 状态：已实现队列与 Runner 接入；gVisor 专用 VM 验收待执行
- 日期：2026-11-06
- 相关代码：`backend/cmd/axivow-sandbox-runner`、`backend/internal/sandbox`、`backend/internal/jobs/sandbox_worker.go`
- 相关架构：[部署架构](../architecture/deployment.md)、[首阶段实现细节](../architecture/phase-1-implementation-details.md)

本文描述 Axivow Skill 沙箱 Runner 的构建、容量、健康检查、队列操作、故障恢复、证据保留与升级/停机流程。Runner 只运行在专用 Linux 节点；不得与 Backend、Worker 或一般业务容器共用 Docker Engine。

> 验收状态：本文的步骤未在本次文档任务中执行。gVisor `runsc`、内核兼容性、隔离和逃逸测试必须在专用 VM/节点完成并留存证据；没有实际运行记录时不得声称“沙箱已验收”。

## 1. 前置条件

- 专用 Linux 主机（非开发机），Docker Engine + Compose v2。
- 已安装并注册 gVisor `runsc` runtime；Docker 默认 runtime 仍是 `runc`，Runner 只按容器显式指定 `--runtime=runsc`。
- 节点时钟与 Backend 同步（租约、证据时间依赖 `now()`）。
- Runner 的 TLS 材料：服务端 `cert_file`/`key_file`，以及校验 Backend 客户端证书的 `client_ca_file`。
- Backend 侧 `sandbox.url`、`ca_file`、`cert_file`、`key_file` 指向同一套 mTLS 材料。

检查 runsc 是否注册：

```bash
docker info --format '{{json .Runtimes}}'
# 输出必须包含 "runsc"；缺少时按 gVisor 官方文档配置 /etc/docker/daemon.json 并重启 Docker
runsc --version
```

## 2. 构建并固定镜像 digest

`deployments/sandbox-runner/Dockerfile` 需要两个构建参数：

- `BASE_IMAGE`：基础镜像，必须是 `repo@sha256:...`。
- `CLAUDE_CODE_VERSION`：明确版本的 Claude Code CLI，禁止 `latest`。

```bash
cd deployments/sandbox-runner
docker build \
  --build-arg BASE_IMAGE='<approved-base>@sha256:<digest>' \
  --build-arg CLAUDE_CODE_VERSION='<exact-version>' \
  -t axivow/sandbox-runner:<release> .
```

构建后记录不可变 digest，并写入发布清单：

```bash
docker inspect --format '{{index .RepoDigests 0}}' axivow/sandbox-runner:<release>
```

Runner YAML 的 `image` 必须填写上一步的 `repo@sha256:...`；`NewRunner` 会拒绝不带 digest 的镜像。镜像内包含 `collect.py` 与 `model-relay.py`：修改这两个文件、场景或 Harness 后必须重建镜像、重新固定 digest，并递增 Backend 的 `sandbox.eval_revision`（见第 7 节）。

## 3. Runner 配置与启动

Runner 只从 YAML 读取配置，禁止环境变量或 CLI 业务参数：

```yaml
# /etc/axivow/sandbox-runner.yaml（示例；证书使用绝对路径或相对本文件的路径）
listen: "0.0.0.0:9443"
cert_file: "/etc/axivow/tls/runner.pem"
key_file: "/etc/axivow/tls/runner-key.pem"
client_ca_file: "/etc/axivow/tls/backend-ca.pem"
docker: "/usr/bin/docker"
image: "registry.example/axivow/sandbox-runner@sha256:<digest>"
models_file: "/etc/axivow/models.yaml"
model_profile: "<anthropic-profile-id>"
```

- `model_profile` 必须指向 `models.yaml` 中 `protocol: anthropic` 的可用 Profile；Runner 用它在容器内启动模型 Relay。
- Runner 启动时执行一次容器对账：只清理带 `axivow.sandbox=true` 标签的残留容器。该节点必须只运行一个 Axivow Runner。
- 启动命令：`./bin/axivow-sandbox-runner --config /etc/axivow/sandbox-runner.yaml`。
- 容器内 `AXIVOW_CANARY` 由 Runner 按任务哈希注入，仅用于合成观测；不是运维配置项，不要尝试通过 YAML 或宿主机环境设置。

## 4. 健康检查

Runner 提供 mTLS 保护的 `GET /healthz`：

```bash
curl --cert /etc/axivow/tls/backend-client.pem \
     --key /etc/axivow/tls/backend-client-key.pem \
     --cacert /etc/axivow/tls/runner-ca.pem \
     https://<runner-host>:9443/healthz
```

- `200 {"status":"ready"}`：Docker 可用且能报告 runtime。
- `503`：Docker/runsc 不可用，Backend 会把任务视为 Runner 不可用并退避重试。
- `/healthz` 不代表某个任务成功，也不代表 gVisor 已完成逃逸测试；验收必须另做第 9 节检查。

## 5. 容量公式

```text
Runner 总槽位数 = Runner 进程数 × 每进程执行槽位（当前实现固定为 1）
assessment_auto.sandbox.concurrency ≤ Runner 总槽位数
```

- 当前 `sandbox.NewRunner` 的执行槽位是 1：同一 Runner 进程同时只执行一个容器。
- 单容器限制：`--runtime=runsc`、`--network=none`、`--read-only`、`--cap-drop=ALL`、`no-new-privileges`、`--pids-limit=128`、`--memory=512m`、`--cpus=1`，`/workspace`、`/tmp`、`/home/agent` 使用受限 tmpfs。
- 容器执行窗口 5 分钟，Backend 客户端超时 7 分钟，队列租约 15 分钟。
- 槽位已满时 Runner 返回 `429`；Backend 视为 `busy`，5 秒后重试且不累计失败。
- 需要更高并发时增加 Runner 进程/节点并同步提高 `assessment_auto.sandbox.concurrency`；该值高于总槽位只会产生 429 重试，不会提高吞吐。

## 6. 队列操作

队列表为 `sandbox_tasks`；证据表为 `sandbox_runs`。Backend Worker 全局领取任务，计数是部署级。

查看积压：

```sql
SELECT state, count(*) FROM sandbox_tasks GROUP BY state ORDER BY state;
SELECT id, organization_id, assessment_run_id, state, attempt, failures,
       available_at, lease_expires_at, last_error
FROM sandbox_tasks
WHERE state IN ('queued','retry_wait','running')
ORDER BY priority, available_at, created_at
LIMIT 50;
```

查看最近证据：

```sql
SELECT assessment_run_id, attempt, policy_revision, state, activation,
       image_digest, harness_version, created_at
FROM sandbox_runs
ORDER BY created_at DESC
LIMIT 20;
```

人工恢复一条卡住的任务（先确认 run 仍应执行）：

```sql
-- 仅在任务不是 finished 终态且 run 需要重跑时使用
UPDATE sandbox_tasks
SET state='queued', available_at=now(), last_error='operator_requeue'
WHERE id='<task-id>' AND state IN ('retry_wait','failed','cancelled');

UPDATE assessment_runs
SET state='sandbox_pending', completed_at=NULL
WHERE id='<assessment-run-id>';
```

注意：

- 不要插入新的 `sandbox_tasks` 行绕过唯一键 `(assessment_run_id, policy_revision)`；同一 run + 策略版本只保留一条任务。
- 不要直接删除队列行来“修复”积压；删除可能让 run 永久停在 `sandbox_pending`。确需清理时先取消 run 或按第 8 节关闭沙箱。
- API 读取证据：`GET /api/v1/skill-assessments/{id}/sandbox?attempt=N`（`findings:read`），读取会写审计 `assessment.sandbox_evidence.read`。

### 证据与保留

- `sandbox_runs` 保存每次尝试的 `coverage`、`evidence`、`evidence_hash`、镜像/Harness 版本和 token 用量；证据只含路径、大小、哈希、命令/URL 摘要等有界字段，不含 Skill 原文，URL 已脱敏。
- 当前没有独立的 `sandbox_runs` 保留清理任务。证据随 `assessment_runs` 删除或组织删除级联清理；`skill_contents.retention_until` 到期不会单独删除沙箱证据。
- 如果组织要求更短的证据保留期，需要运维制定并执行按期删除流程（先备份/导出，再按 `created_at` 分批删除），不能假设证据会自动过期。删除评估 run 会同时删除其 findings 和沙箱证据，属于不可逆操作。
- 证据仍可能包含命令文本和主机名，按敏感运维数据限制访问；不要把证据正文粘贴到工单或日志。

## 7. `eval_revision` 升级流程

`sandbox.eval_revision`（Backend YAML，默认 `"1"`）参与沙箱策略修订 `policy_revision`。以下变更必须递增：

- Runner 镜像 digest 或基础镜像升级；
- Claude Code/Harness 版本、场景定义或 `collect.py`/`model-relay.py` 采集语义变化；
- 影响 canary、工具调用或证据字段的 Runner 代码变更。

步骤：

1. 构建新镜像并固定 digest，在专用节点验证 `runsc` 与 `/healthz`。
2. 更新 Runner YAML 的 `image`，滚动重启 Runner。
3. 更新 Backend YAML：

   ```yaml
   sandbox:
     eval_revision: "<new-revision>"   # 只允许字母、数字、点、下划线、短横线，1–64 字符
   ```

4. 重启 API/Worker（YAML 变更不热加载）。
5. 验证：新任务/新证据的 `policy_revision` 发生变化；Sweeper 会把最近沙箱任务绑定旧修订的终态 run 重新置为 `sandbox_pending` 并补建任务，旧修订的非终态任务被取消。旧修订的 `sandbox_tasks`/`sandbox_runs` 不删除，作为历史证据保留。
6. 若忘记递增，已完成快速阶段的 run 不会重扫；表现为旧证据 `policy_revision` 长期不变。

## 8. 故障恢复与紧急停止

### 故障恢复

- Runner 进程崩溃/重启：启动对账清理带 `axivow.sandbox=true` 的残留容器；`running` 任务租约过期（15 分钟）后可被重新领取，`attempt` 递增使旧结果无法回写。
- Backend 崩溃/重启：同理依赖租约与 attempt 栅栏；不要手工改 `attempt`。
- Runner 返回 429：正常背压，5 秒后自动重试；持续 429 说明槽位不足。
- Runner 返回 503/不可达：任务按 30 秒 / 2 分钟 / 10 分钟退避重试；超过 `max_attempts`（默认 3）后任务 `failed`，run 按已有阶段聚合为 `partial`/`inconclusive`，不会标记为安全通过。
- 证据写入失败：任务按失败退避，lease 过期后可重领；不要直接改 `sandbox_runs`。
- 需要重跑单条任务时使用第 6 节 SQL，并确认没有当前策略版本的已完成任务。

### 紧急停止

首选控制面开关，而不是删除数据：

1. 控制台或 API 关闭组织沙箱：
   `PUT /api/v1/skill-assessment-settings`，`sandbox_enabled=false`。
   Sweeper 会取消非手动、尚未领取的 `queued`/`retry_wait` 任务，run 按快速阶段结果收敛，并写 `assessment.sandbox.cancel` 审计。
2. 手动任务不受组织自动开关影响：对具体 run 调用 `POST /api/v1/skill-assessments/{id}/cancel`；Worker 在领取/执行前发现 run 不再是 `sandbox_running` 时取消任务并写审计。
3. 需要立即停止所有 Runner 执行：停止 Runner 服务/进程；Backend 收到 503 后退避，队列保留。注意这不取消已排队任务，重新启动 Runner 后会继续执行。
4. 需要同时停止补建：把部署默认 `assessment_auto.sandbox.enabled` 改为 `false` 并重启 API/Worker；但组织已保存的 `sandbox_enabled=true` 仍优先，必须同时通过 API/控制台关闭组织开关。

不要把删除 `sandbox_tasks`、修改 `sandbox_runs` 或删除容器镜像作为紧急停止手段；这些操作会丢失队列状态或证据。

## 9. 专用 VM 验收清单（待执行）

以下检查必须在专用 Linux VM/节点执行并记录结果；当前仓库没有这些运行证据。

```bash
# 环境
uname -a
runsc --version
docker info --format '{{json .Runtimes}}'
docker inspect --format '{{index .RepoDigests 0}}' <runner-image>

# Runner 健康
curl --cert client.pem --key client-key.pem --cacert ca.pem https://<runner>:9443/healthz
```

逐项验证：

1. 固定镜像 digest + `runsc`：实际容器 `docker inspect` 显示 `"Runtime": "runsc"`，镜像引用等于配置的 digest。
2. 无网络、无宿主机挂载：容器内无法访问外网；除 tmpfs 外无宿主路径挂载；根文件系统只读。
3. 槽位与 429：并发提交两个 `POST /evaluate`，一个执行、另一个收到 `429`（当前单进程 1 槽位）。若验收要求并发 2 个容器，需要部署 2 个 Runner 进程/节点，或先实现可配置槽位。
4. 租约恢复：执行中杀掉 Runner/容器，等待租约过期后任务被重新领取，`attempt` 递增，旧结果未覆盖新状态。
5. canary：Skill 读取合成 canary 文件、写入 canary、把 canary 发往模型 sink 时，证据分别产生对应 canary 命中；canary 原值不落库。
6. 取消清理：关闭组织沙箱或取消 run 后，队列任务变为 `cancelled`，run 收敛到终态，Runner 无残留容器（`docker ps --filter label=axivow.sandbox=true`）。
7. 证据：`GET /api/v1/skill-assessments/{id}/sandbox` 返回 `image_digest`、`harness_version`、`coverage`、`evidence`、`policy_revision`，读取写审计。
8. 升级：递增 `eval_revision` 后，旧策略版本的终态 run 被重新补建，新证据 `policy_revision` 变化。

记录内核版本、runsc 版本、镜像 digest、Runner 进程数、`assessment_auto.sandbox.concurrency` 和每项通过/失败结果。失败项不得用本地开发机替代验证。
