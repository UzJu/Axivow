# Task 8 详细设计：Docker 自托管部署、运行配置与集成验收

> 2026-12-05 注记：本文为 2026-10-31 首阶段历史设计；独立 `migrator` Compose 服务未落地，当前 Compose 为 web/api/worker/postgres（Gateway 可选），迁移由 API/Worker 启动时用 goose 应用，见 `deployments/docker/compose.yaml` 与 `docs/architecture/deployment.md`。

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 2–7 的服务和协议实现；Gateway 不部署，Sandbox Runner 单独隔离。
- 本文是 Task 8 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 8: Compose 发行包、运维与首阶段端到端验收

**Files:**
- Create: `deployments/docker/compose.yaml`, `compose.production.yaml`
- Create: Backend/Web/PostgreSQL Dockerfiles and NGINX config under `deployments/docker/`
- Create: `deployments/docker/migrations/` and PostgreSQL secret-file bootstrap entrypoint
- Modify: `docs/architecture/deployment.md`, `deployments/docker/README.md`, root `README.md`, module READMEs
- Create: release/installation/upgrade/backup scripts and `test/integration/agent-backend/`, `test/integration/assessment/`

**Interfaces:**
- Services: `web`, `api`, `worker`, `migrator`, `postgres`; no Gateway service/profile in the first-stage release. Sandbox runner is a separately provisioned Linux host.
- Pin OCI versions and digests. Axivow processes read mounted YAML via `--config`; secrets are read-only secret files; no Compose environment injection. PostgreSQL 18 uses `/var/lib/postgresql` volume layout.
- Release bundles include signed per-OS Agent artifacts, compose files, safe YAML examples, secret setup guide, migration/rollback notes and verified checksums.

- [ ] Write compose validation and startup smoke verification for `web/api/worker/migrator/postgres`, secret-file PostgreSQL initialization, volume persistence and nonroot/read-only runtime policy.
- [ ] Implement install → initialize `admin/123456` → forced password change → create endpoint group/user → download/install probe → enroll/heartbeat → discover assets/Skill upload → view AI finding → run two parallel Claude Code Sessions → observe event → publish Block policy → verify supported action → Kill Switch → uninstall.
- [ ] Add recovery validation: stop Backend, collect bounded local spool, restore connection, verify ACK replay without duplicates; restore DB backup with full Skill content and audit references.
- [ ] Validate macOS, Windows and Linux install/upgrade/rollback/uninstall on native runners; validate Agent adapter behavior against declared Claude Code versions/surfaces.
- [ ] Verify runtime event/DLP coverage claims, organization scoping, sandbox isolation, signatures/digests and deployment upgrade path before release sign-off.
- [ ] Run `docker compose config --quiet`, `go test ./...`, `go vet ./...`, release builds for each declared OS/architecture, integration suite, frontend tests/build and Markdown link/consistency checks; record exact tool outputs and any unsupported capability.

## 功能实现设计

### 9. Docker 自托管启动和配置

首阶段 Compose services 固定为 `web/api/worker/migrator/postgres`。不含 `gateway` profile。`api` 对浏览器 REST 和 Agent gRPC 服务；`worker` 负责扫描任务、AI 调用协调及 runner 任务投递；`migrator` 一次性升级 schema；NGINX 静态页面/API proxy；PostgreSQL 存所有业务/Skill 内容。Sandbox Runner 独立 Linux 主机部署，只经 mTLS pull 任务，不与业务 Compose 共用 Docker Socket。

Backend YAML 新增项按结构维护：

```yaml
http:
  addr: "0.0.0.0:8080"
agent_grpc:
  addr: "0.0.0.0:9443"
  # 每 Agent 设备 Bearer 令牌认证；不使用 CA 或客户端证书。
  # 对外暴露时由部署边界（反向代理/受控网络）提供传输层 TLS。
auth:
  session_idle_minutes: 30
  session_absolute_hours: 12
  login_failures: 5
  login_lock_minutes: 15
agent:
  heartbeat_seconds: 30
  offline_after_seconds: 90
content:
  max_skill_archive_bytes: 52428800
  max_concurrent_uploads: 2
assessment:
  ai_enabled: false # 配置 Provider 与 secret 引用后由管理员启用
  provider_config: "/etc/axivow/providers.yaml"
```

上述样例只展示字段结构；实现时应按实际配置 struct 统一字段名，不可照抄后再暗中增加环境覆盖。AI Provider key、Postgres password、TLS key 从 `/run/secrets/` 读取；应用 YAML 只指向 secret file path。Agent YAML 维护 Backend HTTP/gRPC 地址、scan roots/interval、spool limit、IPC socket、Hook/Mods 开关和本机日志级别。Compose 用 file-backed secrets，不设 `environment:`/`.env`/`${VAR}`。

首次启动：校验 YAML → 等 Postgres healthy → migrator 应用有序 SQL 并执行幂等 bootstrap transaction（初始化 org/角色/admin）→ 启动 API → worker 启动 → web 正常代理；README 告知 admin/123456 首次登录改密。升级：备份数据库（包括 BYTEA Skill）→ 拉取签名镜像 digest → 运行 migrator → 更新 API/Worker/Web → 检查兼容性和健康 → 逐批 Agent 更新。回滚只允许在 schema 向后兼容时退镜像；否则还原备份。

### 10. 配置、失败模式与审计底线

- **配置加载失败**：Axivow 进程启动失败并指出 YAML 字段路径；不回退 env、不猜默认安全策略。
- **Agent 离线**：Console 显示 offline 和最后上报；可用最后一份未过期签名策略在本地执行，事件保留有界 spool。
- **Hook 不可安装/被覆盖**：不自动改 managed settings；报告当前事件集不可用及原因。其他仍支持的 Hook/Mods 继续工作。
- **DLP 无法解析**：不修改数据、不把字段视为 clean；如果匹配规则配置 fail-closed 则只阻断被明确声明的同步控制点，否则允许并告警。
- **资产权限不足/扫描中断**：保留上一次成功快照并注明 stale；不把不可见当作删除。
- **Skill hash/内容不匹配**：拒绝存储并告警，保留 metadata `upload_failed`；绝不扫描被客户端宣称的另一个 hash。
- **AI provider/Runner 不可用**：评估保持 inconclusive/queued，Skill 风险不可标“通过”。
- **Agent action/Kill Switch 无响应**：pending/offline，不显示执行成功；管理员可以撤销设备令牌但不能假称软件已卸载。
- **审计**：记录 actor、organization、target、request/job/event id、before/after hash、结果、时间；不得记录密码、session cookie、Enrollment code、API secret、原始 DLP 命中值。
