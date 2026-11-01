# Hermes Hook Adapter 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Axivow Endpoint Agent 通过 Hermes Agent 的 shell hooks 采集会话、工具、Prompt 与子 agent 事件，执行本地 DLP，并在 `pre_tool_call` 上实现已验证的阻断与参数改写，把 Hermes 会话纳入平台 Trace、策略与审计。

**Architecture:** 复用现有 `integration.Adapter`、`integration.HookHandler`、`runtime.Policy/Decide`、DLP、spool、helper IPC 和 `installfile`。新增独立的 `agent/internal/adapter/hermes`，负责 Hermes shell-hook 载荷解析、输出契约、`~/.hermes/config.yaml` 的保留式安装与 consent 检测。通用运行时只做按产品注册的事件目录、字段表与表面判定，不改动 Claude Code/Codex 行为。首期不实现 Hermes Python 插件；模型请求/响应 DLP 仍由 Backend Gateway 承担。

**Tech Stack:** Go 1.26.10、`go.yaml.in/yaml/v3`（Node 级读写，保留注释、顺序和未知字段）、现有 spool/helper；Hermes Agent v0.20.5（Python 3.11–3.13，MIT）。

**Spec:** [Hermes Hooks 官方文档](https://hermes-agent.nousresearch.com/docs/user-guide/features/hooks)、[Hermes Agent 源码](https://github.com/NousResearch/hermes-agent)、[Agent 分发与 Hooks 设计](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)。本计划冻结的契约见 Task 1 产出的 `docs/architecture/hermes-adapter-hooks.md`。

## 调研结论（计划的前提）

以下事实以本机安装的 Hermes Agent v0.20.5（commit `fcbd1076`，2026-08-19 发布）源码与随包官方文档交叉核对；路径相对 Hermes 源码根。

| 事实 | 结论 | 依据 |
| --- | --- | --- |
| 官方来源 | 仓库 `NousResearch/hermes-agent`，MIT；文档站 `hermes-agent.nousresearch.com/docs` | `LICENSE`、`pyproject.toml:17`；公开资料核对 |
| 运行形态 | 本地 Python 进程（≥3.11,<3.14）；CLI/TUI、messaging gateway、ACP、Desktop、Docker；brew/PyPI/AUR 明确 unsupported | `pyproject.toml:15,372-375`；官方 platform-support 文档 |
| hook 表面 | 四类：Gateway hooks（仅 gateway、只观察）、Plugin hooks（进程内 Python）、Shell hooks（`config.yaml`、子进程、可阻断）、Outbound webhooks（只观察） | `website/docs/user-guide/features/hooks.md:19`；`gateway/hooks.py:83-200`；`hermes_cli/plugins.py`；`agent/outbound_webhooks.py` |
| 选择载体 | Shell hooks：跨进程隔离、任意语言、CLI+Gateway 均注册、支持 `pre_tool_call` 阻断/改参与 `pre_llm_call` 观察 | `agent/shell_hooks.py:247-330,533-760`；`hermes_cli/main.py:11890`；`gateway/run.py:12701` |
| 必需文件 | `~/.hermes/config.yaml` 的 `hooks:` 块（Windows 默认 `%LOCALAPPDATA%\hermes\config.yaml`；`HERMES_HOME` 可重定向） | `hermes_constants.py:53-119`；`cli-config.yaml.example:1705-1732` |
| 配置严格性 | 顶层未知键不报错；单条 hook 的未知键忽略；事件名拼错会警告并跳过；`timeout>300` 截断 | `hermes_cli/config.py:2188`；`website/docs/user-guide/features/hooks.md`（Configuration schema） |
| 可阻断事件 | 仅 `pre_tool_call`。`fail_closed` 只在 `pre_tool_call` 生效 | `agent/shell_hooks.py:169-179,508-513,670-739` |
| 阻断契约 | stdout `{"action":"block","message":...}`，兼容 Claude/Cursor 的 `{"decision":"block","reason":...}`；exit 2 且无 JSON 时用 stderr 前 400 字符或默认文案 | `agent/shell_hooks.py:772-824`；官方文档 Exit code 2 段 |
| 改写契约 | `{"action":"modify","args":{...}}`（兼容 `{"decision":"modify","tool_input":{...}}`），返回对象浅合并进工具 args；仅 `pre_tool_call` | `agent/shell_hooks.py:815-823`；`model_tools.py:1373-1425` |
| 上下文注入 | `pre_llm_call` 返回 `{"context":"..."}`，默认上限 1 万字符；不能阻断 | `agent/shell_hooks.py:826-841`；`agent/turn_context.py:1234-1245` |
| 事件目录 | 本机 v0.20.5 `VALID_HOOKS` 共 37 个；本计划首期冻结 11 个与安全目标直接相关的事件 | `hermes_cli/plugins.py:161-388` |
| 工具事件字段 | 顶层 `hook_event_name/tool_name/tool_input/session_id/cwd/extra`；`extra` 携带 `task_id/tool_call_id/turn_id/api_request_id` 等 | `agent/shell_hooks.py:622-640,743-770` |
| 会话/子 agent 字段 | `pre_llm_call`：`user_message/conversation_history/is_first_turn/model/platform/parent_session_id/sender_id`；`post_llm_call`：另加 `assistant_response`；`on_session_end`：`completed/failed/interrupted/turn_exit_reason`；`subagent_start/stop`：`parent_session_id/child_session_id/child_role/child_goal/child_summary`；`pre_verify`：`coding/attempt/final_response/changed_paths` | `agent/turn_context.py:1234-1245`；`agent/turn_finalizer.py:615-633,818-833`；`tools/delegate_tool.py:2053-2068,3448-3465`；`hermes_cli/plugins.py:6283-6331` |
| 关联 ID | `session_id`、`task_id`、`turn_id`（`session:task:uuid8`）、`tool_call_id`、`api_request_id` 均有；**无全局事件序号** | `agent/turn_context.py:554-560`；`agent/conversation_loop.py:2807` |
| 执行顺序 | Python 插件先注册、shell hooks 后注册；同一事件按注册序；首个有效 block 生效 | `website/docs/user-guide/features/hooks.md:1838` |
| 失败语义 | 默认 fail-open：spawn 失败/超时/非 JSON stdout 只告警；`fail_closed: true` 在 `pre_tool_call` 上转为 block；Python 插件在 v0.20.5 回调异常仅告警跳过 | `agent/shell_hooks.py:641-739`；`hermes_cli/plugins.py:5077-5147` |
| 超时 | 默认 60s，上限 300s；超时会杀掉整个进程组/进程树 | `agent/shell_hooks.py:533-621` |
| matcher | 仅 `pre_tool_call`/`post_tool_call`；对 `tool_name` 做 `fullmatch` 正则 | `agent/shell_hooks.py:230-241` |
| consent | 每个 `(event, command)` 首次在 TTY 确认，持久化到 `~/.hermes/shell-hooks-allowlist.json`；非 TTY 需 `--accept-hooks` / `HERMES_ACCEPT_HOOKS=1` / `hooks_auto_accept: true`；脚本内容变化不使 consent 失效 | `agent/shell_hooks.py:848-1003`；官方文档 Consent model |
| 注册时机 | 仅在 CLI 与 gateway 启动时注册；安装后需重启会话/网关 | `hermes_cli/main.py:11890`；`gateway/run.py:12701` |
| 运行表面 | v0.20.5 shell hooks 仅在 CLI 与 gateway 注册；ACP/Desktop 未注册（ACP 仍会触发插件 hook） | `cli.py:1052`；`hermes_cli/main.py:11890`；`gateway/run.py:12701`；公开资料核对 |
| 无 schema 版本 | 无 `PLUGIN_API_VERSION`；行为式增量兼容，新增字段只能作为 kwarg，弃用至少 2 个 minor 版本 | `website/docs/developer-guide/plugins/index.md:106-158` |
| 版本兼容策略 | 无 schema 版本号；行为式增量兼容：新增字段只能作为 kwarg，弃用至少保留 2 个 minor 版本；因此新版只会新增事件/字段，已有事件继续有效 | `website/docs/developer-guide/plugins/index.md:106-158`；`AGENTS.md:798-824` |
| 已有脱敏 | 默认 `security.redact_secrets: true`，但 hook payload 按设计暴露原始 tool args/result 与会话内容；无产品化 DLP | `hermes_cli/config_defaults.py:2425`；`agent/redact.py`；官方 hooks 文档隐私列 |
| 配置含明文密钥 | 本机 `~/.hermes/config.yaml` 的 `custom_providers.*.api_key`、`providers.*.api_key` 为明文；安装器必须只解析并原样保留，绝不记录/上报 | 本机实机观察（v0.20.5） |
| 社区参考 | `GoPlusSecurity/agentguard`：Hermes 插件 + shell hooks，`pre_tool_call` 阻断、其余观察，IPC 失败默认 fail-closed | 公开资料核对（GitHub/MIT） |

**对方案的直接影响：**

1. Axivow 只能把 `pre_tool_call` 当作可阻断控制点；`pre_llm_call` 只能观察，不能阻断用户 Prompt。
2. 只有 `modify` 能在端点改写工具参数；工具结果/模型输出的改写属于 Python 插件，首期不承诺。
3. 安装必须改写用户 `~/.hermes/config.yaml`；该文件可能含明文凭证，必须保留式写入且禁止日志/上报原文。
4. 安装后不会立即生效：需用户完成 consent 并重启 Hermes 会话/网关；能力状态必须表达 `pending_review`/`pending_restart`。
5. Hermes 采用增量兼容（字段只增、事件只加、弃用保留两个 minor），因此 0.20.5 之后的版本按 `supported` 处理，不因未逐版本验证而标 `unknown`；低于 0.20.5 设最低支持版本并标 `unsupported`。

## 设计决策

1. **接入载体选 shell hooks，不选 Python 插件。** shell hook 是独立子进程，崩溃不拖垮 agent，跨语言、CLI+Gateway 都注册，且官方明确支持 `pre_tool_call` 阻断/改参与 exit 2。Python 插件是进程内、v0.20.5 回调异常 fail-open、无超时，不适合作为安全门禁。
2. **首期事件目录只注册 11 个。** `pre_tool_call`、`post_tool_call`、`pre_llm_call`、`post_llm_call`、`on_session_start`、`on_session_end`、`on_session_finalize`、`on_session_reset`、`subagent_start`、`subagent_stop`、`pre_verify`。排除 `pre/post_api_request`、`api_request_error`、`transform_*`、`on_stream_*`、`pre_gateway_dispatch`、审批、kanban 等：它们要么穿透模型原文，要么只在插件内可改写，要么高频且超出端点职责。
3. **唯一同步控制点是 `pre_tool_call`。** 能力表只在该事件声明 `block`/`redact`；其余事件只声明 `observe`。`pre_llm_call` 不注入 context，避免改变用户 Prompt。
4. **默认 fail-open，`fail_closed` 显式开启。** Hermes 自身默认 fail-open；Axivow 配置 `integrations.hermes.fail_closed` 默认 `false`。开启时安装器在 `pre_tool_call` 条目写入 `fail_closed: true`；hook 进程从 `--config` 读取该字段，在内部错误时返回 exit 2，确保 Hermes 真正阻断；未开启时返回 exit 1，不阻断。不新增 CLI 业务参数。
5. **安装只增量管理自有条目。** 以命令字符串中的 `--managed-by axivow` 识别归属；保留用户 hook、`hooks.outbound`、未知键、注释与顺序；写入走 `installfile.Update`（锁、备份、原子替换）；卸载只删除自有条目，不删除整个 `hooks` 块。
6. **绝不代替用户完成 consent。** 不写 `~/.hermes/shell-hooks-allowlist.json`，不写 `hooks_auto_accept`。安装器只读这两个状态并上报 `trusted`/`auto_accept`/`partial`/`untrusted`/`unknown`；未 consent 时能力保持 `pending_review`。
7. **版本策略：向下设下限，向上按增量兼容。** `minSupportedVersion = "0.20.5"`（已验证）。`>= 0.20.5` 的 11 个事件均为 `supported`；上游新增事件不在首期目录内，不订阅，也不影响已有事件。`< 0.20.5` 标 `unsupported`，reason「低于最低支持版本 0.20.5」。读取版本失败同样标 `unsupported`（reason「无法读取 hermes --version」），不引入版本维度的 `unknown`。`hermes --version` 输出形如 `Hermes Agent v0.20.5 (2026.8.19) · ...`，取第一个语义版本号。
8. **拒绝改写不静默放行。** `pre_tool_call` 的 redact 只有在 `tool_input` 是 JSON 对象、且能生成完整脱敏对象时才输出 `modify`；否则输出 `block`，理由写明「无法安全改写」。不允许把「改写失败」记录为已脱敏。
9. **执行状态只表达「已提交」。** spool 记录 `emitted_deny`/`emitted_redact`/`not_applied`，不使用 `enforced`；Hermes 不返回「已生效」确认，平台层不得显示为已确认阻断。
10. **共享运行时改动必须单写者。** `main.go`、`config.go`、`catalog.go`、`dlp.go`、`surface.go`、`commands.go`、`sessionmap.go`、`integration.go` 与 Codex 计划重叠；Codex 计划未合入前，Hermes 的对应 Task 不得并行写同一文件（见「交付顺序与并行边界」）。

## 范围与非目标

**范围内：**

- Hermes adapter 骨架、版本探测、实例 ID、只读发现（Skills、Plugins、Hooks、MCP 名称）。
- 11 个 shell-hook 事件的解析、标准化、DLP、spool 上报。
- `pre_tool_call` 的 block 与 redact（`modify`）。
- `~/.hermes/config.yaml` 的保留式安装/卸载、consent 与完整性检测。
- 逐事件能力上报、版本门槛、`pending_review`/`pending_restart` 状态。
- Kill Switch 按产品匹配进程。
- Backend 的 Hermes 事件目录、会话结束语义、产品显示名。
- 夹具驱动测试与 macOS 实机验收。

**范围外：**

- Hermes Python 插件（`~/.hermes/plugins`）、`plugins.enabled` 安装与进程内 hook。
- `pre/post_api_request`、`api_request_error`、`transform_*`、流式事件、审批、kanban、gateway hooks、outbound webhooks。
- 模型请求/响应 DLP（由 Backend Gateway 承担）。
- Hermes Desktop/TUI/ACP 的 shell-hook 覆盖（v0.20.5 未注册；能力标 `unsupported`，不宣称覆盖）。
- 自动批准 consent、自动写入 allowlist、修改 `hooks_auto_accept`。
- 自动改写用户 `config.yaml` 中 `hooks` 之外的任何键。

## Global Constraints

- Agent 配置只从显式 YAML 读取；禁止 `os.Getenv`/`LookupEnv` 读取 Axivow 配置。`HERMES_HOME` 仅作为第三方产品环境观察（与 `CODEX_HOME` 同策略）。
- 所有可部署默认值（超时、fail-closed、事件开关）必须进入 YAML schema、`configs/agent.yaml`、范围校验与 `agent/CLAUDE.md`；不得在 adapter 内硬编码。
- `~/.hermes/config.yaml` 可能含明文凭证：安装器不得记录、上报、复制或回显其内容；错误信息只允许包含路径、键名和结构错误，不允许包含值。
- 安装器只增量管理含 `--managed-by axivow` 的条目；必须保留用户条目、`hooks.outbound`、未知键、注释与顺序；写入必须加锁、备份（0600）、原子替换；卸载不得删除整个 `hooks` 块。
- 观察不得标成阻断；策略下发、adapter 决策、端点执行结果三者分开记录。
- 事件离开端点前完成凭证脱敏；无法解析的原载荷写入 coverage gap，不原样上报。`conversation_history`、`tool result` 等大字段按 1 MiB 输入上限截断并标记 `truncated`。
- 不读取 Hermes 的 `auth.json`、`.env`、`SOUL.md`、会话 transcript 文件；不采集任何凭证值。
- 代码分析使用 codegraph；Go 代码 `gofmt`；每个 Task 合入前运行 `go test ./agent/...`、`go vet ./agent/...` 和目标构建。
- 涉及 `api/`、`backend/`、数据库迁移的改动遵循 `docs/architecture/development-workflow.md` 的契约先行与单写者规则。
- 所有验证（`go test`、`go vet`、构建、E2E）在测试虚拟机 10.211.55.9 上执行；开发 host 只做代码编辑与派发，不在 host 上运行测试。

## File Structure

| 路径 | 责任 |
| --- | --- |
| `docs/architecture/hermes-adapter-hooks.md` | 冻结的事件目录、payload 字段表、输出契约、consent、版本门槛、surface |
| `agent/internal/adapter/hermes/adapter.go` | Descriptor、`HermesHome`、`ConfigPath`、`HermesInstanceID`、`DetectVersion` |
| `agent/internal/adapter/hermes/event.go` | `HookEvent` 解析、session 身份、normalize 到 `adapter.RuntimeEvent` |
| `agent/internal/adapter/hermes/decision.go` | block/modify 输出契约、redact 降级规则 |
| `agent/internal/adapter/hermes/hook.go` | `HandleHook`：限读、DLP、决策、spool、stdout |
| `agent/internal/adapter/hermes/hooksfile.go` | `config.yaml` 的 Node 级保留式安装/卸载、完整性校验 |
| `agent/internal/adapter/hermes/consent.go` | `shell-hooks-allowlist.json` 与 `hooks_auto_accept` 只读检测 |
| `agent/internal/adapter/hermes/capabilities.go` | 逐事件/版本/consent/restart 能力表 |
| `agent/internal/adapter/hermes/testdata/hooks/` | 11 个事件的 stdin 夹具与期望输出 |
| `agent/internal/adapter/hookcmd/quote.go` | 新增 Hermes 需要的双引号命令行转义（不改变现有 ShellQuote/WindowsQuote） |
| `agent/internal/integration/hermes.go` | `integration.Adapter` + `HookHandler` 装配 |
| `agent/internal/integration/integration.go` | `DefaultAdapters()` 注册 Hermes |
| `agent/internal/discovery/hermes/discover.go` | `~/.hermes` 只读资产发现 |
| `agent/internal/runtime/catalog.go` | `hermesEvents`、同步点、可改写点注册 |
| `agent/internal/runtime/dlp.go` | `KnownFieldNamesFor("hermes")` 字段表 |
| `agent/internal/runtime/surface.go` | `DetectSurfaceFor("hermes")` |
| `agent/internal/runtime/sessionmap.go`、`agent/internal/app/commands.go` | Kill Switch 按产品匹配 |
| `agent/internal/config/config.go`、`configs/agent.yaml`、`agent/CLAUDE.md` | `integrations.hermes` 配置与约束 |
| `agent/cmd/axivow-agent/main.go` | `--fail-closed`、`--managed-by`、错误退出码 |
| `backend/internal/runtime/dlp/policy.go` | Hermes 事件目录 |
| `backend/internal/storage/postgres/runtime.go` | 按产品判断会话结束 |
| `backend/internal/transport/agentgrpc/assets.go` | Hermes 产品显示名 |
| `api/proto/axivow/agent/v1/agent.proto` | `surface` 注释补充 `gateway`（字符串值，非枚举变更） |
| `test/integration/hermes_hook_test.go` | 夹具链路、安装往返、hermes CLI 验证 |

---

## Task 1: 冻结 Hermes Shell Hook 契约与测试夹具

**Files:**
- Create: `docs/architecture/hermes-adapter-hooks.md`
- Create: `agent/internal/adapter/hermes/testdata/hooks/{pre_tool_call,post_tool_call,pre_llm_call,post_llm_call,on_session_start,on_session_end,on_session_finalize,on_session_reset,subagent_start,subagent_stop,pre_verify}.json`
- Create: `agent/internal/adapter/hermes/testdata/hooks/README.md`
- Modify: `docs/architecture/agent-distribution-and-hooks.md`（多产品接入段补 Hermes）

**Interfaces:**
- Produces: 11 个事件的 stdin 夹具与期望输出；后续 Task 直接引用。

- [ ] **Step 1: 写契约文档**，固定以下内容：首期 11 个事件及触发时机、stdin 顶层/`extra` 字段表、block/modify/context 输出契约、exit 2 语义、超时与 `fail_closed`、consent 模型、版本门槛、surface 判定、明确不支持项。
- [ ] **Step 2: 写字段表**：逐字段标注 required/optional、来源（顶层或 `extra`）、是否进入 `KnownFieldNamesFor`、是否截断。明确 `conversation_history`、`result`、`final_response` 只进入 DLP 与 spool 的受控字段，不写入日志。
- [ ] **Step 3: 生成 11 个夹具**，全部使用合成值（不出现真实命令、路径中的用户名或凭证）。`pre_tool_call` 夹具示例：

```json
{
  "hook_event_name": "pre_tool_call",
  "tool_name": "terminal",
  "tool_input": {"command": "rm -rf /"},
  "session_id": "sess_fixture_001",
  "cwd": "/home/fixture/project",
  "extra": {
    "task_id": "task_fixture_001",
    "tool_call_id": "call_fixture_001",
    "turn_id": "sess_fixture_001:task_fixture_001:tur_00000001",
    "api_request_id": "sess_fixture_001:task_fixture_001:tur_00000001:api:1",
    "middleware_trace": []
  }
}
```

- [ ] **Step 4: 写 `README.md`**，为每个夹具给出期望输出：
  - `pre_tool_call` + deny → `{"action":"block","message":"..."}`
  - `pre_tool_call` + redact（对象参数）→ `{"action":"modify","args":{...}}`
  - `pre_tool_call` + redact（非对象参数）→ block
  - 其余事件 → 空输出
- [ ] **Step 5: 更新总设计文档**：`docs/architecture/agent-distribution-and-hooks.md` 的多产品段把 Hermes 从「后续适配」改为「shell-hooks 首期接入」，并指向新契约文档。
- [ ] **Step 6: 评审**：逐项对照 v0.20.5 源码与随包 `website/docs/user-guide/features/hooks.md`；把「已核实」与「仍需实机确认」分列。上游新增事件不写入首期目录，并在契约文档写明增量兼容策略：已有 11 个事件持续有效，新增事件不订阅、不改变语义。

**验证：** `for f in agent/internal/adapter/hermes/testdata/hooks/*.json; do python3 -m json.tool "$f" >/dev/null || exit 1; done`；文档链接可达。

---

## Task 2: Hermes adapter 骨架与只读发现

**Files:**
- Create: `agent/internal/adapter/hermes/adapter.go`
- Create: `agent/internal/adapter/hermes/adapter_test.go`
- Create: `agent/internal/discovery/hermes/discover.go`
- Create: `agent/internal/discovery/hermes/discover_test.go`
- Create: `agent/internal/integration/hermes.go`
- Modify: `agent/internal/integration/integration.go:145-154`
- Modify: `agent/internal/integration/integration_test.go`
- Modify: `agent/internal/app/probe.go`（`probeRoots` 增加 Hermes 配置目录）
- Modify: `agent/CLAUDE.md`（适配器清单加入 Hermes）

**Interfaces:**
- Produces:
  - `func New() *Adapter`
  - `func HermesHome(home string) string`：当前用户家目录时优先 `HERMES_HOME`；否则 `~/.hermes`；Windows 默认 `%LOCALAPPDATA%\hermes`
  - `func ConfigPath(home string) string`
  - `func HermesInstanceID(home string) string`：`"hermes-" + sha256(home|hermes)[:8]`
  - `func DetectVersion(home string) (version, reason string)`：解析 `hermes --version` 的首个语义版本
  - `type Options struct { Home string; Workspaces []string }`；`func Discover(ctx context.Context, opts Options) inventory.Snapshot`
  - `integration.NewHermes() *Hermes`；实现 `Descriptor/InstanceID/Capabilities/Discover/Paths/Install/Uninstall`
- 初始 `Descriptor`：`ID:"hermes"`、`DisplayName:"Hermes"`、`Lifecycle: adapter.LifecyclePreview`、`Version:"0.1.0"`。
- `Paths`：`SettingsPath=hermes.ConfigPath(home)`、`ProductStatePath=<axivowStateDir>/hermes-integration.json`。
- 本 Task 的 `Install` 只写 Axivow 自有状态标记；Task 6 改为安装 hooks。

- [ ] **Step 1: 写失败测试**：`TestHermesDescriptor`、`TestHermesInstanceIDStable`、`TestHermesHomeHonorsEnvForCurrentUser`（用 `t.Setenv("HERMES_HOME", tmp)`）、`TestDefaultAdaptersIncludesHermes`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/hermes/ ./agent/internal/integration/ -run 'TestHermes|TestDefaultAdapters' -v`。
- [ ] **Step 3: 实现 adapter.go**：版本探测超时 3s、输出截断 64 字符；找不到二进制返回 `("", reason)`，不猜测。二进制解析顺序同 Codex：`PATH` → `~/.local/bin/hermes` → `/opt/homebrew/bin/hermes` → `/usr/local/bin/hermes` → `/usr/bin/hermes`。
- [ ] **Step 4: 写发现测试**：在临时 home 下创建 `skills/<name>/SKILL.md`、`optional-skills/<name>/SKILL.md`、`plugins/<name>/plugin.yaml`、`hooks/<name>/HOOK.yaml`、`cron/`，断言资产类型、名称、来源路径与产品字段；断言 `auth.json`、`.env`、`config.yaml` 的 `api_key` 值不出现在 `Snapshot` 的任何字符串中。
- [ ] **Step 5: 实现 discovery**：只读目录与清单文件；`config.yaml` 仅通过 `yaml.Node` 读取 `mcp_servers.mcpServers` 下的服务器键名，不读取值；不做网络请求。
- [ ] **Step 6: 实现 integration/hermes.go 并注册**：`DefaultAdapters()` 增加 `_ = r.Register(NewHermes())`。
- [ ] **Step 7: 更新 `probeRoots`** 与 `agent/CLAUDE.md`。
- [ ] **Step 8: 运行**：`go test ./agent/internal/adapter/hermes/ ./agent/internal/discovery/hermes/ ./agent/internal/integration/ -v`。

**提交：** `git commit -m "feat(agent): add Hermes adapter scaffold and discovery"`

---

## Task 3: 通用运行时注册 Hermes 事件目录、字段与表面

**Files:**
- Modify: `agent/internal/runtime/catalog.go`
- Modify: `agent/internal/runtime/dlp.go`
- Modify: `agent/internal/runtime/surface.go`
- Test: `agent/internal/runtime/catalog_test.go`、`dlp_test.go`、`surface_test.go`

**Interfaces:**
- Produces:
  - `hermesEvents = []string{"pre_tool_call","post_tool_call","pre_llm_call","post_llm_call","on_session_start","on_session_end","on_session_finalize","on_session_reset","subagent_start","subagent_stop","pre_verify"}`
  - `hermesSynchronousEvents = []string{"pre_tool_call"}`
  - `init()` 中 `RegisterProductEvents("hermes", hermesEvents, hermesSynchronousEvents)`、`RegisterProductRedactable("hermes", "pre_tool_call")`
  - `KnownFieldNamesFor("hermes")` 返回 Hermes 字段表
  - `DetectSurfaceFor("hermes")`：终端环境返回 `cli`；`TERM_PROGRAM=vscode` 或无法判断返回 `unknown`；不猜测 Desktop/ACP
- Hermes 字段表（`hermesKnownFieldNames`）：`prompt`、`response`、`tool_name`、`tool_input`、`tool_result`、`command`、`task_id`、`turn_id`、`tool_call_id`、`api_request_id`、`model`、`platform`、`sender_id`、`parent_session_id`、`child_session_id`、`child_role`、`child_goal`、`child_summary`、`child_status`、`duration_ms`、`status`、`error_type`、`error_message`、`completed`、`failed`、`interrupted`、`turn_exit_reason`、`coding`、`attempt`、`final_response`、`changed_paths`、`cwd`。

- [ ] **Step 1: 写失败测试**：`TestHermesCatalogRegistersShellHookEvents`（11 个事件可见，`pre_api_request`/`transform_tool_result` 不可见）、`TestHermesOnlyPreToolCallSynchronous`、`TestHermesOnlyPreToolCallRedactable`、`TestHermesKnownFieldNames`、`TestHermesPolicyRejectsUnknownEvent`、`TestHermesSurfaceUnknownWithoutEvidence`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/runtime/ -run 'TestHermes' -v`。
- [ ] **Step 3: 实现目录与注册**，保持 Claude/Codex 目录逐项不变。
- [ ] **Step 4: 实现字段表与表面判定**；HTTP 代理环境变量不得参与 Hermes 表面判断。
- [ ] **Step 5: 回归**：`go test ./agent/internal/runtime/ ./agent/internal/adapter/claudecode/ ./agent/internal/adapter/codex/ -v`。

**提交：** `git commit -m "feat(agent): register Hermes runtime event catalog"`

---

## Task 4: HookEvent 解析、normalize 与输出契约

**Files:**
- Create: `agent/internal/adapter/hermes/event.go`
- Create: `agent/internal/adapter/hermes/decision.go`
- Modify: `docs/architecture/hermes-adapter-hooks.md`（注明更高版本可能新增顶层字段；0.22.5 的 `profile` 与未知顶层字段保留规则）
- Test: `agent/internal/adapter/hermes/event_test.go`、`decision_test.go`

**Interfaces:**
- Produces:

```go
type HookEvent struct {
	HookEventName string          `json:"hook_event_name"`
	ToolName      string          `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
	SessionID     string          `json:"session_id"`
	Cwd           string          `json:"cwd"`
	Extra         map[string]any  `json:"extra"`
}

func parseHookEvent(raw []byte) (HookEvent, error)
func normalize(e HookEvent, instanceID string) adapter.RuntimeEvent
func sessionIdentity(e HookEvent) (sessionID, source string)
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision, scrubbedArgs map[string]any) error
```

- `adapter.RuntimeEvent` 字段映射（`Fields` 键固定为 Task 1 字段表）：
  - 顶层：`tool_name`、`tool_input`、`cwd`
  - `extra`：`task_id`、`turn_id`、`tool_call_id`、`api_request_id`、`middleware_trace`（仅保留长度）、`result`、`duration_ms`、`status`、`error_type`、`error_message`、`user_message`→`prompt`、`assistant_response`→`response`、`conversation_history`、`is_first_turn`、`model`、`platform`、`sender_id`、`parent_session_id`、`child_session_id`、`child_role`、`child_goal`、`child_summary`、`child_status`、`completed`、`failed`、`interrupted`、`turn_exit_reason`、`coding`、`attempt`、`final_response`、`changed_paths`
  - `NativeSessionID = session_id`；`SessionSource = "payload.session_id"`；缺失时退回 `extra.parent_session_id` 并标 `"payload.extra.parent_session_id"`；再缺失生成 `hermes-<instanceID>-<unixnano>` 并标 `"synthetic"`
  - `NativeToolID = extra.tool_call_id`；`NativeAgentID = extra.child_session_id`（仅 `subagent_*`）
  - `Surface`：`extra.platform` 为 `gateway`/`telegram`/`discord`/`slack`/`signal` 等 messaging 平台时 `gateway`；否则使用 `runtime.DetectSurfaceFor("hermes")`
- 输出类型：

```go
type blockOutput struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

type modifyOutput struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args"`
}
```

- **决策映射（必须逐条实现）：**

| 事件 | 策略结果 | 输出 |
| --- | --- | --- |
| `pre_tool_call` | allow / 无规则 | 空输出 |
| `pre_tool_call` | deny | `{"action":"block","message":"<reason>"}` |
| `pre_tool_call` | redact，`tool_input` 是 JSON 对象，且脱敏后仍是对象 | `{"action":"modify","args":<完整脱敏对象>}` |
| `pre_tool_call` | redact，`tool_input` 非对象或脱敏失败 | `{"action":"block","message":"Axivow: 无法安全改写工具参数"}` |
| `pre_verify` | 任意 | 空输出（Axivow 不要求继续） |
| 其余事件 | 任意 | 空输出 |

- [ ] **Step 1: 写失败测试**：用 Task 1 夹具逐事件覆盖 normalize；`TestParsePreservesUnknownExtra`（未知 `extra` 键保留在 `Raw`）；`TestParsePreservesUnknownTopLevel`（0.22.5 的 `profile` 与未知顶层键不丢失）；`TestSessionIdentityFallback`；`TestNativeIDs`；`TestDecisionDeny`；`TestDecisionModifyUsesScrubbedArgs`（构造含测试密钥的 args，断言输出不含密钥且含 `_axivow_dlp`）；`TestDecisionRedactNonObjectDenies`；`TestObserveEmitsNothing`。
- [ ] **Step 2: 运行确认失败**：`go test ./agent/internal/adapter/hermes/ -run 'TestParse|TestSession|TestNative|TestDecision|TestObserve' -v`。
- [ ] **Step 3: 实现 event.go**：`tool_input` 只接受 JSON 对象；非对象按原始 `json.RawMessage` 保留到 `Raw`，normalize 时 `Fields["tool_input"]` 置为原始值并标 coverage `unsupported`。
- [ ] **Step 4: 实现 decision.go**：`modify` 必须返回完整对象；不得只返回增量；`block` 的 message 不能为空（空 reason 使用固定文案）。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/hermes/ -v`。

**提交：** `git commit -m "feat(agent): parse Hermes shell hook events and decisions"`

---

## Task 5: HandleHook、spool 记录与 fail-closed 退出码

**Files:**
- Create: `agent/internal/adapter/hermes/hook.go`
- Create: `agent/internal/adapter/hermes/eventlog.go`
- Modify: `agent/internal/integration/hermes.go`（实现 `HandleHook`）
- Modify: `agent/internal/config/config.go`（引入最小 `IntegrationsConfig.Hermes{Enabled, HookTimeoutSeconds, FailClosed}`；默认值与范围校验归 Task 6）
- Modify: `agent/cmd/axivow-agent/main.go:69-128`（新增 `--managed-by` 校验；fail-closed 只从 YAML 读取，不新增 CLI 业务参数）
- Modify: `agent/internal/app/events.go`（确认 native 字段映射）
- Test: `agent/internal/adapter/hermes/hook_test.go`、`eventlog_test.go`

**Interfaces:**
- Produces:
  - `func HandleHook(stdin io.Reader, stdout io.Writer, policy runtime.Policy, spoolPath, instanceID string) error`
  - `func recordHookEvents(spoolPath, instanceID string, e HookEvent, ev adapter.RuntimeEvent, d runtime.Decision, coverage []runtime.FieldCoverage) error`
  - `type FailClosedError struct { Reason string }`：main 识别后返回 exit 2
- 事件记录：`AgentProduct="hermes"`、`NativeEventName=hook_event_name`、`NativeSessionID`、`NativeToolID`、`NativeAgentID`、`Fields`（已脱敏）、`Raw`（已脱敏/截断）、`Coverage`、`ObservedAt`；策略决定记录 `action` 使用 `denied`/`redacted`/`would_block`/`detected`，`execution_status` 使用 `emitted_deny`/`emitted_redact`/`not_applied`。

- [ ] **Step 1: 写失败测试**：`TestHandleHookBlocksTerminal`、`TestHandleHookRedactsArgs`、`TestHandleHookObservesPostToolCall`、`TestHandleHookParseFailureRecordsGap`、`TestHandleHookOversizeTruncates`（超过 1 MiB 的 `conversation_history` 截断并标 `truncated`）、`TestHandleHookNoRawSecrets`、`TestHandleHookFailClosedError`（开启 fail-closed 时返回 `FailClosedError`）。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现 HandleHook**：限读 1 MiB → 解析（失败写 coverage gap 并返回错误）→ normalize → `runtime.ScrubFieldsWith` → `runtime.Decide` → redact 时基于**脱敏后的** `Fields["tool_input"]` 生成 args → 写 spool → 写 stdout。顺序参考 `agent/internal/adapter/claudecode/hook.go:82-120`。
- [ ] **Step 4: 实现 main.go 退出码**：
  - 新增 `--managed-by`（只接受 `axivow`）；不新增 `--fail-closed` 等业务参数。
  - 加载 `--config` 后读取 `integrations.hermes.fail_closed`；只有该字段为 true 且 agent 为 `hermes` 时，`FailClosedError` 返回 exit 2 并把简短 reason 写到 stderr；其他错误保持 exit 1（Hermes 中 exit 1 不阻断）。
  - 输入超限时继续 drain stdin（`io.Copy(io.Discard, os.Stdin)`）再退出，避免 Hermes 写入端 BrokenPipe。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/hermes/ ./agent/internal/app/ -v`。

**提交：** `git commit -m "feat(agent): handle Hermes hooks with spool and fail-closed"`

---

## Task 6: `config.yaml` 安装/卸载、consent 与完整性

**Files:**
- Create: `agent/internal/adapter/hermes/hooksfile.go`
- Create: `agent/internal/adapter/hermes/consent.go`
- Create: `agent/internal/adapter/hookcmd/commandline.go`（双引号命令行转义）
- Modify: `agent/internal/config/config.go`（扩展 Task 5 引入的 `IntegrationsConfig.Hermes`：默认值与范围校验）
- Modify: `configs/agent.yaml`
- Modify: `agent/CLAUDE.md`
- Modify: `agent/internal/integration/hermes.go`（`Install`/`Uninstall`/`Paths`）
- Modify: `agent/cmd/axivow-agent/main.go:162,314`（安装调用点传入 `Integrations.Hermes`）
- Test: `hooksfile_test.go`、`consent_test.go`、`hookcmd/commandline_test.go`、`config_test.go`

**Interfaces:**
- Produces:
  - `type HookOptions struct { TimeoutSeconds int; FailClosed bool }`
  - `func InstallHooks(configPath, exePath, axivowConfigPath string, opts HookOptions) error`
  - `func UninstallHooks(configPath string) error`
  - `func VerifyHooks(configPath, commandsHash string) (state string, err error)`：`ok|missing|modified|foreign`
  - `func ManagedCommand(event, exePath, axivowConfigPath string, failClosed bool) string`
  - `type ConsentStatus string`；`func ReadConsent(home string) ConsentStatus`：`trusted|auto_accept|partial|untrusted|unknown`
  - `hookcmd.CommandLineQuote(s string, windows bool) string`：POSIX 下按 `shlex` 双引号规则，Windows 下只包裹双引号并转义内部 `"`，不转义反斜杠路径
- 配置：

```yaml
integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 10   # 1–120；写入 config.yaml 的 timeout
    fail_closed: false         # true 时给 pre_tool_call 条目写 fail_closed: true；hook 从 --config 读取
```

- 安装条目示例（每个事件一条；`pre_tool_call` 额外带 `fail_closed`）：

```yaml
hooks:
  pre_tool_call:
    - command: "\"/usr/local/bin/axivow-agent\" hook --config \"/etc/axivow/agent.yaml\" --agent hermes --event pre_tool_call --managed-by axivow"
      timeout: 10
  post_tool_call:
    - command: "\"/usr/local/bin/axivow-agent\" hook --config \"/etc/axivow/agent.yaml\" --agent hermes --event post_tool_call --managed-by axivow"
      timeout: 10
```

**YAML 保留式编辑规则（必须逐条实现）：**

1. 用 `yaml.Node` 解析根文档；根不是 mapping → 返回错误，不写入。
2. `hooks` 不存在 → 在根 mapping 末尾创建；存在但不是 mapping → `ErrHooksConflict`，不写入。
3. 事件键不存在 → 创建 sequence；存在但不是 sequence → `ErrHooksConflict`。
4. 归属条目以 `command` 字符串包含 `--managed-by axivow` 识别；同事件重复安装时原地替换，不追加重复项。
5. `hooks.outbound`、其他事件键、未知键、注释、顺序必须原样保留。
6. 编码使用 2 空格缩进；写入后重新解析并校验：`hooks` 之外的顶层结构深比较等于原值，`hooks` 内非自有条目深比较等于原值。
7. 通过 `installfile.Update` 加锁、备份（0600）、临时文件 + rename；失败不替换原文件。
8. 错误信息只含路径、键名、结构错误，不含任何值；不得把 `config.yaml` 原文写入日志。

- [ ] **Step 1: 写失败测试**：
  - `TestInstallPreservesUserHooksAndOutbound`：夹具含用户 `pre_tool_call`、`hooks.outbound`、未知顶层键、注释；安装后语义不变。
  - `TestInstallPreservesSecretValues`：夹具含 `custom_providers.*.api_key: sk-fixture`；安装后该值逐字节保留，测试输出不含 `sk-fixture`。
  - `TestInstallIdempotent`、`TestUpgradeReplacesManagedCommand`、`TestUninstallRemovesOnlyManaged`、`TestUninstallDropsEmptyEventKey`、`TestHooksConflictRejected`、`TestCorruptYAMLNotOverwritten`、`TestBackupMode0600`、`TestConsentStates`、`TestConsentNeverWrites`、`TestCommandLineQuote`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现 hookcmd.CommandLineQuote**：POSIX 分支按 `shlex` 双引号规则转义 `\`、`"`、`$`、反引号；Windows 分支只包裹双引号并转义内部 `"`，保留反斜杠路径；不改变现有 `ShellQuote`/`WindowsQuote` 行为。
- [ ] **Step 4: 实现 hooksfile.go**（Node 级编辑、冲突检测、完整性、卸载）。
- [ ] **Step 5: 实现 consent.go**：只读 `~/.hermes/shell-hooks-allowlist.json` 的 `approvals` 数组（精确匹配 `event` + `command`）与 `config.yaml` 顶层 `hooks_auto_accept`；任何写入路径都不得存在。
- [ ] **Step 6: 实现配置与装配**：扩展 Task 5 引入的 `IntegrationsConfig.Hermes`，补默认值与范围校验（超时 1–120；`enabled=false` 跳过安装）；`configs/agent.yaml` 样例；`agent/CLAUDE.md` 记录约束。
- [ ] **Step 7: 运行**：`go test ./agent/internal/adapter/... ./agent/internal/config/... -v`。

**提交：** `git commit -m "feat(agent): install Hermes shell hooks with consent detection"`

---

## Task 7: 能力上报、版本门槛与状态闭环

**Files:**
- Create: `agent/internal/adapter/hermes/capabilities.go`
- Create: `agent/internal/adapter/hermes/state.go`
- Test: `capabilities_test.go`、`state_test.go`
- Modify: `agent/internal/adapter/hermes/adapter.go`（移除内联能力）

**Interfaces:**
- Produces:
  - `func Capabilities(home string) []adapter.Capability`
  - `const minSupportedVersion = "0.20.5"`（已验证的最低支持版本）
  - 状态文件 `hermes-integration.json` 字段：`installed_at`、`last_hook_event_at`、`hermes_version`、`commands_hash`、`integrity`、`consent`
- 能力条目：
  - `hook:runtime`：`unsupported`（未安装/版本未知/`enabled=false`）/ `pending_review`（已安装但 consent 未完成）/ `pending_restart`（consent 完成但未收到事件）/ `supported`（已收到首个事件）。
  - `hook:install`：版本 `>= 0.20.5` `supported`（不设上限，新版新增事件不订阅但已有事件继续有效）；版本 `< 0.20.5` `unsupported`，reason「低于最低支持版本 0.20.5」；读取失败 `unsupported`，reason「无法读取 hermes --version」。
  - `hook:consent`：`trusted|auto_accept|partial|untrusted|unknown`。
  - `hook:integrity`：`ok|missing|modified|foreign`。
  - `hook:sync:pre_tool_call`：actions `observe`、`block`、`redact`。
  - `hook:observe:<event>`：11 个事件各一条，actions `observe`。
  - `hook:surface:cli`：`supported`；`hook:surface:gateway`：`supported`（v0.20.5 网关启动注册）；`hook:surface:desktop`、`hook:surface:acp`：`unsupported`，reason「v0.20.5 的 shell hooks 未在这些表面注册」。
- HandleHook 成功写入 spool 后刷新 `last_hook_event_at`；安装写入 `installed_at`、`commands_hash`、`integrity`。

- [ ] **Step 1: 写失败测试**：用假 `hermes --version` 输出覆盖 `0.20.4`（`unsupported`）、`0.20.5`（`supported`）、`0.21.0` 与 `0.30.0`（均 `supported`，不得出现版本维度的 `unknown`）、无法探测（`unsupported` + 明确 reason）；断言 consent/integrity 四态映射；断言首个事件前后 `hook:runtime` 从 `pending_restart` 变 `supported`；断言 Desktop/ACP 为 `unsupported`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现版本解析与能力表**（复用 `versionPattern`；取第一个语义版本，避免把日期误当版本）。
- [ ] **Step 4: 实现状态读写**：`0600`，原子写；损坏状态文件按 `unknown` 处理，不阻断 hook 运行。
- [ ] **Step 5: 运行**：`go test ./agent/internal/adapter/hermes/ -v`。

**提交：** `git commit -m "feat(agent): report Hermes hook capabilities and consent state"`

---

## Task 8: Kill Switch 按产品匹配进程

**Files:**
- Modify: `agent/internal/runtime/sessionmap.go`（`SessionPID` 增加 `Product`）
- Modify: `agent/internal/app/commands.go`（`ProcessMatcherFor`）
- Modify: `agent/internal/adapter/claudecode/hook.go:120`、`agent/internal/adapter/codex/event.go`（补产品参数）
- Modify: `agent/internal/adapter/hermes/eventlog.go`（`os.Getppid()` + `"hermes"`）
- Test: `agent/internal/app/commands_test.go`、`agent/internal/runtime/sessionmap_test.go`

**Interfaces:**
- Produces:
  - `type SessionPID struct { SessionID, Product string; PID int; ObservedAt time.Time }`
  - `func RecordSessionPID(spoolPath, sessionID, product string, pid int) error`；历史记录无 `Product` 时按 `claude-code` 兼容。
  - `func ProcessMatcherFor(product string) func(platform.Process) bool`：`hermes` 匹配 basename 小写包含 `hermes`。
- 会话级 kill 只用记录中的 PID + 产品校验；端点级 kill 使用已注册产品列表。

- [ ] **Step 1: 写失败测试**：Hermes 会话记录 PID 后可终止；非 Hermes 进程不误杀；未知产品返回明确错误；端点级 kill 覆盖 Claude/Codex/Hermes。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现并回归**：`go test ./agent/internal/app/ ./agent/internal/runtime/ -v`。

**提交：** `git commit -m "feat(agent): make kill switch aware of Hermes processes"`

---

## Task 9: Backend 会话结束、事件目录与产品显示名（需契约评审）

> **前置：** 本 Task 修改 `backend/` 与 `api/` 注释，须先按 `docs/architecture/development-workflow.md` 完成接口评审并由契约负责人单写。`api/events/v1/runtime-event.schema.json` 已允许产品扩展字段，本 Task 不修改共享 schema；`surface` 是自由字符串，新增 `gateway` 值只需更新注释与文档。

**Files:**
- Modify: `backend/internal/runtime/dlp/policy.go:22-38,91-93,142-155`
- Modify: `backend/internal/storage/postgres/runtime.go:104,181`
- Modify: `backend/internal/transport/agentgrpc/assets.go:225-234`
- Modify: `api/proto/axivow/agent/v1/agent.proto:77-78,229-230`（注释：`surface: cli | desktop | vs-code | gateway | os-probe`）
- Create: `backend/internal/storage/postgres/runtime_session_end_test.go`
- Test: `backend/internal/runtime/dlp/policy_test.go`、`backend/internal/transport/agentgrpc/assets_test.go`

**Interfaces:**
- Produces:
  - `func IsSessionEndEvent(product, nativeEvent string) bool`：`claude-code`/`codex` → `SessionEnd`；`hermes` → `on_session_end`、`on_session_finalize`。
  - Backend DLP 事件目录增加 11 个 Hermes 事件（与 Agent 侧目录一致）；未知事件仍按现有规则拒绝。
  - `productDisplayName("hermes")` → `"Hermes"`。
- 可选（不阻塞本计划）：把 `product_version`、`adapter_version`、`native_schema_version`、`field_coverage` 落库（proto 已有，storage 目前丢弃）。

- [ ] **Step 1: 写失败测试**：Hermes 的 `on_session_end`/`on_session_finalize` 关闭会话；Claude/Codex 行为不变；Hermes 策略事件可被接受、未知事件被拒；资产显示名为 `Hermes`。
- [ ] **Step 2: 运行确认失败**。
- [ ] **Step 3: 实现**并回归：`go test ./backend/... && go vet ./backend/...`。
- [ ] **Step 4: 文档**：更新 `docs/architecture/agent-distribution-and-hooks.md` 的多产品表与 `docs/architecture/phase-1-implementation-details.md:63` 的范围说明。

**提交：** `git commit -m "feat(backend): support Hermes runtime events and sessions"`

---

## Task 10: 端到端验证与验收

**Files:**
- Create: `agent/internal/adapter/hermes/e2e_test.go`（`package hermes_test`；Go internal 规则禁止 `test/integration/` 导入 adapter，仓库已有 c6633ba 先例）
- Modify: `docs/architecture/hermes-adapter-hooks.md`（验收记录）

- [ ] **Step 1: 夹具链路测试**：读取 `testdata/hooks/pre_tool_call.json` → `HandleHook` → 断言 block JSON 与 spool 记录含 `agent_product="hermes"`、`native_event_name="pre_tool_call"`、`native_tool_id`、无测试密钥。
- [ ] **Step 2: 安装往返测试**：在 `t.TempDir()` 生成带用户 hook、`hooks.outbound`、未知键和伪密钥的 `config.yaml` → `InstallHooks` → 校验语义、权限与状态文件 → `UninstallHooks` → 校验用户内容原样保留。
- [ ] **Step 3: Hermes CLI 验证**：若 `exec.LookPath("hermes")` 成功，在临时 `HERMES_HOME`（仅测试进程环境，不是 Axivow 配置）写入安装后的 `config.yaml`，运行：

```bash
HERMES_HOME=<tmp> hermes hooks test pre_tool_call --for-tool terminal --payload-file agent/internal/adapter/hermes/testdata/hooks/pre_tool_call.json
```

断言输出的 `parsed` 行是 block 形状；再对 `post_tool_call` 断言无决策输出。若本机无 `hermes`，测试 `t.Skip` 并记录原因。
- [ ] **Step 4: 实机验收（macOS，Hermes v0.20.5）**：
  1. 安装 Agent 并执行 `install --agent hermes`，确认 `config.yaml` 只新增自有条目。
  2. 交互式运行 Hermes，在 TTY 完成一次 consent；确认 `hermes hooks list` 显示 Axivow 条目。
  3. 运行一次 `terminal` 与一次 `write_file`，确认 Backend Trace 可见事件、session/turn/tool 关联正确。
  4. 创建 `pre_tool_call` deny 策略，确认危险命令被阻断且模型收到 message。
  5. 创建 redact 策略，确认参数被改写且 spool 中无原始凭证。
  6. 删除 allowlist 中 Axivow 条目后重启，确认能力回到 `pending_review` 且零事件。
  7. 开启 `fail_closed` 后移走 Agent 二进制，确认 `pre_tool_call` 被阻断并记录原因；关闭后确认只告警不阻断。
  8. 卸载后确认用户 hook、`hooks.outbound` 与凭证值原样保留。
- [ ] **Step 5: 失败路径验收**：`hooks` 非 mapping、事件键非 sequence、无 consent、配置被外部改写、Hermes 升级到 0.21（11 个事件继续 `supported`，新增事件不订阅）。
- [ ] **Step 6: 全量验证**：`go test ./... && go vet ./... && go build ./agent/cmd/axivow-agent`。

**提交：** `git commit -m "test: cover Hermes hook adapter end to end"`

---

## 风险与开放问题

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| `config.yaml` 含明文凭证 | 安装器日志/错误泄露密钥 | 只解析 `hooks` 与需要的键；错误只含路径/键名；测试断言伪密钥不出现在输出 |
| YAML 重写丢失注释/顺序 | 用户配置可读性下降 | `yaml.Node` 保留式编辑；写入后深比较语义；备份；不接受则回滚 |
| Hermes 自身重写 config（`hermes config set`） | 自有条目被删除或格式变化 | `VerifyHooks` 上报 `missing`/`modified`；不自动重装，交由用户/平台决定 |
| 非 TTY（gateway/cron）无 consent | 安装成功但零事件 | 能力 `pending_review`；安装结果给出 `hermes hooks list` 指引；不写 allowlist |
| 安装后需重启 | 用户误以为已生效 | 能力 `pending_restart`；首次事件后转 `supported` |
| `(event, command)` 是 consent 键 | 升级/改路径导致 consent 失效 | 命令模板稳定；状态回 `pending_review`；Task 10 覆盖 |
| `pre_llm_call` payload 巨大 | 1 MiB 截断、BrokenPipe | 限读后 drain stdin；超限写 coverage gap 并标 `truncated`；不阻断 |
| `modify` 浅合并 | 嵌套参数可能被整体替换 | 始终返回完整脱敏对象；非对象拒绝改写 |
| 多 hook 顺序不可控 | Axivow deny 与其他 hook 结果不可预期 | 只承诺「Axivow 自己的 block 被 Hermes 采纳时生效」 |
| Python 插件先于 shell hooks | 插件可能先 block/modify | 不依赖顺序；只承诺自身指令 |
| v0.20.5 之后新增事件 | 上游事件集合扩大 | 增量兼容：已有 11 个事件继续有效，新增事件不订阅；升级后重跑验收 |
| 低于 0.20.5 的旧版本 | 事件集合可能更少 | 设 `minSupportedVersion=0.20.5`，低于即 `unsupported`，不猜测旧版能力 |
| `pre_tool_call` 每次 spawn 子进程 | 工具调用延迟 | 目标 <200ms；helper 200ms 超时后回退本地策略；记录 `not_applied` |
| 端点级 Kill Switch 误杀 | 终止同名无关进程 | 会话级只用记录 PID + 产品校验；端点级只匹配已注册产品 |
| `fail_closed` 导致全阻断 | Agent 故障时不可用 | 默认 false；显式开启；状态与原因上报 |
| Desktop/ACP 未注册 shell hooks | 用户误以为全覆盖 | 能力按 surface 标 `unsupported`，不宣称覆盖 |

**已核实（2026-10-31，v0.20.5 / `fcbd1076`）：**

1. shell hooks 仅在 CLI 与 gateway 启动时注册；ACP/Desktop 不注册。
2. 仅 `pre_tool_call` 可阻断；`fail_closed` 只在该事件生效；exit 2 只在 `pre_tool_call` 上阻断。
3. stdout 同时接受 Hermes 规范与 Claude/Cursor 兼容形状。
4. consent 以 `(event, command)` 为键，脚本内容变化不失效。
5. 本机 `config.yaml` 含明文 `api_key`。
6. `VALID_HOOKS` 在 v0.20.5 为 37 个；在线文档已到 46 个。

**仍需实机确认：**

1. `on_session_reset` 的完整 kwargs（是否包含 old/new session id）与触发时机。
2. gateway 消息平台名称到 `surface=gateway` 的完整映射。
3. 多个 hook 同时返回 `modify` 时的合并语义。
4. `hermes hooks test` 是否绕过 consent 以及其对 `fail_closed` 的呈现。
5. Windows 上 `split_command_line` 对双引号命令行的解析行为。

## 交付顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 骨架/发现 ───────────────┐
  ├─ Task 3 运行时目录 ── Task 4 解析/输出 ── Task 5 HandleHook ──┤
  │                                                    ├─ Task 7 能力/状态 ── Task 10 验收
  ├─ Task 6 安装/consent（依赖 Task 2）────────────────┘
  ├─ Task 8 Kill Switch（依赖 Task 5 的 PID 记录）
  └─ Task 9 Backend（契约评审后，可与 4–7 并行设计）
```

- Task 2 与 Task 3 无依赖，可并行；两者不修改同一文件。
- Task 4 依赖 Task 3 的字段表/事件目录；Task 5 依赖 Task 4。
- Task 6 依赖 Task 2；Task 7 依赖 Task 5 与 Task 6。
- Task 8 只改 `app/commands.go`、`sessionmap.go` 与各 adapter 调用点，可与 Task 6/7 并行。
- Task 9 不与 Task 1 同批合入；先评审迁移与 REST/gRPC 语义。
- 与 Codex 计划共享 `main.go`、`config.go`、`catalog.go`、`dlp.go`、`surface.go`、`commands.go`、`sessionmap.go`、`integration.go`：同一文件同一时间只能有一个写者。若 Codex 计划仍在执行，Hermes 的 Task 3/5/6/8 必须等对应文件合入后再开工，并在开工前 rebase。

## 验收标准

- Hermes 的 11 类事件能在 Backend Trace 中按产品、事件名、session、turn、tool call 正确呈现。
- `pre_tool_call` 的 deny 在实机确实阻止工具执行；redact 生成合法 `modify` 并只基于脱敏后的参数；无法安全改写时显式 block。
- 其他事件只观察；能力表不把观察标成阻断或改写。
- 安装/卸载幂等，保留用户 hook、`hooks.outbound`、未知键与凭证值；`hooks` 结构冲突时拒绝写入并给出明确原因。
- 未 consent、需重启、配置被改写、版本低于下限分别上报为 `pending_review`、`pending_restart`、`modified`、`unsupported`。
- `fail_closed` 开启时 Agent 故障会阻断 `pre_tool_call`；关闭时只告警不阻断，且状态不显示为已阻断。
- Hermes 会话可被 Kill Switch 按产品终止，且不误杀其他进程。
- 所有失败路径记录为 `not_applied` 或 coverage gap，不出现「已阻断」的错误结论。
