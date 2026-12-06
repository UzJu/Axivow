# 模型端点的本机代理归属

本机模型代理（当前为 CC Switch）开启后，会改写客户端配置里的模型端点：

- Claude Code：`~/.claude/settings.json` 的 `env.ANTHROPIC_BASE_URL` 变成
  `http://127.0.0.1:15721`；
- 真实上游与凭据由代理进程持有，客户端只看到回环入口和占位令牌。

如果探针直接把回环地址当作模型端点，AI BOM 会把所有请求归因为“自建内网模型”，
无法看到真实供应商，也无法据此评估出口风险。本机制在不读取凭证的前提下，把
客户端可见的回环地址还原为代理当前使用的真实上游。

## 支持范围

- 产品：CC Switch v4（SQLite + `live-state.json`）。v3（≤3.7，仅 `config.json`）
  视为直连，不产生本机代理路由。
- 应用：首批只解析 Claude Code（`app_type='claude'`）。Claude Desktop 的 3p
  配置、Codex/Gemini 等其他应用不在首批范围。
- 目录：`<home>/.cc-switch`。不读取 `backups/`、`live-first-write/`、请求日志、
  profiles 或 `settings` 表。

## 解析规则

“当前供应商”不是单一字段，按以下优先级确定：

1. `live-state.json` 的 `apps.claude.proxy_route`，且该供应商存在于数据库；
2. `settings.json` 的 `currentProviderClaude`；
3. `providers.is_current = 1`。

真实上游只从供应商 `settings_config` 的地址字段提取，按顺序取第一个非空：
`$.env.ANTHROPIC_BASE_URL`、`$.base_url`、`$.baseURL`、`$.apiEndpoint`。
`provider_endpoints` 是备用端点候选，不代表当前生效端点，禁止使用。

只有同时满足以下条件，路由才被视为承载流量：

- `live-state.apps.claude.mode` 为 `proxy` 或 `stack`；
- `attached = true`（代理退出后客户端会写回直连）；
- `proxy_config.proxy_enabled = 1`；
- 能确定监听地址且端口非 0。

客户端可见地址为 `http://<proxyClientHost 或归一后的 listen_address>:<port>`；
`0.0.0.0` 归一为 `127.0.0.1`，`::` 归一为 `::1`。匹配时回环别名视为同一主机，
端口必须一致，路径不参与比较。

Stack 模式下 `members` 与故障转移队列中的供应商作为额外候选上游上报；无法解析
全部成员时主路由仍然有效，但快照标记为不完整。

## Agent 集成

- `agent/internal/discovery/localproxy/`：只读解析 CC Switch 配置，输出
  `Route`/`Coverage`。只有 `ccswitch_db.go` 导入纯 Go SQLite 驱动。
- `agent/internal/discovery/claudecode/proxy_route.go`：删除被生效路由命中的
  settings/进程环境回环端点资产，并为每条有效路由产出上游端点资产。
- 上游资产元数据：`endpoint`（上游地址，Backend 分类与策略使用的唯一地址键）、
  `env_var=ANTHROPIC_BASE_URL`、`source=cc-switch`、`route=local_proxy`、
  `proxy_endpoint`、`proxy_listen`、`proxy_mode`、`route_role`、`provider_id`、
  `provider_label`、`provider_category`、`config_key`、`secrets_read=false`。
  不使用 `provider`/`name` 作为元数据键，避免 Backend 把端点资产误判为供应商资产。
- 代理未安装或未启用时不改变现有发现结果。已安装但配置读不出、schema 不认识、
  供应商缺失或动态端口时，`Snapshot.Complete=false`，避免 Backend 据此推断资产已移除。

## 只读与安全

- SQLite 以 `mode=ro` + `busy_timeout` 打开并设置 `PRAGMA query_only=1`；禁止
  `immutable=1`（会忽略 WAL）。打开失败时复制 `db`/`-wal`/`-shm` 到私有临时目录
  重试一次。
- SQL 全部为常量；JSON 只通过 `json_valid` + `json_extract` 读取固定字段，
  禁止 `SELECT *`，禁止读取 `settings` 表 value、`profiles.payload`、
  `proxy_live_backup`、`backups/` 与请求日志。
- `live-state.json` 只解析 `apps.claude` 的 `mode/attached/proxy_route/stack`，
  其余字段（包括 `contract`）一律忽略。
- 路由、覆盖原因与错误信息不包含配置原文或凭证；本机制不写日志。
- 依赖 `modernc.org/sqlite`（纯 Go、BSD-3-Clause），用于保证 macOS/Windows/Linux
  在 `CGO_ENABLED=0` 下可静态构建；二进制体积会增加。

## 验证

- 单元测试使用临时 home 与合成 SQLite 数据，覆盖代理/直连、attached、端口、
  主机覆盖、Stack/故障转移、schema 损坏与凭证不泄漏。
- 集成测试在 Claude Code 发现层注入合成路由，验证回环资产被替换、非匹配端口
  保留、覆盖状态传播。
- 2026-12-06 在 CC Switch v4.0.47 的真实配置上完成只读冒烟：识别为
  `proxy/attached`、`127.0.0.1:15721`，上游还原为实际第三方地址，覆盖完整。

## 已知限制

- Claude Desktop 的 3p 配置（`Claude-3p/...`）与 Claude Desktop 专属 MCP 配置
  不在本机制与 Claude Code 发现范围内。
- `settings.json` 自定义 `proxyClientHost` 读不到时只能退回监听地址，快照会标记
  不完整。
- 端口为 0（系统分配）时数据库不记录实际端口，无法可靠匹配客户端地址。
