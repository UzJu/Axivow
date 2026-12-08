# 模型端点的本机代理归属

本机模型代理（当前为 CC Switch）开启后，会改写客户端配置里的模型端点：

- Claude Code：`~/.claude/settings.json` 的 `env.ANTHROPIC_BASE_URL` 变成
  `http://127.0.0.1:15721`；
- Claude Desktop：`Claude-3p/configLibrary/` 中 profile 的
  `inferenceGatewayBaseUrl` 变成 `http://127.0.0.1:15721/claude-desktop`；
- 真实上游与凭据由代理进程持有，客户端只看到回环入口和占位令牌。

如果探针直接把回环地址当作模型端点，AI BOM 会把所有请求归因为“自建内网模型”，
无法看到真实供应商，也无法据此评估出口风险。本机制在不读取凭证的前提下，把
客户端可见的回环地址还原为代理当前使用的真实上游。

本机制同时上报 CC Switch 中所有应用（Claude Code、Claude Desktop、Codex、
Gemini、Grok、Hermes 等）的全部已配置供应商，而不只是当前在用项，便于 AI BOM
展示端点全貌；只有当前在用且流量确实经代理转发的路由参与回环资产替换。

## 支持范围

- 产品：CC Switch v4（SQLite + `live-state.json`）。v3（≤3.7，仅 `config.json`）
  视为直连，不产生本机代理路由。
- 应用：按数据库 `providers.app_type` 枚举，当前包括 `claude`、
  `claude-desktop`、`codex`、`gemini`、`grokbuild`、`hermes`、`openclaw`、
  `opencode`、`workbuddy`、`dsh`、`pi`、`mcode`、`kimi`、`agy`、`omp`、
  `copilot`、`codebuddy`、`zcode`；未知 `app_type` 按原值上报。
  - Claude Code 客户端端点为 `http://<host>:<port>`；
  - Claude Desktop 为 `http://<host>:<port>/claude-desktop`；
  - Codex 为 `http://<host>:<port>/codex/v1`，Gemini 为 `.../gemini`，
    Grok 为 `.../grokbuild/v1`，Antigravity 为 `.../agy`。
- 模型端点资产按应用归属产品：`claude`/`claude-desktop` → `claude-code`，
  `codex` → `codex`，`gemini` → `gemini-cli`，`dsh` → `deepseek-harness`，
  其余使用同名产品；未知应用使用原始 `app_type`。
- Claude Desktop 3p 网关配置：直接读取
  `<home>/Library/Application Support/Claude-3p/configLibrary/*.json`（Windows 另有
  `AppData/Roaming` 与 `AppData/Local`，Linux 为 `~/.config/Claude-3p/...`），
  解析 `inferenceGatewayBaseUrl` 与 `inferenceProvider`。
- 目录：`<home>/.cc-switch`。不读取 `backups/`、`live-first-write/`、请求日志、
  profiles 或 `settings` 表。

## 解析规则

每个应用独立确定“当前供应商”，按以下优先级：

1. `live-state.json` 的 `apps.<app>.proxy_route`，且该供应商存在于对应 `app_type`；
2. `settings.json` 的 `currentProvider<App>`（`Claude`、`ClaudeDesktop`、`Codex`
   等，按驼峰转 kebab-case 对应 `app_type`）；
3. 该 `app_type` 下 `providers.is_current = 1`。

真实上游从供应商 `settings_config` 的固定字段提取，按顺序取第一个非空：
`$.env.ANTHROPIC_BASE_URL`、`$.env.GOOGLE_GEMINI_BASE_URL`、
`$.env.GEMINI_BASE_URL`、`$.env.OPENAI_BASE_URL`、`$.env.XAI_BASE_URL`、
`$.base_url`、`$.baseURL`、`$.apiEndpoint`；若仍为空，读取 `$.config`（TOML）
中的 `model_provider` 对应 `[model_providers.<id>].base_url`、第一个非空
`model_providers.*.base_url` 或顶层 `base_url`。`provider_endpoints` 是备用端点
候选，不代表当前生效端点，禁止使用。

每次 `Resolve` 返回全部应用的路由：

- 当前供应商：`role=primary`、`in_use=true`；
- Stack 成员与故障转移队列：保持 `stack_member` / `failover` 角色，`in_use=false`；
- 其余所有有上游的已配置供应商：`role=configured`、`in_use=false`；
- 所有路由 `configured=true`。同一供应商 id 只产出一条路由。

只有同时满足以下条件，路由才 `Active()`（流量确实经本地代理转发）：

- `in_use=true`；
- `live-state.apps.<app>.mode` 为 `proxy` 或 `stack`；
- `attached = true`（代理退出后客户端会写回直连）；
- 该应用的 `proxy_config.proxy_enabled = 1` 且端口非 0；
- 客户端端点非空。

每个应用读取自己的 `proxy_config` 行；`claude-desktop` 没有独立行，回退到
`claude` 行。没有代理行或端口为 0 时仍上报已配置供应商，但不产生客户端端点，
`Active()` 为 false，快照标记对应覆盖缺口。

客户端可见地址为 `http://<proxyClientHost 或归一后的 listen_address>:<port>`，
再追加各应用路径；`0.0.0.0` 归一为 `127.0.0.1`，`::` 归一为 `::1`。匹配时
回环别名（localhost/127.0.0.1/::1）视为同一主机，端口必须一致，路径去除尾部
斜杠后精确比较。因此 Claude Code 只匹配无路径端点，Claude Desktop 只匹配
`/claude-desktop`，两个共享端口的应用不会互相替换。非 Claude 应用的回环资产
替换按主机与端口匹配，避免客户端拼接路径差异造成漏替换。

Direct 模式没有回环端点：当前供应商仍 `in_use=true`，但不产生 `Endpoint`，
`Active()` 为 false，其余供应商仍作为 `configured` 上报。

模型名是展示用元数据，尽力提取：供应商 `settings_config` 的
`$.env.ANTHROPIC_MODEL`、`$.env.ANTHROPIC_SMALL_FAST_MODEL`、
`$.env.ANTHROPIC_DEFAULT_OPUS_MODEL` / `SONNET` / `HAIKU`、`$.env.GEMINI_MODEL`、
`$.default_model`、`$.model`、`$.config.model.name`、`$.models[].id/name/model`、
`$.modelCatalog.models[].model/displayName`，以及 TOML `config` 的 `model`；
3p 配置的 `inferenceModels` 只提取字符串型的 `id`/`name`/`model` 或字符串条目。

Stack 模式下 `members` 与故障转移队列中的供应商按各自 `app_type` 解析；无法解析
全部成员时主路由仍然有效，但快照标记为不完整。

## Agent 集成

- `agent/internal/discovery/localproxy/`：只读解析 CC Switch 配置，按
  `app_type` 输出全部应用的 `Route`/`Coverage`。只有 `ccswitch_db.go` 导入纯 Go
  SQLite 驱动。
- `agent/internal/app/ccswitch_discovery.go`：把非 Claude 应用的全部供应商并入
  对应产品的发现快照（Codex、Hermes、OpenClaw、WorkBuddy、DeepSeek Harness
  等）；没有适配器快照的产品（Gemini、Grok 等）创建独立快照。产品配置已报告
  同一上游时只跳过“当前在用”的重复项，已配置但未在用的供应商即使共用同一
  上游也逐条保留。上一轮出现、本轮消失的独立产品会收到一条完整空快照以回收
  旧观测。
- `agent/internal/discovery/claudecode/proxy_route.go`：只处理 Claude Code 与
  Claude Desktop 路由，为所有带上游的路由产出模型端点资产；只有 `Active`
  路由参与删除被命中的 settings/进程环境变量/Claude Desktop 3p 回环端点资产。
  未命中的 3p 资产（例如直连网关）原样保留。
- `agent/internal/discovery/claudecode/desktop_config.go`：解析 Claude Desktop 3p
  配置，产出 `source=claude-desktop-3p` 的模型端点资产；文件不存在不算缺口，
  读取/JSON 解析失败使快照不完整且不产生占位资产，无效地址跳过。
- 上游资产元数据：`endpoint`（上游地址，Backend 分类与策略使用的唯一地址键）、
  `source=cc-switch`、`route=local_proxy`、`cc_switch_app`、`proxy_endpoint`、
  `proxy_listen`、`proxy_mode`、`route_role`、`in_use`、`configured`、
  `provider_id`、`provider_label`、`provider_category`、`config_key`、
  `secrets_read=false`，有模型时附 `models`。`config_key` 由实际命中的固定
  字段生成（如 `providers.settings_config.env.GOOGLE_GEMINI_BASE_URL`）。
  Claude Code 资产另带 `env_var=ANTHROPIC_BASE_URL`；Claude Desktop 资产不带
  `env_var`，改带 `client_config_key=inferenceGatewayBaseUrl`。不使用
  `provider`/`name` 作为元数据键，避免 Backend 把端点资产误判为供应商资产。
- 3p 资产元数据：`endpoint`、`source=claude-desktop-3p`、
  `config_key=inferenceGatewayBaseUrl`、`gateway_provider`（非空时）、`profile`
  （文件名去 `.json`）、`app_surface=desktop`，有模型时附 `models`。
- 代理未安装或没有可上报路由时不改变现有发现结果。已安装但配置读不出、schema
  不认识、当前供应商缺失、动态端口或任一应用解析失败时，`Snapshot.Complete=false`，
  避免 Backend 据此推断资产已移除。

## 只读与安全

- SQLite 以 `mode=ro` + `busy_timeout` 打开并设置 `PRAGMA query_only=1`；禁止
  `immutable=1`（会忽略 WAL）。打开失败时复制 `db`/`-wal`/`-shm` 到私有临时目录
  重试一次。
- SQL 全部为常量；`providers` 查询全部按 `app_type` 绑定参数；JSON 只通过
  `json_valid` + `json_extract` 读取固定字段，禁止 `SELECT *`，禁止读取 `settings`
  表 value、`profiles.payload`、`proxy_live_backup`、`backups/` 与请求日志。
- `live-state.json` 只解析 `apps.*` 的 `mode/attached/proxy_route/stack`，其余
  字段（包括 `contract`）一律忽略；`settings.json` 只解析 `proxyClientHost` 与
  所有 `currentProvider<App>` 字符串字段，其余设置不进入结构体。
- 供应商 `config`（TOML）只读取 `base_url`、`model`、`model_provider` 与
  `model_providers.*.base_url`；整段配置不落日志、不进入资产。
- Claude Desktop 3p 配置只读取 `inferenceGatewayBaseUrl`、`inferenceProvider` 与
  `inferenceModels` 的模型标识；`inferenceGatewayApiKey` 等凭证字段一概不读、
  不上报。
- 路由、覆盖原因与错误信息不包含配置原文或凭证；本机制不写日志。
- 依赖 `modernc.org/sqlite`（纯 Go、BSD-3-Clause），用于保证 macOS/Windows/Linux
  在 `CGO_ENABLED=0` 下可静态构建；二进制体积会增加。

## 验证

- 单元测试使用临时 home 与合成 SQLite 数据，覆盖代理/直连、attached、端口、
  主机覆盖、双应用路径隔离、全部供应商上报（`in_use`/`role=configured`）、
  Stack/故障转移、schema 损坏与凭证不泄漏。
- 发现层测试用 `Desktop3PConfigPaths` 定位平台配置目录写入合成 3p 配置，验证
  端点资产、元数据、`_meta.json` 排除、无效地址跳过，以及快照/资产 JSON 不含
  `inferenceGatewayApiKey`；注入 `claude-desktop` 路由后验证命中的回环 3p 资产
  被替换为上游（不带 `env_var`），未命中的非回环资产保留。
- 集成测试验证只有 `Active` 路由替换回环资产；direct/未在用路由只上报不替换。
- 单元测试覆盖多应用解析：Codex TOML 上游与模型、Gemini 环境变量、
  Hermes `base_url`/模型数组、各应用代理路径与 `in_use` 角色，以及凭证不进入
  路由。
- 发现层测试验证 CC Switch 资产并入已有产品快照、回环 `base_url` 按 host/port
  替换、没有适配器的产品创建独立快照、同上游的多个已配置供应商全部保留，以及
  上一轮产品消失后补发完整空快照。
- 2026-12-06 在三台真实配置上完成只读冒烟（CC Switch v4.0.47）：
  - macOS `proxy/attached`、`127.0.0.1:15721`：Claude Code 与 Claude Desktop 路由均生效，回环地址还原为真实上游；Codex 与 Hermes 的全部已配置供应商同时上报，覆盖完整；
  - Windows `direct`：Claude 的 3 个有上游的已配置供应商全部上报，当前供应商 `in_use=true`、其余 `role=configured`；
  - Ubuntu `direct`：当前第三方供应商上报且 `in_use=true`，覆盖完整。

## 已知限制

- `settings.json` 自定义 `proxyClientHost` 读不到时只能退回监听地址，快照会标记
  不完整。
- 端口为 0（系统分配）时数据库不记录实际端口：上游供应商仍会上报，但不生成
  客户端端点，也不替换回环资产。
- 没有上游地址的官方/默认供应商不生成端点资产；不猜测官方地址。
- Codex、Gemini、Grok、Antigravity 的客户端路径来自 CC Switch 路由表；未知
  应用只上报主机端口。非 Claude 应用的回环替换按主机与端口比较，若同一产品
  快照中存在同端口的其他回环资产，也会被视为代理入口。
- 同一供应商 id 若同时存在于两个 `app_type` 且上游不同，Claude Code/Desktop
  的上游资产按 source key 去重时可能只保留一条；真实 CC Switch 使用每应用
  独立 UUID，通常不发生。
- 模型名提取为尽力而为：只覆盖上述固定字段，未知字段或非字符串值不展开；
  TOML 供应商只解析 `base_url`/`model`，其他结构不展开。
- 未知 `app_type` 使用原始值作为产品 ID，控制台可能只显示通用图标和原始 ID。
