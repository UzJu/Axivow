# DeepSeek Harness Adapter 接入契约

本文件是 `deepseek-harness` 产品的唯一实现契约。事件目录、桥接信封、决策语义、安装机制和能力状态以本文件为准；`agent/internal/runtime/catalog.go` 与 `backend/internal/dlp/policy.go` 的目录必须逐项一致，任何一端漂移都由测试固定。

## 1. 版本基线与定位

- 上游：`deepseek-ai/deepseek-harness`，版本 `0.2.2-alpha.2`，源码基线提交 `ce7073d51254c26cd63b22a60835b8f948deb447`。
- 产品 ID：`deepseek-harness`。配置块：`integrations.deepseek_harness`。生命周期：`preview`。
- Harness 基于 Cordis：模型、工具、Agent 循环、会话日志都是插件。Axivow 不以 Hook 兼容桥接入，而是安装一个原生 Cordis bundle。
- 本地链路：**bundle 插件 → 认证 helper → 本地策略 → 返回决策**；helper 失败时调用 `axivow-agent hook` CLI 回退，不等待 Backend 网络。

## 2. 运行方式与表面

CLI、Web、headless、ACP、SDK 与 Desktop 使用同一插件机制，但本 adapter 没有经过实机验证的表面区分信号，因此事件 `surface` 固定 `unknown`，能力 `Surface` 为 `plugin`。不以某个表面代表其余表面。桌面版自带 CLI 与本机 `dsh` 的依赖和激活状态独立；`binary_path` 需要显式指向实际运行的 CLI。

## 3. 原生事件目录

事件名保留上游写法：持久会话事件用 `SessionEvent.type`，拦截点用 Cordis 事件名。

| 原生事件 | 来源 | Trace 角色 | 同步拒绝 |
|---|---|---|---|
| `session/created` | `session/created` | 时间点（v2）/ session start（v1） | 否 |
| `session/disposed` | `session/disposed` | 同一挂载上下文的结束兜底 | 否 |
| `agent/created` | `agent/created` | 当前 run 开始 | 否 |
| `agent/disposed` | `agent/disposed` | 当前 run 结束 | 否 |
| `agent/status` | `agent/status` | 时间线锚点（idle/running，不结束 run） | 否 |
| `turn/start` / `turn/end` | `session/event` | turn 开始 / 结束 | 否 |
| `step/start` / `step/end` | `session/event` | 时间线锚点 | 否 |
| `user/message` | `session/event` | 时间线锚点 | 否 |
| `assistant/message` | `session/event` | 时间线锚点 | 否 |
| `tool/call` | `session/event` | tool 开始 | 否 |
| `tool/result` | `session/event` | tool 结束 | 否 |
| `agent/pre-step` | `agent/pre-step` waterfall | 时间线锚点 | **是**（`reject`） |
| `tools/pre-execute` | `tools/pre-execute` waterfall | 时间线锚点 | **是**（单调 guard） |
| `AxivowToolOutcome` | bundle 在 `tools/result` 生成 | 时间线锚点 | 否 |
| `AxivowCoverageGap` | bundle / adapter 生成的覆盖缺口 | 不进入策略目录 | 否 |

`tools/post-execute` 与 `tools/result` 由 bundle 使用，但**不注册为策略事件**：工具已经执行，阻断结果不能撤销副作用；而同一结局已由持久事件 `tool/result` 精确记录一次，再注册会造成重复计数。因此目录为 17 项（含本地控制结果 `AxivowControlResult`），其中同步控制点 2 项；生命周期事件与 Axivow 自产记录全部只观察，不注册为可阻断控制点。

`AxivowPolicyDecision` 是 Axivow 自己的决策记录事件，不注册为可策略引用的原生事件。`AxivowCoverageGap` 只写覆盖缺口记录，不参与策略匹配。

插件的 `session/event` 只上报 `turn/*`、`step/*`、`user/message`、`assistant/message`、`tool/call`、`tool/result`；`assistant/message` 的 `stream` 在投影时丢弃，它没有安全证据价值且可达数 MB。`agent/pre-step` 与 `tools/pre-execute` 的观测由 Agent 在评估时记录一次，插件不重复入队。

## 4. 桥接信封与决策输出

信封 schema 为 `axivow.deepseek-harness.bridge/v1`：

```json
{
  "schema": "axivow.deepseek-harness.bridge/v1",
  "event_name": "tools/pre-execute",
  "harness_version": "0.2.2-alpha.2",
  "plugin_version": "0.1.0",
  "profile": "web",
  "received_at_ms": 0,
  "event": {},
  "ctx": {
    "session_id": "…",
    "agent_id": "…",
    "cwd": "…",
    "profile": "web",
    "harness_home": "/home/user/.dsh"
  }
}
```

`ctx.session_id` / `ctx.agent_id` 映射为原生会话 / Agent ID，`call_id` / `callId` 映射为原生工具 ID，`seq` / `time` 只作信封证据，不进入字段表。

### 4.1 bridge/v2（插件 0.2.0 起）

v1 保持可读（标 `v1`/legacy，不承诺跨重投去重）；新插件只发 v2：

```json
{
  "schema": "axivow.deepseek-harness.bridge/v2",
  "event_id": "一次生成并随原信封重试的 UUID",
  "event_name": "agent/created",
  "harness_version": "0.2.2-alpha.2",
  "plugin_version": "0.2.0",
  "profile": "web",
  "received_at_ms": 0,
  "event": {"source": "resume"},
  "ctx": {
    "session_id": "原生值",
    "agent_id": "原生值",
    "harness_home": "/home/user/.dsh",
    "profile": "web",
    "runtime_id": "每次插件加载生成的 UUID",
    "run_id": "本次 live Agent 的 UUID",
    "source_seq": 1,
    "native_seq": 12,
    "native_time": 1761912345000,
    "start_observed": true,
    "lifecycle_incomplete": false,
    "ambiguous_live_agents": false
  }
}
```

- `event_id` 在第一次入队前生成；helper、CLI 回退与观察批次重试复用同一份信封，因此业务事件身份不变。v2 的 `observation.EventID` 直接使用它。
- `run_id`：同一 live Agent 的各事件相同。`agent/created` 采用 `session/created` 建立的 pending run；恢复/新注册产生新 run；`agent/status=idle`、`turn/end`、`step/end` 都不更换或结束 run。
- `source_seq` 是插件运行实例内单调序号；`native_seq` / `native_time` 保留上游值。三者都不替代上传层的 gRPC sequence。
- 缺 `session_id` 的事件保持空会话并记覆盖缺口，不归到其他 Session。
- v2 校验：必须有 `event_id`；带 `session_id` 时必须同时有 `run_id` 与正整数 `source_seq`。不满足时整封拒绝并记缺口。
- 工具 ID：`tool/call` 取 `callId`，`tool/result` 取 `message.toolCallId`，拦截点取 `call_id`；`NativeToolID` 与 `Fields.tool_call_id` 必须指向同一次调用。
- 源时间有效时作为观察时间保留；接收重试不改变它。无效或缺失记 `native_time` 覆盖缺口，不用到达时间伪造。
- 策略记录 ID 对 `(event_id, policy_version, action)` 做确定性哈希，重试不产生第二条策略计数。

同步控制点的决策输出：

```json
{"action": "allow"}
{"action": "deny", "reason": "命中策略规则：rule-1", "rule_id": "rule-1"}
```

观察模式返回 `{"action":"allow","rule_id":"…","would_action":"deny"}`；非同步事件不输出决策。

空输出表示**没有决策**，不是 allow：例如 Hook 门控因集成禁用或未安装而跳过。插件把空输出交给 `fail_closed`（开启时拒绝）或 fail-open（放行并记覆盖缺口）。只有显式 `{"action":"allow"}` 才是放行。集成被禁用时，Agent 返回显式 allow 并记录覆盖缺口，避免插件的 `fail_closed` 把“已停用”误当成“无法决策”。

## 5. 阻断语义

- `agent/pre-step`：监听器拒绝返回 `{ kind: 'reject' }`。该事件没有 reason 通道，因此不能向模型展示自定义原因；这也是它只作为次级控制点的原因。
- `tools/pre-execute`：插件先把决策按 `exec.callId`（缺失时退回执行 token）写入进程内映射，再委托 `next()`，最终由 `ctx.tools.guard()` 单调检查。guard 没有 allow 返回值，后续 waterfall 监听器无法把拒绝改回放行。guard 在消费后删除条目；条目按 60 秒 TTL 与 2048 条上限回收。拒绝无法存入映射时（映射已满或调用没有 `callId`/token），`tools/pre-execute` 直接返回 `{kind:'deny'}` 拒绝该次调用并记 `gate_decision_unstored` 缺口：策略拒绝不会因为存储失败而变成放行，也不会影响其它调用。
- 参数不可改写：`PreToolDecision` 明确排除输入改写，参数在策略前已解析、冻结并写入日志。因此 `deepseek-harness` **不声明** `redact`，`DeclareProductNoRedaction` 已登记；策略的 redact 意图只记录为 `would_redact`。
- `tools/post-execute` 首版不接入：工具已经执行，阻断结果不能撤销副作用，结果改写也不是脱敏；它不注册为事件，也不产生额外观测。
- `tools/result` 只用于核对调用结局，本身不产生第二条工具结果记录：当 gate 决策带 `rule_id` 时生成 `AxivowToolOutcome`（`call_id`、`tool_status`、`action`、`would_action`、`rule_id`）；当调用的是 `skill` 工具时也生成一条，只带 `skill_name` 与 `tool_status`，用于把 `attempted` 升级为 `loaded/failed`。该记录不含工具返回正文，工具调用本身仍由 `session/event` 的 `tool/call` / `tool/result` 记录一次。

### 5.1 共同规则入口与评估回执

自 2026-11-03 起，DSH 与其它 adapter 一样通过 `integration/ruleexec` 合并平台策略、内置规则与 always-on 自保护，不再各自调用 `runtime.Decide`。

- canonical 只读视图：`tools/pre-execute → PreToolUse`、`tool/result → PostToolUse`（补 `tool_response`）、`user/message → UserPromptSubmit`（仅 `source_kind` 为空或 `user`）、`session/created → ModsAgentSpawn`（仅 `origin=subagent` 且有 parentSession）。`agent/pre-step` 不映射成用户意图，因为它混有历史工具文本。
- 工具事实先支持有源码证据的 `bash(command)`、`read/write/edit(file_path)` 与 `str_replace_editor`；其余工具显式记录覆盖缺口，不复用不匹配的 Bash 规则。
- 默认 `ruleexec.Options.RulesUnverified=true`：策略与内置规则的 deny/redact 一律降级为 would_block/would_redact。部署在目标 Harness 版本完成两个同步控制点的实机验证后，可通过 `integrations.deepseek_harness.trust_control_points: true` 显式启用真实拒绝；默认仍为 false。
- 评估回执：v2 信封按 `(event_id, 输入摘要)` 持久记录首次决策、命中与覆盖。helper 已执行但响应丢失时，CLI 回退复用回执，不再累计预算/用量/污点；摘要不一致拒绝复用并记缺口，回执损坏记 `replay_unknown`。回执目录有 24h / 4096 条上限。
- 会话状态文件的读改写使用跨进程锁（`rulepack-session.lock`），锁超时记覆盖缺口，不把“未更新”当成已检查。

### 5.3 本地单 Session 取消（S14）

链路：`axivow-agent control` → loopback helper `/v1/control/<product>`（capability 认证、64 条上限、60 秒默认过期、command_id 幂等）→ bundle 每 1.5 秒轮询 → 按 `session_id + run_id` 精确找到 live Agent → `agent.cancel()` → 等 `whenIdle()`（5 秒上限）→ 发布 `AxivowControlResult`（command_id、run_id、status：requested/idle/timeout/not_found/unsupported/error）。

- 旧 run 的命令不会命中恢复后的新 run；共享 Host 不会被终止。
- 轮询失败不影响同步门禁；命令游标先推进再执行，避免异常时重复取消。
- 它不替代 Backend gRPC 控制面；当前只提供本地受控入口，后台 job 与外部 subagent 不在停止保证内。

### 5.2 Backend 能力矩阵

`backend/internal/dlp/product_support.go` 已纳入 `deepseek-harness`。映射为 `tool.before=tools/pre-execute`、`tool.after=tool/result`、`prompt.submit=user/message`、`agent.spawn=session/created`、`turn.usage=assistant/message`；`agent/pre-step` 是同步点但没有 canonical 规则映射。

产品不进入 `productBlockVerificationLevels`，因此任何规则都只显示 `unknown`（未完成实机验证），不能显示 `block`。两端映射由 `api/events/deepseek-harness-capabilities.json` 固定，Agent 与 Backend 各有一条测试读取同一文件。

## 6. 失败模式

| 情况 | 行为 |
|---|---|
| helper 应答 allow / deny | 直接采用 |
| helper 不可达或返回非 2xx | 回退 `axivow-agent hook --config … --agent deepseek-harness --event … --no-helper`（由 CLI 用同一策略重算） |
| helper 与 CLI 都没有给出决策（含空输出） | 视为“无决策”，不是 allow |
| 无决策且 `fail_closed=false`（默认） | 放行，并写 `AxivowCoverageGap`（`helper_and_cli_unavailable`） |
| 无决策且 `fail_closed=true` | 仅在 `agent/pre-step` 与 `tools/pre-execute` 拒绝，并写 `fail_closed_denied` 缺口；其它事件仍放行并记缺口 |
| Observe 模式 | 始终放行 |
| 同步控制点信封超过 512 KiB | **不发送、不评估**，按无决策处理并记 `payload_truncated`；`fail_closed` 时拒绝 |
| 观察事件超过 512 KiB | 只上报身份与 `payload_truncated=true` |
| 观察队列超过 500 条或 32 MiB | 丢弃最旧事件，下一次成功上报时记 `observe_queue_overflow` 与丢弃条数 |
| 回退 CLI 并发超限 | 超出 `max_observe_inflight` 的事件计为丢弃并记缺口 |
| 信封超过 1 MiB / 无法解析 / 未知事件 | adapter 写覆盖缺口，不评估策略 |
| 集成被禁用 | Agent 返回显式 allow 并记覆盖缺口；插件不使用 fail_closed（已启用但未安装不做此处理） |
| 集成已启用但未安装 / 未完成注册 | Hook 门控跳过、无输出：按无决策处理（`fail_closed` 拒绝，fail-open 放行并记缺口） |

策略缓存缺失或损坏时沿用通用规则：降级 Observe；过期策略按 `failure_mode` 处理。进程被直接终止时，队列中尚未 flush 的观察事件会丢失且无法补记缺口；这是进程内插件的固有限制，精确的持久事实以 Harness 自己的 `session/event` 为准。

## 7. 安装与卸载

安装是显式 opt-in（`enabled` 默认 `false`）。

1. 解析 Harness home：`integrations.deepseek_harness.home` → 当前用户的 `DSH_HOME` → `<user home>/.dsh`。
2. 解析 profile：默认 `web`；必须已由 `dsh` 初始化（存在 `<home>/profiles/<profile>/package.json`）。
3. 把内嵌 bundle 写入 Axivow 状态目录下的 profile 专属目录（`package.json`、`index.js`、`session.js`、`cordis.patch.yml`、`bridge.json`）。状态文件与 bundle 目录按 `(Harness home, profile)` 哈希命名，多 profile 同一 home 不会互相覆盖。`session.js` 必须同时出现在 `package.json` 的 `files`、Go `embed` 列表和临时测试包复制清单中，缺一项都会导致实际安装缺模块。
4. 调用 `dsh plugin --profile <profile> add <bundle-dir>`。**Axivow 不直接编辑 profile manifest、lockfile 或 patch 文件**；包管理与 bundle 选择由 Harness 自己的插件管理器完成。
5. 安装后重新读取 profile，确认 `dsh.profile.bundles` 选中 `@axivow/dsh-security`，且 `node_modules` 中的包**同时**有 `package.json`、`bridge.json` 与 `session.js`。做不到就返回失败并保留状态供卸载，不写 `installed`。

安装不先删除旧 bundle 目录：写入失败或 `dsh plugin add` 失败时保留上一版文件与状态，避免把仍被 profile 引用的目录删空。覆盖文件后由 `dsh plugin add` 决定注册结果。

卸载以**状态文件记录**的 home/profile/bundle 目录为准，而不是当前配置：配置在安装后被改过时，按配置卸载会删错 profile 的目录。状态不可读、profile manifest 不可读/非法、或记录目录不在 Axivow 状态目录内时一律拒绝删除并报错。profile 仍引用 bundle 而 CLI 不可用时也保留目录，供重试；绝不留下「已卸载」假象。

Hook 门控只读文件，不执行 CLI：`enabled=false`、状态缺失、`mode != bundle`、profile 无法解析 bundle 时，Hook 子命令退出 0 并记录覆盖缺口，避免过期插件条目阻断 Harness。配置中的 profile 在安装后被改动时，门控退回该 Harness home 下唯一的已注册安装：完成的 `bundle` 记录优先于未完成的 `registering` 记录；同类记录存在多个时拒绝并记缺口，不猜测。事件实例 ID 优先取插件信封里的 `profile` 与 `harness_home`，配置改动不会把运行中进程的事件归到别的实例。

## 8. 能力状态

| 能力 | 状态 |
|---|---|
| `<product>.version` | 低于基线 `unsupported`；等于基线 `supported`；高于基线或无法探测 `unknown` |
| `hook:install` / `hook:plugin` / `hook:surface:plugin` | profile 选中且解析到完整 bundle 且版本等于基线 → `supported`；profile 缺失、未选中、bundle 不完整 → `unsupported`；版本高于基线/无法探测或读取失败 → `unknown` |
| `hook:observe:<event>` | 与安装状态一致 |
| `hook:sync:agent/pre-step`、`hook:sync:tools/pre-execute` | 安装且版本为基线时为 `pending_review`：源码契约已接入，但未在真实 Harness 运行时验证。策略与内置规则因此**只产出 would_block**，不声称已阻断；`fail_closed` 由插件独立生效。版本未知时保持 `unknown` |
| `hook:redact` | `unsupported`：参数在策略前已冻结，只能记录 would_redact |
| `kill:session` | 安装与版本确认后为 `pending_review`：本地受认证控制队列已接入，按 Session+run 精确取消 live Agent；未在真实 Harness 验证，后台 job/外部 subagent 不在保证范围 |

高于基线的版本允许安装与运行（能力保持 `unknown`）。无法探测版本（`dsh --version` 失败或没有版本号）同样允许安装，但能力保持 `unknown` 并在原因中写明未探测到版本。低于基线拒绝安装。

不声明 `hook:redact`、`kill:session`、`hook:observe:subagent`。会话 Kill Switch 首版不支持：终止共享 Host 不等于停止单个会话。

## 9. 资产发现

发现覆盖 CLI 安装、Harness home、profile、profile 选中的 bundle，以及 bundle patch 中 `insert` 的行（`id`、模块名、`inject`、`config` 键名、是否含 `!!js`）。静态解析**不执行** `!!js` 表达式，含动态配置的行标为 `dynamic_config: true`。

CLI 安装只在解析到 `dsh` 时产生资产；未解析到且未显式配置 `binary_path` 时不产生安装资产——产品未安装是正常状态，不是覆盖缺口。`not_found` 只用于声明存在但缺失的来源：显式配置的 `binary_path` 不存在，或 profile 选中的 bundle 在磁盘上缺失。

bundle 名必须是合法的 npm 包名（`name` 或 `@scope/name`），patch 路径必须是不可越出 bundle 目录的相对路径；不满足时报告 `invalid_bundle_name` / 不完整快照，不拼接路径。

上层 surface 按固定根和静态配置发现，profile 资产用 `surface_coverage` 逐项说明结论（`observed` / `not_found` / 具体缺口），不再使用永久的 `unresolved_surfaces`：

| Surface | 来源 | 说明 |
|---|---|---|
| Skill | `<cwd>/.dsh/skills`、`<cwd>/.agents/skills`、`<DSH_HOME>/skills`、`<DSH_AGENTS_HOME 或 ~/.agents>/skills`，以及配置中明确的 custom/bundled 根 | 目录包读 `SKILL.md`，flat 包读根目录 `.md`；只解析 frontmatter 的 name/description 与整文件哈希，保留同名多来源 |
| MCP server | 配置行 `@deepseek-ai/dsh-mcp-client` | 只读 transport/command/url 与 env/header **键名**；不执行命令、不连接 server、不读取值 |
| 指令 | `<DSH_HOME>/AGENTS.md`、`<DSH_AGENTS_HOME>/AGENTS.md`，工作目录及上级的 `AGENTS.md`/`CLAUDE.md` 与 local 变体 | 静态存在只记 `candidate=true, loaded=false`；仅当解析到 CLI、显式配置 `binary_path`，或存在 DSH home / 项目 `.dsh` 目录时才采集——工作区 `CLAUDE.md` 本身不是产品安装证据 |
| 模型端点 | `@deepseek-ai/dsh-llm*` 与 default-model 行的非秘密字段 | 不读凭据文件；无法解析时不计为资产 |

文件缺失是成功的空发现；读取或解析失败才把快照标为 `incomplete`，并且不删除其他根已发现的资产。

### 9.1 运行时目录观察

bundle 在工具/技能服务就绪后以及 `tools/change` / `skills/change` 后发布有界摘要（`axivow.deepseek-harness.inventory/v1`）。插件只读取已挂载的注册表，不执行工具、不加载 Skill 正文、不连接 MCP server，也不发送工具描述或参数 schema；只发送名称、来源标签、定义哈希与字节数。

- 观察分片按 `snapshot_id + scope + generation` 归并；只有全部片到齐且 `complete=true` 才替换上一完整代，半份不删除旧资产，旧 generation 不覆盖新代。
- Handler 在 `AxivowInventoryObservation` 分支落 per-user cache（spool 同目录），**不进入** `runtime.Decide`，也不创建 Session。
- 工具来源未知时资产保持 `mcp_source=unassigned`，不凭 `mcp__` 前缀创建已确认的 server 关系。完整 MCP 来源映射仍依赖上游只读扩展，未包含该扩展的产品继续降级。

## 10. 未验证与不声称

- 未在 Windows、macOS、Linux 专用虚拟机逐表面验证安装、阻断、并发、取消与 helper/CLI 故障。**规则、回执、资产发现与运行时观察目前只有 E0/E1/E2 证据；不得据此声明实机阻断已生效。**
- 参数原地改写、单 Session 取消与 DSH Skill 沙箱仍不支持（方案 S14）。`tools/pre-execute` 参数已冻结，redact 只记录为 would_redact。
- 桌面版自带 CLI、Python SDK 独立数据目录、`sdk-minimal` 与自定义 profile 的自定义工具执行器未验证。
- 自定义工具执行器可以绕过共享管线；插件未加载、被禁用或直接执行进程内代码时，不能保证工具阻断。
- 不声称同步阻断已生效；`pending_review` 是当前唯一诚实的结论。实际执行结果只以 `emitted_deny` 记录，不写 `enforced`。
- 字段形状来自上游类型定义（`SessionEventMap`、`packages/llm/llm/src/message.ts` 与 `ToolExecution`），不是运行时抓包 fixture；实机验证前不得视为已验证。
- `tools/pre-execute` 返回 `{kind:'deny'}` 且不调用 `next()` 的短路语义依据上游 Cordis waterfall 文档（单决策事件允许短路）；该行为同样等待虚拟机确认。
- Windows 上 Go 的 `0600/0700` 只影响只读位，实际 ACL 继承父目录；`bridge.json` 只含路径与预算，不含凭证。
- `agent/created` / `agent/disposed` / `agent/status` / `session/disposed` 的回调签名按上游核对提交实现（Session 事件直接接收 Session，Agent 事件接收 `{agent,…}`）；插件同时容忍裸 Agent 对象与带 `agent` 的信封。实机抓包前不视为已验证。
- 合成夹具（`agent/internal/adapter/deepseekharness/testdata/sessions/`）只覆盖身份、run、生命周期与工具配对；它们不是真实 Harness 抓包，不证明实际插件加载或事件顺序。
- `dsh plugin add` 对本地路径的打包/链接语义未实机确认；`bundle_incomplete` 会在缺少 `bridge.json` 时拒绝报告可用，但真实 CLI 的参数仍需在虚拟机上核对。
- 进程被杀时队列中的观察事件会丢失（见 §6）。

## 11. 验证清单（虚拟机）

1. 多个 home × profile、SDK 独立目录、桌面版安装边界。
2. 安装、重复安装、升级、卸载；卸载后无 Axivow 残留且用户配置不变。
3. Observe 放行、Block 拒绝、监听器顺序变化（guard 不可被覆盖）、并发调用、取消。
4. Native 与 PTC 嵌套调用；确认 MCP 工具经过同一管线且审计不重复计数。
5. 敏感信息过滤、超大载荷、队列溢出、断线续传与最终执行结果。
6. helper 与 CLI 各自失败、两者同时失败、`fail_closed` 开关。
