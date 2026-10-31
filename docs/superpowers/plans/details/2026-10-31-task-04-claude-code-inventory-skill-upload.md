# Task 4 详细设计：Claude Code 资产发现与 Skill 完整上传

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 1 的 AssetSnapshot 与内容上传契约以及 Task 3 已注册的 Agent 身份。
- 本文是 Task 4 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 4: Claude Code 资产发现与完整 Skill 上传

**Files:**
- Create: `agent/internal/discovery/claudecode/{agents,skills,mcp,plugins,prompts,endpoints}.go`
- Create: `agent/internal/inventory/{snapshot,diff,upload}.go`
- Create: `backend/internal/inventory/{asset,version,relationship,ingest}.go`
- Create: `backend/internal/storage/postgres/asset_repository.go`
- Create: `backend/migrations/00002_asset_inventory_and_skill_content.sql`
- Modify: `agent/internal/transport/`, `backend/internal/transport/agentgrpc/`, `backend/internal/app/`
- Create: integration fixtures under `test/integration/agent-backend/fixtures/`

**Interfaces:**
- Discovery covers Claude Code product/version/path/config sources, workspaces, Skills, MCP server/tool declarations, Plugins, Prompt/instruction files, Hooks and declared model endpoints. Each result carries evidence path/source, hash/version, collection time and confidence.
- Asset metadata and relationships travel through the versioned gRPC asset protocol. Skill bytes use the separate HTTPS upload route with content hash, archive format, declared byte count, idempotency key and explicit authorization.
- Postgres stores immutable Skill content versions in a dedicated `BYTEA`/TOAST table with hash, organization, source endpoint, owner, size, retention/deletion metadata and audit references; set an application upload limit below PostgreSQL field maximum.
- Actual process network endpoint evidence remains separate from declared config endpoint. Do not collect environment-variable secret values, tokens or API keys.

- [ ] Write `TestAssetSnapshotIdempotencyAndTombstone`, `TestDiscoveryNeverUploadsCredentialValue` and `TestSkillArchiveHashAndBytesRoundTrip`.
- [ ] Implement OS-independent Claude Code discovery interfaces plus per-OS file and process source adapters; unsupported/permission-denied results carry a reason, not an empty success.
- [ ] Implement stable asset IDs, snapshot/delta merge, duplicate suppression, removed/tombstone state and provenance relationships.
- [ ] Implement bounded, authenticated, idempotent Skill archive upload with whole-archive retry on interrupted transfers, server-side hash verification, content retrieval authorization and deletion/retention audit.
- [ ] Run Agent discovery, Backend repository tests and `go test ./test/integration/agent-backend/...` with synthetic data only.

## 功能实现设计

### 4. Claude Code 资产发现与完整内容

#### 4.1 实际发现来源

使用 Claude Code 官方公布的设置层级作为发现源；按 OS 解析用户主目录和工作区根目录，不通过 shell 展开任意命令：

| 对象 | 发现路径/来源 | 上传内容 |
| --- | --- | --- |
| Claude Code 安装 | PATH 中解析 `claude` 可执行文件、已运行进程 executable/version、Desktop/VS Code 运行表面（权限允许） | 产品、版本、安装路径、文件签名/哈希，不采集认证数据库 |
| 用户/项目设置 | `~/.claude/settings.json`、`<workspace>/.claude/settings.json`、`settings.local.json`、有效的 managed settings 路径 | 解析 Hook/Plugin/模型配置元数据；env/header/token 字段仅记录键名和“存在”，值不上传 |
| MCP | 用户级 `~/.claude.json` 及项目 `.mcp.json` 的 `mcpServers` | server 名、transport、脱敏 command/args、URL host/path；不上传 `env`/`headers` 值 |
| Skill | 用户 `~/.claude/skills/**/SKILL.md`、工作区 `.claude/skills/**/SKILL.md`、嵌套 `.claude/skills/`；插件中注册的 skills | Skill 目录完整文件树的确定性归档；记录 scope、目录、主 `SKILL.md` 和 hash |
| Plugin/Mods | settings 中启用的插件来源、Claude Code plugin cache/manifest、插件目录中 `.claude-plugin/plugin.json`、`hooks/`、`.mcp.json`、skills/agents | manifest/版本/组件清单、来源和哈希；插件代码是否作为 Skill Content 上传须按资产策略单独配置，首期至少收元数据和签名/哈希 |
| Prompt/指令 | 工作区内 `CLAUDE.md`、`CLAUDE.local.md`、用户 `~/.claude/CLAUDE.md`、legacy commands 目录 | 资产元数据、路径与哈希；是否上传正文由组织内容策略控制，默认不上传非 Skill Prompt 正文 |
| 模型端点 | Settings JSON 中模型字段及 `env` 中 `ANTHROPIC_BASE_URL` 等非凭证地址；进程环境只读获取已知 endpoint 名和值 | 规范化为 scheme/host/port/path；删除 query/userinfo；API Key/token 及 credential store 不读取 |

只扫描当前用户、受管工作区和管理员配置的根目录；跳过 symlink 指向根目录外路径、`.git`、缓存、node_modules 和系统凭证库。每条发现带 `source_scope/source_path/source_hash/observed_at/permission_state/adapter_version`。路径无权访问时记 `permission_denied`，不可据此删除旧资产。

#### 4.2 扫描与去重

Agent 首次启动扫描一次；此后每 15 分钟按配置周期扫描，加文件系统 watcher 触发增量扫描。Watcher 丢事件或进程重启不影响一致性，周期全扫用于对账。一个 `scan_id` 表示一个 source root；仅在扫描完成且所有目录读取成功时标 `complete=true`。Backend 对完整扫描中缺席的旧 endpoint observation 标 `removed`；不完整扫描只更新可见内容，不推断移除。

数据库拆分定义与安装实例：`assets` 是组织级组件定义；`asset_versions` 以 `(organization_id, asset_id, content_hash)` 唯一；`endpoint_asset_observations` 以 `(endpoint_id, source_scope, source_key)` 唯一，保存现场版本、首次/最近发现和状态；`asset_relationships` 表示 Agent→Skill/MCP/Plugin/Prompt/ModelEndpoint 等关系。相同 Skill hash 在多个端点只存一份 Skill content，但保留每个端点的 observation。Hash 相同表示内容相同，不足以证明发布者相同；来源签名/URL仍单独保存。

MCP server 含敏感值的 `env`、Header、API key 字段不复制进 Asset JSON；只记录字段名、数量、是否存在和经清洗的 server endpoint。Settings 原文只在 Agent 本地解析，不将配置文件副本作为事件上传。

#### 4.3 Skill archive 上传协议

Agent 对 Skill 目录中所有普通文件生成排序后的 tar.gz：path 使用相对 POSIX 路径、禁止 `..`/绝对路径、固定 mtime=0、清除 owner/group、文件 mode 统一为安全值；不跟随 symlink，symlink 作为 link entry 保存但不能指向目录外。包含 Skill 支持文件，不只上传 `SKILL.md`。压缩后计算 `SHA-256`，对每个文件另算 SHA-256，manifest 列路径、大小、mode、hash。

Agent 先在 gRPC AssetSnapshot 声明 SkillVersion `content_state=pending`，后通过 HTTPS 并以设备 Bearer 令牌 `PUT /api/v1/agent/skill-contents/{sha256}` 发送 `application/gzip` 完整 archive，Header 包含 `Idempotency-Key` 与字节长度。默认 YAML 限额 50 MiB；超过限额不截断，状态置 `too_large` 并报告大小。连接中断则从头重传；同租户同 hash 已存在返回 204，重复请求不产生副本。Backend 流式写到权限 0600 的临时文件，同时计数/算 hash，全部校验通过后单事务把 `BYTEA`、manifest、asset version 写入 PostgreSQL；临时文件即刻删除。并发上传限额和 body 大小在 YAML 控制。

API 只有拥有 `assets:content_read` 权限的用户可读出 Skill 原文；每次访问记录操作者、endpoint、hash、用途和时间。删除操作先置 tombstone，按保留期清理内容 row；AuditRecord 不保存原文。上传状态为 `pending_uploaded_scanning_scanned_failed_too_large` 之一，Frontend 展示原因为何没有完整内容。
## 官方接口参考

资产发现路径需逐版本维护，并以官方 scope/优先级为准：[Settings](https://code.claude.com/docs/en/settings)、[MCP](https://code.claude.com/docs/en/mcp)、[Skills](https://code.claude.com/docs/en/skills)、[Plugins](https://code.claude.com/docs/en/plugins)。
