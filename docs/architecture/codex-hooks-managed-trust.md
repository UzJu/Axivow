# Codex CLI Hooks 托管信任与一次性授权研究

- 状态：研究结论，供产品与实现方案评审
- 日期：2026-12-05
- 环境：Ubuntu 24.04.3 ARM64 Parallels VM，Codex CLI `0.174.0`（`codex-cli 0.174.0`）
- 范围：Codex 官方 hooks 信任模型、系统/MDM/requirements 托管路径、用户审核流程、Axivow 可落地方案与版本兼容
- 方法：官方文档与上游 PR/issue 检索、0.174 本地二进制字符串、app-server JSON Schema、隔离 mount namespace 内的只读 hooks/list 实测
- 约束：未执行 `--dangerously-bypass-hook-trust`，未写入或修改任何 `trusted_hash` / `[hooks.state]`，未修改测试 VM 的真实 `~/.codex/config.toml`、`~/.codex/hooks.json`。实测使用的 `/etc/codex` 位于 `unshare -m` 私有 mount namespace，结束后已确认宿主机 `/etc/codex` 不存在。

> 证据说明：本次环境的外网直连与 WebFetch 被网络策略阻断（`learn.chatgpt.com`、`github.com` 均超时/不可校验域名）。官方文档结论来自 WebSearch 返回的官方页面摘要与 GitHub PR/issue 摘要；0.174 的具体行为以本地二进制、JSON Schema 和隔离实测为准。无法实机确认的内容在文末“未验证项”中单列。

## 0. 结论摘要

1. **Codex 官方存在免逐条审核的托管路径。** 系统级 `hooks.json`（Linux/macOS `/etc/codex/hooks.json`，Windows `%ProgramData%\OpenAI\Codex\hooks.json`）和 `requirements.toml` 内联 `[hooks]` 都会被标记为 `source=system`、`isManaged=true`、`trustStatus=managed`，不进入用户 `/hooks` 审核队列，也不能被用户在 `/hooks` 浏览器里单独关闭。
2. **用户级 hooks 必须经 TUI 一次性审核。** 0.174 TUI 显示“Hooks need review / N hooks are new or changed”，批准后 Codex 把 `trusted_hash` 写入 `$CODEX_HOME/config.toml` 的 `[hooks.state]`；命令、超时、matcher 或 handler 位置变化后回到 `untrusted/modified`，需要重新审核。`codex exec` 不显示审核窗口，未信任 hooks 会被静默跳过。
3. **托管与用户级 hook 默认是叠加关系，不是覆盖。** 实测同时存在系统 `hooks.json` 和用户 `hooks.json` 时，两者都被加载：系统条目 `managed`，用户条目 `untrusted`。只有 `requirements.toml` 的 `allow_managed_hooks_only=true` 才会抑制用户/项目/session/plugin hooks；该键在用户 `config.toml` 中被明确忽略并告警。
4. **推荐的产品化顺序：企业托管优先，用户级一次性引导兜底，最后才是仅观察并明示未生效。** 托管路径能同时解决免审核和 `codex exec`/无头场景；用户级路径只能作为非托管端点或权限不足时的降级方案。
5. **Axivow 现有实现方向正确但缺口明确。** 代码已只读 `[hooks.state]`、上报 `hook:trust`、在 `codex-integration.json` 记录 `trust_required=true`，并明确不写 `trusted_hash`；缺口是系统托管 hooks 安装、requirements 策略协同、控制台引导界面，以及无头 `codex exec` 的明确降级说明。

## 1. 官方托管路径（问题 1）

### 1.1 来源与信任状态

0.174 app-server Schema 中，`HookSource` 枚举为：

```text
system, user, project, mdm, sessionFlags, plugin,
cloudRequirements, cloudManagedConfig,
legacyManagedConfigFile, legacyManagedConfigMdm, unknown
```

`HookTrustStatus` 枚举为：

```text
managed, untrusted, trusted, modified
```

`HookMetadata` 包含 `source`、`sourcePath`、`key`、`enabled`、`isManaged`、`trustStatus`、`currentHash`、`timeoutSec`、`matcher`、`pluginId`、`environmentId` 等字段。也就是说，信任状态不是 Axivow 推测出来的，Codex 自身就有权威的 `hooks/list` 数据模型。

官方文档对信任模型的表述（经 WebSearch 摘要核对）：

- 来自 system、MDM、cloud、`requirements.toml` 的 hooks 被视为 **managed**，由策略信任，不需要用户逐条审核，且不能在用户 `/hooks` 浏览器中单独禁用。
- 非托管 hook（user/project/plugin 等）必须按其定义哈希审核后才运行。
- `codex exec` 不会弹出审核界面；未信任 hooks 会被跳过。

### 1.2 两种官方托管载体

| 载体 | Linux/macOS 路径 | Windows 路径 | 0.174 实测 | 说明 |
| --- | --- | --- | --- | --- |
| 系统 `hooks.json` | `/etc/codex/hooks.json` | `%ProgramData%\OpenAI\Codex\hooks.json` | `source=system`、`isManaged=true`、`trustStatus=managed` | 目录不存在时跳过；无需 `requirements.toml` 引用；格式与用户 `hooks.json` 相同 |
| `requirements.toml` 内联 `[hooks]` | `/etc/codex/requirements.toml` | `%ProgramData%\OpenAI\Codex\requirements.toml` | `source=system`、`isManaged=true`、`trustStatus=managed` | 自 0.124 起支持（#18893）；同一 requirements 层还可声明 `allow_managed_hooks_only`、`[features].hooks` |
| MDM requirements | macOS `com.openai.codex` → `requirements_toml_base64` | 无 | 未实测 | 与 requirements.toml 同一 schema；优先级高于本地 system 文件 |
| Cloud requirements | 由云端配置下发 | 同左 | 未实测 | 来源枚举 `cloudRequirements` / `cloudManagedConfig` |
| 旧版 `managed_config.toml` | `/etc/codex/managed_config.toml` | `%ProgramData%\OpenAI\Codex\managed_config.toml` | 未实测 | #20319 将 legacy managed 层标记为 managed；是否支持内联 `[hooks]` 未验证 |

`managed_dir` / `windows_managed_dir` 只用于告诉 Codex 脚本安装目录，**不会**新增一个 `hooks.json` 搜索位置。官方明确说明 Codex 不分发脚本，MDM/设备管理工具必须自行安装脚本。Axivow 不应把 `managed_dir` 当作安装载体。

### 1.3 requirements.toml 格式

官方 hooks 文档给出的托管示例（字段名保留原文）：

```toml
allow_managed_hooks_only = true

[features]
hooks = true

[hooks]
managed_dir = "/enterprise/hooks"
windows_managed_dir = 'C:\enterprise\hooks'

[[hooks.PreToolUse]]
matcher = "^Bash$"
[[hooks.PreToolUse.hooks]]
type = "command"
command = "python3 /enterprise/hooks/pre_tool_use_policy.py"
command_windows = 'py -3 C:\enterprise\hooks\pre_tool_use_policy.py'
timeout = 30
statusMessage = "Checking managed Bash command"
```

要点：

- 事件名使用 `PreToolUse`、`PermissionRequest`、`PostToolUse`、`PreCompact`、`PostCompact`、`SessionStart`、`SessionEnd`、`SubagentStart`、`SubagentStop`、`UserPromptSubmit`、`Stop`、`Interrupt` 等 PascalCase 键；与 `hooks.json` 的事件键一致。
- `command_windows` 是 Windows 对应字段；`hooks.json` 中对应字段为 `commandWindows`。
- `allow_managed_hooks_only` 只在 `requirements.toml` 中有效；放在普通 `config.toml` 会被忽略。0.174 实测告警原文：``user (.../config.toml): `allow_managed_hooks_only` is ignored.``
- 上游有一个“把 `allow_managed_hooks_only` 移到 `[hooks]` 下”的提交（`148337b`），但检索结果显示该提交不属于 main 分支，当前 `docs/config.md` 仍记录顶层写法。Axivow 解析时应同时容忍顶层和 `[hooks]` 两种位置，但写入前必须以目标版本的实测/官方文档为准。
- `[features].hooks = true` 与 `allow_managed_hooks_only = true` 同时出现在 requirements 中，才能在用户本地关闭 hooks 时仍强制启用托管 hooks。仅安装系统 `hooks.json` 不必然覆盖用户的 `[features].hooks=false`。

### 1.4 权限、优先级与合并

**权限。** 官方文档只给出“用文件和目录权限控制谁能编辑或移动它”，没有检索到 Codex 内置的 UID/文件模式校验。建议按操作系统最小权限加固：

- Linux：`/etc/codex` 为 `root:root 0755`，`hooks.json`/`requirements.toml` 为 `root:root 0644`，禁止组/其他用户写。
- macOS：同上，目录和文件由管理员/root 拥有。
- Windows：`%ProgramData%\OpenAI\Codex` 仅 Administrators/SYSTEM 可写，普通用户只读。
- Axivow 安装器写入前应拒绝符号链接、用户可写路径和异常 owner；写入使用同目录临时文件 + 原子 rename；写入后复核 owner/mode。以上是 Axivow 的加固建议，不是 Codex 已实施的强制校验。

**优先级。** 官方 managed configuration 文档给出的 requirements 本地层优先级（低 → 高）为：

1. 系统 `requirements.toml`
2. Cloud requirements
3. Legacy `managed_config.toml`
4. macOS MDM `requirements_toml_base64`

普通标量/列表由高层覆盖；表按字段合并；检索到的 PR #18893 摘要称 hooks 在 requirements 层被视为一个整体约束值、按层原子合并，而不是逐事件拼接。本次未用多层 requirements 实测该合并语义，部署时应验证。

**hooks 来源之间是叠加关系。** 0.174 实测：系统 `hooks.json` + 用户 `hooks.json` 同时存在时，两个条目都出现在 `hooks/list`；系统为 `managed`，用户为 `untrusted`。只有 `allow_managed_hooks_only=true` 才抑制用户/项目/session/plugin hooks，系统 `hooks.json` 和 requirements 托管 hooks 仍保留。这意味着：

- 企业只安装系统 `hooks.json` 而不设置 `allow_managed_hooks_only`，用户 hooks 仍会运行，Axivow 不能假设自己是唯一控制点。
- 设置 `allow_managed_hooks_only=true` 会影响用户已有的合法 hooks 和 plugin hooks，必须作为显式企业策略并与用户沟通。

### 1.5 支持版本范围

| 能力 | 版本锚点 | 依据 |
| --- | --- | --- |
| 项目 `.codex/` hooks 与 exec policy 受项目信任门控 | 0.122.0 | PR #14718，release 0.122.0 |
| hooks 正式 stable；`config.toml` / `requirements.toml` 内联 hooks | 0.124.0 | PR #18893，release 0.124.0 |
| `allow_managed_hooks_only` | 0.131.0 | PR #20319，release 0.131.0 |
| `codex exec` 的 hook trust bypass 在 thread start/resume 中保持 | 0.141.0 | PR #26434，release 0.141.0 |
| 系统 `hooks.json` / requirements 托管 hooks 实测 | 0.174.0 | 本文隔离实测 |
| 系统 `hooks.json` 的首次引入版本 | 未验证 | 官方当前文档列出；检索未给出确切版本 |

Axivow 的最低版本门槛仍可保持 `0.124.0`（用户级 hooks stable）。托管 requirements 路径同样从 0.124 起；`allow_managed_hooks_only` 需要 0.131+。`codex exec` 相关能力在 0.141+ 才可声明，但仍受信任状态约束。

## 2. 用户授权流程（问题 2）

### 2.1 0.174 TUI 实际文案

从 0.174 二进制提取到的连续字符串（保留原文）：

```text
1 hook is new or changed.
Hooks need review
Hooks can run outside the sandbox after you trust them.
Trusting hooks...
Review hooks
Trust all and continue
Continue without trusting (hooks won't run)
```

仓库内 0.169 实机验收记录也观察到同一流程：TUI 出现“Hooks need review / 12 hooks are new or changed”，选择“Trust all and continue”后，`config.toml` 写入 12 条 `[hooks.state."…:0:0"]` 信任条目（见 `docs/superpowers/plans/2026-11-13-agent-stability-performance-fix-plan.md`）。0.174 的二进制字符串与 0.169 一致，但本次未在 0.174 TUI 中实际点击。

### 2.2 信任如何持久化

用户批准后，Codex 在 `$CODEX_HOME/config.toml` 写入：

```toml
[hooks.state."<sourcePath>:<event_key>:<group_index>:<handler_index>"]
trusted_hash = "sha256:..."
# enabled = false 可选
```

0.174 实测 `hooks/list` 返回的 key 形如：

```text
/etc/codex/hooks.json:pre_tool_use:0:0
/tmp/.../home/hooks.json:pre_tool_use:0:0
```

`event_key` 为 snake_case；group/handler 索引来自 hooks 文件中的实际位置。上游 issue #46210 与相关提交说明：`trusted_hash` 由交互式审核通过 `config/batchWrite` 写入，哈希覆盖规范化后的 handler 定义（命令、timeout、matcher、async、statusMessage 等），等价 TOML 和 hooks.json 定义会归一到同一信任身份。Axivow 不应自行复刻该哈希算法。

### 2.3 何时失效

- 无 state 条目或 `trusted_hash` 为空：`untrusted`。
- 定义哈希变化：`modified`，需要重新审核。
- 命令、可执行文件路径、timeout、matcher、handler 数量或顺序变化：信任失效；由于 key 是位置索引，在同事件前面插入一个 group 会使后续 handler 的信任全部错位。
- 用户在 `/hooks` 中设置 `enabled=false`：hook 被禁用。
- 托管来源（system/MDM/cloud/requirements）：`managed`，不进入审核；用户不能在 `/hooks` 中单独关闭。

Axivow 安装/升级改变命令或 timeout 后，必须预期回到 `pending_review`。当前 `install.go` 的 `trust_required=true` 与 `capabilities.go` 的 `hook:trust` 计算已经覆盖这一语义。

### 2.4 `codex exec` 与无头场景

`codex exec --help` 在 0.174 中仍有：

```text
--dangerously-bypass-hook-trust
    Run enabled hooks without requiring persisted hook trust for this invocation. DANGEROUS.
    Intended only for automation that already vets hook sources
```

该 flag 不是本研究的推荐方案：它只对单次调用生效、不形成可审计的持久信任、不符合“用户/管理员审阅后授权”的合规语义，也不解决托管策略问题。`codex exec` 不会显示 TUI 审核窗口；issue #46210（0.153.4）明确记录未信任 hooks 在 exec 中被静默跳过、没有文档化的信任路径。0.174 release notes 未列出该问题的修复，因此 0.174 的无头行为本次**未重新验证**，应按“未信任即不执行”处理。

### 2.5 Axivow 能否检测并引导

可以，且已有基础：

- `agent/internal/adapter/codex/install.go` 在安装后写 `codex-integration.json`，其中 `trust_required=true`，并镜像到 `$CODEX_HOME/.axivow-hook-state.json`。
- `agent/internal/adapter/codex/trust_state.go` 只读 `config.toml [hooks.state]`，按 Axivow handler 的实际 `group:handler` 位置匹配 12 个事件；缺失 `trusted_hash` 报 `untrusted`，定义变化报 `modified`，读取失败报 `unknown`。
- `capabilities.go` 上报 `hook:trust`，并在未信任时让 `hook:runtime` 保持 `pending_review`。
- Backend 的端点能力矩阵是通用的 `{capability, state, reason}` 结构（`backend/internal/inventory/endpoint.go`），可以展示 `hook:trust` 的 reason；但代码检索未发现专门针对 Codex 信任的引导页面或 remediation 文案。

因此，产品侧需要补的是“检测到之后怎么引导”，而不是“能不能检测”。

可选增强：0.174 app-server 提供 `hooks/list` 方法，返回每个 hook 的 `source`、`sourcePath`、`isManaged`、`trustStatus`、`currentHash`、`enabled`、`key`。本次在临时 `CODEX_HOME` 中实测该方法无需登录即可返回权威状态。它比 Axivow 自己比对指纹更准确，但启动 app-server 成本较高，建议只作为诊断/按需探测，不作为每次心跳的默认路径。

## 3. 0.174 隔离实测证据

### 3.1 方法

在 VM 内创建临时 `CODEX_HOME` 和临时 `/etc/codex` 内容，使用 `unshare -m` 创建私有 mount namespace，把临时目录 bind 到 `/etc/codex`，启动 `codex app-server`，发送：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"axivow-research","version":"0.0.1"}}}
{"jsonrpc":"2.0","method":"initialized","params":{}}
{"jsonrpc":"2.0","id":2,"method":"hooks/list","params":{"cwds":["/tmp/codex-mgd/cwd"]}}
```

宿主机真实 `~/.codex` 未修改；namespace 退出后 `/etc/codex` 已确认不存在。未写入任何 `trusted_hash`。

### 3.2 四种组合结果

| 场景 | `/etc/codex/hooks.json` | `/etc/codex/requirements.toml` | 用户 `hooks.json` | `hooks/list` 结果 |
| --- | --- | --- | --- | --- |
| system_hooks | 有 | 无 | 有 | 系统条目 `source=system,isManaged=true,trustStatus=managed`；用户条目 `source=user,isManaged=false,trustStatus=untrusted` |
| requirements | 无 | 有（`allow_managed_hooks_only=true`） | 有 | 只有 requirements 条目：`sourcePath=/etc/codex/requirements.toml,source=system,isManaged=true,trustStatus=managed`；用户条目被抑制 |
| both | 有 | 有（`allow_managed_hooks_only=true`） | 有 | requirements 与系统 `hooks.json` 两个条目都 `managed`；用户条目被抑制 |
| none | 无 | 无 | 有 | 只有用户条目：`source=user,isManaged=false,trustStatus=untrusted` |

关键原文（脱敏后）：

```json
{
  "key": "/etc/codex/hooks.json:pre_tool_use:0:0",
  "eventName": "preToolUse",
  "source": "system",
  "sourcePath": "/etc/codex/hooks.json",
  "isManaged": true,
  "trustStatus": "managed",
  "enabled": true,
  "currentHash": "sha256:..."
}
```

```json
{
  "key": "/etc/codex/requirements.toml:pre_tool_use:0:0",
  "eventName": "preToolUse",
  "source": "system",
  "sourcePath": "/etc/codex/requirements.toml",
  "isManaged": true,
  "trustStatus": "managed",
  "enabled": true
}
```

```json
{
  "key": "/tmp/codex-mgd/home/hooks.json:pre_tool_use:0:0",
  "source": "user",
  "isManaged": false,
  "trustStatus": "untrusted"
}
```

结论：

- 系统 `hooks.json` 与 `requirements.toml` 都可以声明 hooks，且都免用户审核。
- 两者可以同时存在，条目叠加；requirements 的 `allow_managed_hooks_only` 只抑制用户/项目/session/plugin hooks，不抑制系统 `hooks.json`。
- 系统 `hooks.json` 不需要在 requirements 中引用即可被发现。
- 实测中系统条目与用户条目使用完全相同的 `command` 时，`currentHash` 相同，但 `trustStatus` 分别为 `managed` 和 `untrusted`。这说明 managed 由来源决定，不能仅凭哈希内容推断；Axivow 必须读取 `source`/`isManaged` 或 `[hooks.state]` 上下文。

### 3.3 用户 `config.toml` 中的 `allow_managed_hooks_only` 被忽略

把 `allow_managed_hooks_only = true` 放进临时用户 `config.toml`，同时放一个用户 hook，0.174 输出：

```text
user (/tmp/codex-usercfg/home/config.toml): `allow_managed_hooks_only` is ignored.
```

`hooks/list` 仍返回 `source=user,isManaged=false,trustStatus=untrusted`。说明该策略键只能由管理员在 requirements 层设置，用户无法自行把普通 hooks 提升为 managed。

### 3.4 二进制与 Schema 证据

- `grep -aoF` 统计 0.174 二进制包含：`trusted_hash`、`allow_managed_hooks_only`、`Hooks need review`、`dangerously-bypass-hook-trust`、`managed_dir`、`windows_managed_dir`。
- `HookEventName` Schema 包含 14 个值，其中 `preModelRequest`/`postModelRequest` 仍属 experimental；Axivow 继续只注册官方文档的 12 个事件。
- `HookSource`、`HookTrustStatus`、`HookMetadata` 见 §1.1。

## 4. Axivow 现状与差距

| 项 | 现状 | 差距 |
| --- | --- | --- |
| 安装位置 | 只写 `$CODEX_HOME/hooks.json`（用户级） | 无系统 `hooks.json` / requirements 托管安装 |
| 信任状态 | 只读 `config.toml [hooks.state]`，上报 `hook:trust` | 无法区分 managed 与 user/trusted；未利用 `hooks/list` 权威状态 |
| 安装状态 | `codex-integration.json` 记录 `trust_required`、`hooks_hash` | 无控制台引导/端点提示 UI |
| 托管策略检测 | 读 `requirements.toml` 的 `allow_managed_hooks_only`、`[features].hooks`，命中即拒绝用户级安装 | 未把“系统托管可用”作为替代路径；未处理 system hooks.json |
| 无头场景 | 能力上报 `hook:runtime` 保持 `pending_review` | 未向用户明确说明 `codex exec` 不会弹审核 |
| 绕过 | 明确不写 `trusted_hash`、不使用 bypass flag | 正确，保持 |

## 5. 产品化方案（问题 3）

### 方案 A：企业托管 hooks（推荐，P0）

**做法。** 在具备管理员权限的端点，由 Axivow 安装系统级 `hooks.json`：

- Linux/macOS：`/etc/codex/hooks.json`
- Windows：`%ProgramData%\OpenAI\Codex\hooks.json`

hooks 内容与当前用户级 12 个 command handler 相同，命令指向稳定的 `/opt/axivow/axivow-codex-hook` 包装器（或等价固定路径）。包装器在运行时解析调用者的 `$HOME`/`%USERPROFILE%`，再执行：

```text
/opt/axivow/axivow-agent hook --config <user-home>/.axivow/agent.yaml \
  --agent codex --event <Event> --managed-by axivow
```

这样系统级文件不需要为每个用户写死配置路径，事件仍进入该用户的 spool/策略缓存。若不想引入包装器，也可以在 Agent 中增加“按调用者 home 解析配置”的 `hook --config-from-home` 模式，但这是 Agent CLI 契约变更，需要单独评审。

**可选的策略层。** 如需强制启用并禁止用户 hooks，再安装/合并 `/etc/codex/requirements.toml`：

```toml
allow_managed_hooks_only = true
[features]
hooks = true
```

Axivow 不应盲目覆盖管理员已有的 requirements 文件。建议优先只安装系统 `hooks.json`；requirements 策略由企业 MDM/配置管理单独下发，Axivow 只做检测和能力上报。若产品要求 Axivow 生成策略，必须先解析现有文件、保留未知字段、原子写入并备份，且把 `allow_managed_hooks_only` 的用户影响写入变更说明。

**Axivow 改动。**

- `integrations.codex` 增加托管范围配置，例如 `scope: user|system|both`（默认 `user`，系统级必须显式 opt-in）；严格 YAML 校验。
- 新增系统 hooks 安装/卸载：root/Administrator 权限检查、路径安全、owner/mode 校验、原子写、备份、只删除带 `--managed-by axivow` 的条目。
- 新增稳定包装器及其安装/升级/卸载；Windows 使用 PowerShell/cmd 兼容形式。
- 能力上报区分 `managed` 与 `user`：managed 直接 `supported`（仍需首事件证据才提升 `hook:runtime`）；user 未信任保持 `pending_review`。
- 检测 `requirements.toml` 的 `[features].hooks=false`、`allow_managed_hooks_only` 和系统 hooks 冲突；失败关闭并报告。
- 控制台端点详情展示“托管 hooks 已安装/未安装”“用户 hooks 被策略抑制”等状态。

**用户影响。** 无审核弹窗；同一端点所有用户生效；`codex exec` 无头场景可用；需要管理员安装；设置 `allow_managed_hooks_only` 会使用户自己的 hooks 和部分 plugin hooks 不运行，必须提前沟通。

**残余风险。** 系统文件是高价值篡改目标（必须 root/Administrator 保护并做完整性监控）；托管 hooks 仍在 Codex 沙箱外以用户权限执行；系统级改动影响全机；Codex 版本/路径/schema 变化需要兼容；`allow_managed_hooks_only` 可能与用户工作流冲突。

### 方案 B：用户级安装 + 控制台一次性引导（兜底，P1）

**做法。** 保持现有 `$CODEX_HOME/hooks.json` 安装。安装后 Axivow 检测：

- `[hooks.state]` 中 12 个 Axivow handler 是否都有非空 `trusted_hash`；
- hooks.json 当前定义是否与安装指纹一致；
- 是否存在 `enabled=false`。

检测到 `untrusted`/`modified` 时，在控制台端点详情和本地健康状态中显示明确的 remediation：

1. 打开终端运行 `codex`（需要交互式 TUI）；
2. 在“Hooks need review”对话框选择“Review hooks”或“Trust all and continue”；
3. 若选择“Continue without trusting”，Axivow 防护不会生效；
4. 信任后 Axivow 自动检测并刷新 `hook:trust`。

可增加只读命令 `axivow-agent codex trust-status --json` 或把状态写入现有 health/state 文件，供控制台轮询。不要在安装器中自动启动 TUI、自动发送按键或写入信任状态。

**Axivow 改动。**

- Backend/Console：端点能力矩阵已有通用字段，新增 Codex 专用 remediation 文案和操作指引；可复用 `hook:trust` 的 reason。
- Agent：把 `trust_required`、`hook:trust` 状态和“最后一次检测时间”暴露到现有 health/status API；可选增加 `hooks/list` 诊断。
- 文档：明确说明 `codex exec` 不会弹审核，用户级 hooks 在无头/CI 中默认不生效。

**用户影响。** 每用户/每设备一次交互；每次 Axivow 升级若改变命令、timeout 或 handler 位置，可能需要重新审核；无管理员权限也可用。

**残余风险。** 用户可能选择“Continue without trusting”；用户可能忽略提示；无法覆盖 `codex exec`；信任会因定义变化失效；不能作为强制性企业控制。

### 方案 C：混合与降级策略（建议与 A/B 一起落地，P1）

- 端点策略优先选择 A；A 不可用（非 root、非管理员、系统策略禁止）时降级 B；B 也未完成时，能力明确标为 `pending_review`/`unsupported`，控制台显示“仅观察，防护未生效”，不得显示“已保护”。
- 稳定化 hook 定义：固定可执行文件路径、固定 timeout、固定 handler 顺序，避免每次升级触发重新审核；把“定义版本”作为安装状态的一部分。
- 周期检查信任状态；用户撤销、文件被改、hook 被删除时产生审计事件并在控制台告警。
- 不安装项目级 `.codex/hooks.json`：项目 hooks 还受项目信任门控，且会把端点安全绑定到仓库，不适合作为产品默认。

### 方案对比

| 维度 | A 系统托管 | B 用户级引导 | C 混合/降级 |
| --- | --- | --- | --- |
| 适用场景 | 企业统一管理、有 root/Administrator、需要无头/CI | 非托管端点、普通用户安装、权限不足 | 产品默认策略 |
| 是否免逐条审核 | 是（`managed`） | 否，需 TUI 一次授权 | 视路径 |
| `codex exec` 可用 | 是 | 否（未信任即跳过） | 托管时可用 |
| 用户操作 | 无 | 打开 TUI 并信任 | 无/一次 |
| Axivow 主要改动 | 系统 hooks 安装器、包装器、策略检测、能力区分 | 控制台引导、状态 API、文档 | A+B 的组合与状态机 |
| 主要残余风险 | 系统文件篡改、全机影响、策略冲突 | 用户拒绝/忽略、升级重审、无头无效 | 状态复杂度 |
| 推荐优先级 | P0 | P1 | P1（与 A 同期） |

## 6. 版本差异与兼容策略（问题 4）

| 版本 | 与 hooks 信任相关的关键变化 | 对 Axivow 的影响 |
| --- | --- | --- |
| 0.122.0 | 项目 `.codex/` hooks 与 exec policy 受项目信任门控（#14718） | 不把项目级 hooks 作为产品安装面 |
| 0.124.0 | hooks stable；`config.toml` / `requirements.toml` 内联 hooks（#18893）；逐 hook 信任审核 | 用户级 hooks 最低门槛；requirements 托管路径可用 |
| 0.131.0 | `allow_managed_hooks_only` 落地（#20319） | 企业可强制仅托管 hooks；需 0.131+ |
| 0.141.0 | hook trust bypass 在 `codex exec` thread start/resume 中保持（#26434） | 可声明 exec 表面能力，但仍需信任或托管 |
| 0.153.4 | issue #46210：exec 未信任 hooks 静默跳过、无文档化信任路径 | 无头场景必须走托管，或明确不承诺 |
| 0.169.0 | 仓库实机验收：TUI 审核 + 12 条 `[hooks.state]` 写入 | 用户级引导流程可复现 |
| 0.174.0 | 本次实测：系统 `hooks.json`、requirements 内联 hooks 均 `managed`；用户 config 的 `allow_managed_hooks_only` 被忽略；app-server `hooks/list` 可用；release notes 未列 hook trust 变更 | 当前兼容基线；继续监控 schema/文案变化 |

兼容策略：

1. **版本门槛分层。** `<0.124` 不安装 hooks；`0.124–0.130` 支持用户级/requirements 托管，但不使用 `allow_managed_hooks_only`；`>=0.131` 才可生成 managed-only 策略；`>=0.141` 才可声明 `codex exec` 能力。
2. **不复制信任哈希。** 继续只读 `[hooks.state]` 和/或使用 `hooks/list`；绝不写 `trusted_hash`。Axivow 自己的 `hooks_hash` 只用于判断“定义是否变化”，不能替代 Codex 的信任判断。
3. **同时解析两种 `allow_managed_hooks_only` 位置。** 顶层与 `[hooks]` 下都接受，但写入时按目标版本文档；遇到未知字段/无法解析时失败关闭，不静默降级。
4. **区分 managed/trusted/untrusted/modified。** `managed` 可直接 `supported`；`trusted` 需首事件证据；`untrusted/modified` 保持 `pending_review`；`unknown` 不宣称保护。
5. **稳定 hook 定义。** 固定路径/命令/timeout/顺序，减少升级后的重新审核；变更定义时提升安装状态版本并预期 `trust_required` 回到 true。
6. **不把 bypass flag 作为兼容手段。** 它不形成持久信任，也不符合企业审计要求；仅在文档中说明其存在和风险，不作为默认或推荐。

## 7. 风险

1. **系统文件篡改。** `/etc/codex/hooks.json`、requirements 或 MDM 配置被非管理员改写，会让攻击者获得“受信任”的 hook 执行路径。必须 root/Administrator 保护、完整性监控、变更审计。
2. **`allow_managed_hooks_only` 的副作用。** 它会抑制用户/项目/session/plugin hooks，可能破坏用户既有工作流；企业启用前应评估并告知。
3. **托管不等于沙箱。** TUI 明确提示 hooks 可在 Codex 沙箱外运行；托管只解决信任审核，不提供额外隔离。Axivow 仍应按外部进程执行来设计超时、失败和资源限制。
4. **fail-open。** Codex hooks 超时、崩溃、非法 JSON 等通常不阻断原操作；Axivow 只能报告 `not_applied`/覆盖缺口，不能把“hook 已安装”当作“已阻断”。
5. **无头场景。** `codex exec` 不显示审核；用户级 hooks 在 CI/自动化中默认不生效。只有托管路径能可靠覆盖。
6. **信任漂移。** 升级、路径变化、timeout 调整、handler 位置变化都会使信任失效；位置索引 key 对插入/重排尤其敏感。
7. **版本/语法漂移。** `allow_managed_hooks_only` 的顶层/嵌套位置在上游有变动迹象；requirements/系统路径和事件集合可能随版本变化。需要版本矩阵测试。
8. **用户疲劳与误操作。** 反复审核会促使用户盲点“Trust all”；“Continue without trusting”会让防护静默失效。控制台必须显示真实状态。
9. **绕过 flag 的误用。** `--dangerously-bypass-hook-trust` 只适合“调用方已自行审查来源”的自动化，不是合规控制；Axivow 不执行、不建议、不写入配置。
10. **静默代写信任的风险。** 任何“Axivow 直接写 `trusted_hash`”的做法都绕过了用户/管理员审阅，等价于把安装器变成信任根；一旦安装器或更新通道被攻破，攻击者可获得持久 hook 执行权。因此不作为推荐方案，也不应作为兜底。

## 8. 推荐顺序

1. **P0：实现方案 A 的系统托管 hooks 安装与检测。** 先支持 Linux/macOS `/etc/codex/hooks.json`，再补 Windows `%ProgramData%`；同步实现稳定包装器、权限/owner 校验、原子写和卸载。企业策略文件（requirements）只做检测和可选生成，不默认覆盖管理员文件。
2. **P0：能力模型区分 managed 与 user 信任。** 托管直接可声明；用户未信任保持 `pending_review`；控制台显示真实状态，不把“已安装”显示为“已保护”。
3. **P1：实现方案 B 的控制台引导。** 端点详情展示 `hook:trust` reason、操作步骤和“无头不生效”提示；支持手动重新检测；不自动操作 TUI。
4. **P1：实现方案 C 的降级状态机。** 托管优先、用户引导兜底、否则仅观察；周期检查信任漂移并告警。
5. **P2：按需接入 `hooks/list` 诊断。** 用于权威 trustStatus/currentHash 查询和排障，不作为每次心跳的默认路径。
6. **持续：版本矩阵与回归。** 至少覆盖 0.124、0.131、0.141、0.169、0.174；对系统 hooks、requirements、用户 hooks 三种来源分别验证 managed/untrusted/modified 和 `codex exec` 行为。

## 9. 未验证项

1. Windows 与 macOS 的系统 `hooks.json` / requirements 托管路径未实机验证；本文只在 Linux 0.174 VM 验证。
2. Legacy `/etc/codex/managed_config.toml` 是否能内联 `[hooks]`、其 managed 语义与优先级未实机验证。
3. macOS MDM `requirements_toml_base64`、cloud requirements 的实际加载和合并未验证。
4. `trustStatus=modified` 未实机触发：需要写入或修改信任状态，按本研究约束禁止；结论来自官方文档/issue 摘要。
5. 0.174 `codex exec` 对未信任 hooks 的静默跳过未重新实机验证；依据是 0.153.4 的 issue #46210，0.174 release notes 未见修复。
6. Codex 是否对系统 hooks 文件做 owner/mode 强制校验未找到官方说明；本文的权限建议是 OS 加固建议，不是 Codex 已实施行为。
7. 0.174 TUI 的实际交互未点击验证；文案来自二进制字符串，流程依据 0.169 仓库验收记录。
8. `allow_managed_hooks_only` 的 `[hooks]` 嵌套写法在 0.174 是否被接受未实测；0.174 顶层写法已实测可用。
9. 多层 requirements 的 hooks 原子合并语义未用多文件实测。
10. 官方文档正文未能直连读取；文档结论来自 WebSearch 返回的官方页面摘要，可能与最新正文存在细微差异。

## 10. 参考

- OpenAI Codex Hooks 官方文档：<https://learn.chatgpt.com/docs/hooks>
- Codex Managed configuration 官方文档：<https://learn.chatgpt.com/docs/enterprise/managed-configuration>
- Codex Configuration Reference：<https://learn.chatgpt.com/docs/config-file/config-reference>
- Codex `docs/config.md`：<https://github.com/openai/codex/blob/main/docs/config.md>
- PR #18893（config.toml / requirements.toml hooks）：<https://github.com/openai/codex/pull/18893>
- PR #20319（allow_managed_hooks_only）：<https://github.com/openai/codex/pull/20319>
- PR #14718（项目 hooks/exec policy 信任门控）：<https://github.com/openai/codex/pull/14718>
- Issue #21615（安装器请求信任的受支持 API）：<https://github.com/openai/codex/issues/21615>
- Issue #46210（exec 静默跳过未信任 hooks）：<https://github.com/openai/codex/issues/46210>
- Release 0.124.0：<https://github.com/openai/codex/releases/tag/rust-v0.124.0>
- Release 0.131.0：<https://github.com/openai/codex/releases/tag/rust-v0.131.0>
- Release 0.141.0：<https://github.com/openai/codex/releases/tag/rust-v0.141.0>
- Release 0.174.0：<https://github.com/openai/codex/releases/tag/rust-v0.174.0>
- PR #24317（TUI 启动时尊重 trust bypass）：<https://github.com/openai/codex/pull/24317>
- PR #8277（`/etc/codex/requirements.toml`）：<https://github.com/openai/codex/pull/8277>
- PR #10633（cloud requirements 优先级）：<https://github.com/openai/codex/pull/10633>
- 仓库内契约：[`docs/architecture/codex-adapter-hooks.md`](codex-adapter-hooks.md)
- 仓库内 0.169 实机验收记录：[`docs/superpowers/plans/2026-11-13-agent-stability-performance-fix-plan.md`](../superpowers/plans/2026-11-13-agent-stability-performance-fix-plan.md)
