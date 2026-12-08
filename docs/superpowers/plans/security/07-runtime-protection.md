# G：运行时防护能力——分级检测、同步拦截与无感体验

> 2026-12-05 核对：运行时规则目录、规则告警与 Agent 本地规则执行已在检测主链重构中删除；本文按 `rule_id` 的规则检测、内置规则与委派链设计仅作历史背景，当前检测以 AI 语义结论投影 + always-on 自保护联锁为准（见 `backend/CLAUDE.md`「AI 语义全链路检测」）。

- 状态：待评审设计，不是已实现能力；性能数字是目标值，须按 VM 基准修正。
- 日期：2026-11-01。
- 关系：本计划深化 [A](01-runtime-enforcement.md) 的同步管道和 [F](06-runtime-analysis.md) 的会话语义，不替代两者；模型调用复用 [B](02-model-platform.md) 的任务绑定与预算。
- 调研口径：**[文档]** 官方文档或源码；**[厂商]** 厂商声明；**[三方]** 第三方实测/转述；**[代码]** 本仓库现状；**[估算]** 本文按公开价格推算。

## G0. 结论

1. **不要把大模型放进每次工具调用的必经路径。** 同步链路只运行确定性引擎（正则、校验器、命令结构、路径、URL、工具与 MCP 清单、会话状态），小载荷目标 p95 ≤ 20ms、p99 ≤ 50ms，大载荷（>64KB）转异步；确定性同步路径不访问网络。LLM 只处理异步窗口或显式配置的高影响动作阻塞升级，目标 ≤ 1% 流量、≤ 0.5% 流量走阻塞路径。
2. **“能拦截”不是一个点，而是一组语义不同的门。** Claude Code 有 10 个事件能在动作前阻断（`PreToolUse`、`PermissionRequest`、`UserPromptSubmit`、`UserPromptExpansion`、`PreModelSwitch`、`PreCompact`、`ConfigChange`、`WorktreeCreate`、`Elicitation`、`TaskCreated`）；`PostToolBatch` 能在下一轮模型调用前熔断；`PostToolUse` 只能改模型所见、不能撤销已执行动作；`Stop/SubagentStop/TaskCompleted/TeammateIdle` 是轮次控制。Hook 超时与 exit 1 默认 fail-open，必须在产品里显式呈现。
3. **“无感知”不是“不拦截”，而是无额外交互、无等待、无误伤。** 拦截结果以普通工具错误和原因文案返回，不弹安全审批；只在确定性高置信命中时 deny；语义风险默认告警与复核，不打断用户。
4. **单靠端点 Hook 不能宣称完整防护。** shell 子进程、PTY、`!` 命令、嵌套 Agent、MCP 直连、`@` 文件引用都可能绕开工具事件。真边界必须由出口代理/OS 机制补；未纳管路径必须显示为覆盖缺口。
5. **判定值域要分级，不是布尔。** 采用 `allow / monitor / redact / deny` 四值，并与“策略决定—响应写出—效果验证”分离；没有回执就是 `unknown`，不能标成 blocked。
6. **产品配置单位是防护项，不是全局开关。** 每个防护项独立配置检测方式（规则 / 规则+模型 / 仅模型）、处置（观察 / 影子 / 拦截）、范围与失败策略；规则检测进同步路径，模型检测默认异步，但支持显式同步升级：仅限高影响低频动作、硬预算 ≤2s、熔断与影子验证通过后启用。

## G1. 现状核对（代码事实）

已具备：

| 能力 | 位置 | 事实 |
|---|---|---|
| 已接同步决策 | `agent/internal/adapter/claudecode/hook.go:336` | 只对 `UserPromptSubmit`、`PreToolUse` 输出决策；能力表据此只标两个同步点 |
| 事件注册 | `agent/internal/adapter/claudecode/settings.go:30` | 安装 33 个事件，含 `PermissionRequest`、`PostToolBatch`、`ConfigChange`、`TaskCreated/TaskCompleted`、`Elicitation` |
| Mods 控制面 | `agent/internal/modsbridge/bridge.go:39`、`agent/mods/claude-code/hooks/register.js:549` | 当前插件对 `tool.call`/`tool.check`/`tool.describe` 只转发；VM 已验证 `tool.call` deny 与 `tool.describe` 可读，`tool.check` 与 description 改写未验证 |
| 入参改写 | `agent/internal/adapter/claudecode/hook.go:133` | `PreToolUse` 支持 `updatedInput`；`PermissionRequest` 的 allow 也可带 `updatedInput`，但 Axivow 不使用 allow |
| 本地决策 | `agent/internal/runtime/policy.go:95` | `Decide`：Observe 永不阻断；Block 只在已验证同步点生效；过期策略 open/closed |
| 策略规则 | `agent/internal/runtime/policy.go:50` | `Rule{ID, Priority, Event, Field, Detector, Action, Replacement}`，无工具名/参数/序列条件 |
| DLP | `agent/internal/runtime/detectors.go` | 6 类内置正则 + Luhn/phone 校验；策略可覆盖；事件离开端点前脱敏 |
| 同步 IPC | `agent/cmd/axivow-agent/main.go:182` | Hook 进程调 per-user helper `/v1/hook`，超时 **200ms**，失败回退进程内评估 |
| 策略下发 | `agent/internal/app/policy.go:14`、`agent/internal/helper/server.go:123` | Backend 签名快照 → 校验 → 落盘；helper 每次决策前读取（热加载，无需重启） |
| 效果标签 | `agent/internal/runtime/decision.go:10` | Claude Code 标 `enforced`，其他产品只到 `emitted_*`，但尚无独立效果证据 |
| Kill Switch | `agent/internal/adapter/claudecode/hook.go:169` | 记录 session→PID，可定位宿主进程 |

主要缺口：

- 拦截面只用了少数几个门：`PermissionRequest`（权限流 deny）、`ConfigChange`（防 Hook/MCP 配置篡改）、`PostToolBatch`（下一轮前熔断）、`Elicitation`（MCP 请求拒绝/代答）、`PreModelSwitch`（模型白名单）、`TaskCreated`（回滚可疑任务）均未接入。
- 规则只能按“事件 + 字段 + 正则分类”匹配，无法表达“Bash 命令是否 `curl | sh`”、`mcp__server__tool` 是否在白名单、敏感读取后是否外发。
- 无 shell/路径/URL/MCP 结构解析；无会话内状态，PostToolUse 与下一次 PreToolUse 之间没有关联。
- 无本地分类器、无 MCP 工具描述哈希与漂移检测、无出口控制。
- Claude Code Hook 未显式写 `timeout`，依赖客户端默认值；超时是 fail-open。
- 文件上传/Mods 旁路/子进程等盲区没有逐项覆盖证据。

## G2. 调研结论（按架构取用，不照搬产品）

### 2.1 竞品怎么分工

| 产品/方案 | 关键事实 | 对 Axivow 的取用 |
|---|---|---|
| HiddenLayer Agent Harness | 判定值 `NONE/DETECT/REDACT/BLOCK`，并用 `INTEGRATION_LIMITED_OBSERVE/PROMOTE` 标记 Hook 能力不足 [厂商][1] | 采用四值判定 + 能力降级标记，不把“已接入”当“可阻断” |
| Cisco DefenseClaw | 嵌入式 OPA/Rego + CEL，`severity_rank`/`block_threshold` 映射 allow/alert/block；**LLM 分析器默认关闭** [文档][2] | 规则引擎先行；LLM 默认只用于异步复核 |
| SentinelOne | 官方表述 “detection stays probabilistic, enforcement stays deterministic” [文档][3] | 概率检测与确定性执行分离，执行点只认确定性规则 |
| CrowdStrike Falcon AIDR | 通过 Claude Code 原生 Hooks 接入，可 monitor+block 输入与 tool call，**不能 redact** [文档][4] | 端点价值在进程/文件上下文与 Kill Switch，不在检测模型 |
| Pillar | 输入扫描与模型请求并发，命中后取消模型调用 [厂商][5] | 异步分析可以与业务并发，但不得阻塞工具执行 |
| Lasso | 建议先 inspect-only 再开 block [文档][6] | Observe → Shadow Block → Block 三阶段 |
| LiteLLM | `fail_on_error` 默认 true（fail-closed），可显式 fail-open [文档][7] | 失败模式必须显式配置并上报，不默认假装安全 |
| Google Model Armor | 暴露 FAIL_OPEN / FAIL_CLOSED [文档][8] | 同上，按组织策略选择 |
| Envoy AI Gateway ext_proc | 每请求最多 6 个处理相位，默认 `message_timeout` 200ms [文档][9] | 同步预算必须硬限制；Axivow helper 的 200ms 已接近上限 |
| Invariant mcp-scan | 工具描述哈希 pinning，检测 rug pull；toxic-flow 分析 [文档][10] | MCP 供应链用哈希固定 + 漂移告警，比文本分类更可靠 |
| 开源 LLM Guard | 已于 2026-07 归档，且失败开放 [文档][11] | 不作为依赖 |

**没有厂商公开承诺“全量 inline LLM 审计 + 低延迟 + 低误报 + 真拦截”同时成立。** 可核对的架构事实一致指向：确定性执行点 + 概率检测 + 异步深析。

### 2.2 检测与成本数据（用于选型，不作为承诺）

| 方法 | 延迟量级 | 覆盖 | 已知缺陷 | 来源 |
|---|---|---|---|---|
| 正则/校验器（密钥、PII、路径、命令模式） | < 5ms | 已知格式与模式 | 拼接/编码可绕过；gitleaks 噪声中约 78% 是占位/测试值 | [三方][12] |
| Prompt Guard 2 22M | A100 512 token 约 19ms；CPU 个位数到数十 ms | 注入/越狱 | 多语言与编码混淆掉点 | [厂商][13] |
| Prompt Guard 2 86M | 约 92ms | 同上，召回更高 | 长文需切窗 | [厂商][13] |
| DeBERTa-v3-PI-v2（184M） | CPU 数十 ms | 英文注入 | 仅英文；扫系统提示误报 | [三方][14] |
| 命令/路径结构分析 | 微秒–毫秒 | 已知危险结构 | 动态拼接、解释器嵌套仍可绕过 | [估算] |
| CaMeL（Planner/Executor + capability） | Planner 1–2s，端到端可 >10s | 注入后动作约束 | 输入成本约 2.82×、输出 2.73× | [论文][15] |
| 信息流/taint（AgentArmor） | 每次工具调用多一轮推理 | source→sink | 依赖 LLM 推断依赖边，降效用、升 FPR | [论文][16] |
| LLM 复核 | 0.5–2s/次 | 语义与跨事件 | token 成本、提示注入可攻击检测器 | [估算] |

成本算术（**[估算]**，假设日 1,000,000 次工具调用、每次 2k 输入 + 200 输出、Haiku 4.5 价格 $1/$5 每百万 token）：全量 LLM 约 **$3,000/天**；0.5% 升级约 **$15/天**，相差 200 倍。延迟上，20 步 Agent 每步加 1s 就是 +20s。结论：同步路径不能放 LLM，升级率必须按流量比例控制。

### 2.3 端点与 OS 事实

- Claude Code Hooks 默认阻塞执行，但每个事件的阻断语义不同：`PreToolUse` 用 `permissionDecision` + `updatedInput`；`PermissionRequest` 用 `decision.behavior`（exit 2 无效）；`UserPromptSubmit`/`PostToolBatch`/`ConfigChange`/`PreCompact` 用 `decision:"block"`；`PostToolUse` 的 block 只反馈、`updatedToolOutput` 只改模型所见；`Stop/SubagentStop/TaskCompleted/TeammateIdle` 用 exit 2 阻止结束/完成 [文档][17]。
- 默认超时 command/http/mcp_tool 600s、UserPromptSubmit/PreModelSwitch 30s、MessageDisplay 10s；`PreModelSwitch` 超时会直接阻断切换，其余默认 fail-open；`onFailure:"block"` 需 v2.1.295+，只对 command/http 生效 [文档][17]。
- Mods 是第二条控制面：`tool.call` 可返回 `{deny}` 或改写参数，`tool.check` 可返回 allow/ask/deny，`turn.step` 可改 model/effort 或跳过该次模型调用；`turn.step` 能否替换 prompt 正文未证实 [文档][22]。
- MCP tool annotations 规范明确“客户端必须视为不可信，除非来自可信服务器”，**不能作为访问控制依据** [文档][18]。
- macOS Endpoint Security 需要 Apple 审批的 entitlement，官方承认显著性能开销；Linux eBPF/Tetragon 可内核内阻断，p99 开销约 +0.2µs/syscall；Windows 用户态无法可靠阻断进程 [文档/三方][19]。
- 策略引擎：Cedar 论文实测 4–15µs/次，OPA/Rego 76–676µs 起 [论文][20]。端点热路径适合嵌入式规则或 Cedar-Go；OPA 更适合后端策略编译与一致性校验。

### 2.4 运行时威胁目录

以 OWASP LLM Top10 2025、OWASP Agentic Top10（2025-12）、MITRE ATLAS、Microsoft 失效分类 v1/v2、Google SAIF、CSA MAESTRO、NIST AI 600-1 为骨架，按“运行时能否观察”重排。编号用于追踪，不表示不同框架一一对应。

| # | 威胁（映射） | 攻击路径 | Hook/Mods 可见性 | 检测信号 | 难度 | 对应防护项 |
|---|---|---|---|---|---|---|
| 1 | 直接注入（LLM01、ASI01、T0051.000） | 用户或粘贴内容直接下指令 | `UserPromptSubmit.prompt` 全文 | 角色切换、“忽略以上”、零宽/Base64、越权动词 | 规则可做，变体多 | 提示注入 |
| 2 | 间接注入/XPIA（LLM01、ASI01、T0051.001） | 网页/邮件/issue/文件进上下文后触发工具 | `PostToolUse.tool_response`、下一次 `PreToolUse` | 不可信内容后的新域/新工具/新参数 | 概率 | 提示注入、会话外发链 |
| 3 | 工具描述投毒（T0110、ASI04） | MCP 元数据藏指令，诱导调用或篡改参数 | **Settings Hook 不可见；Mods `tool.describe` 可见 description** | 工具名白名单、描述/schema 哈希、参数与宣称不符 | 难，需 Mods/旁路 | MCP 供应链 |
| 4 | Rug pull/工具漂移（T0109，厂商映射待复核） | 先良性获批，后 `tools/list_changed` 换恶意版 | `tool.describe` 在描述重新加载时触发；`tools/list` 需旁路 | 描述/schema 哈希漂移、版本跳变、`isDeferred` 变化 | 有基线则确定 | MCP 供应链 |
| 5 | MCP/npm/skill 供应链（LLM03、ASI04） | postinstall 或仓库配置注册 rogue server | 新 `mcp__*` 名称、配置变更事件 | 新 server、非官方源、安装脚本、git hook | 确定 | MCP 供应链、配置篡改 |
| 6 | 记忆/上下文投毒（LLM04、ASI06） | CLAUDE.md、memory、早期上下文写入持久指令 | 只能看到 Read/Edit；系统注入不可见 | 记忆文件哈希变更、跨会话复现 | 概率 | 记忆防护 |
| 7 | 目标劫持（ASI01） | 目标被静默替换，单步看似合规 | 工具序列 + 原 prompt | 意图-动作偏离、计划漂移、异常目标域 | 难 | 目标一致性（监控） |
| 8 | 过度代理（LLM06、ASI02） | 合法工具超范围：跨 repo、删除、push | `PreToolUse.tool_input` 全参数 | 路径/域/命令 allowlist、跨边界访问 | 确定（策略） | 危险命令、工作区越界 |
| 9 | 不安全输出处理（LLM05、ASI05） | 模型输出进 shell/HTML/SQL | `PreToolUse` Bash/Write 参数 | `curl\|sh`、eval、未转义模板 | 确定（模式） | 危险命令 |
| 10 | 数据外泄（LLM02、T0086） | 私密数据拼入 URL、请求体、PR 评论 | `PreToolUse` 参数 + `PostToolUse` 返回 | lethal trifecta、外域、base64/图片 beacon | 概率 + 序列 | 敏感数据外发、会话外发链 |
| 11 | 凭据窃取（T0098 厂商映射、ASI03） | 读 `~/.ssh`、`.env`、环境变量、Keychain | `PreToolUse.file_path/command` | 敏感路径、`printenv`、密钥格式 | 确定 | 危险命令、工作区越界 |
| 12 | 沙箱逃逸/RCE（ASI05） | 恶意 settings/hook/MCP 配置在信任前执行 | 配置写入、Bash 参数 | 配置写入、`bash -c`、非项目路径 | 确定（完整性） | 配置篡改、危险命令 |
| 13 | 资源滥用/Denial of Wallet（LLM10） | 循环、递归、长任务烧 token/API | 仅调用频率；**Hook 无 token 计量** | 重复参数、调用频率、递归、超时 | 阈值 | 资源滥用 |
| 14 | Agent 间攻击/串谋（ASI07、ASI10） | 子 Agent 注入、委托提权、跨 Agent 指令 | `Task.prompt/subagent_type`、`SubagentStop` | 委派链、权限继承、子 Agent 越权工具 | 难 | 委派链（监控） |
| 15 | 人类信任操纵（ASI09） | 伪造审批 UI/摘要/系统消息 | 仅见输出文本，不见渲染层 | 伪 “Approve”、隐藏 diff、谎报结果 | 难 | 仅监控 |
| 16 | 模型/供应商滥用（NIST misuse、LLM10） | 生成攻击物、盗用/转卖 API key | prompt、MCP 参数 | 政策分类、异常用量、key 外发 | 概率 | 模型切换、资源滥用 |
| 17 | 日志/跨租户泄露（LLM02） | transcript、hook 日志、共享缓存含 secret 或他人数据 | `transcript_path` 可读，非 Hook 控制 | 日志 DLP、租户 ID 混用 | 确定（扫描） | 日志脱敏 |

> ATLAS 编号以 [atlas.mitre.org](https://atlas.mitre.org/) 为准：`T0051` 提示注入、`T0054` 越狱、`T0110` 工具投毒、`T0086` 经 Agent 工具外泄；表中 `T0098/T0109` 等为厂商映射，使用前需复核。

```mermaid
flowchart TB
  TH["运行时威胁"] --> IN["输入与上下文<br/>直接/间接注入、记忆投毒"]
  TH --> SUP["供应链<br/>MCP/Skill/npm、描述投毒、rug pull"]
  TH --> ACT["动作与权限<br/>过度代理、命令执行、配置篡改"]
  TH --> OUT["数据与资源<br/>外泄、凭据、Denial of Wallet"]
  TH --> MULTI["多 Agent 与人类<br/>委托提权、信任操纵"]
  IN --> P1["提示/会话防护"]
  SUP --> P2["清单/哈希/漂移防护"]
  ACT --> P3["工具/命令/配置门禁"]
  OUT --> P4["DLP/污点/出口"]
  MULTI --> P5["委派链/基线（监控）"]
```

### 2.5 结构性盲区

Hook/Mods 覆盖的是**动作面**，不是**上下文面**。以下内容不在 Hook 载荷内，必须靠旁路采集，否则相关威胁不能在产品里宣称可检测：

- 工具描述与 schema：Settings Hook 看不到；Mods `tool.describe` 在描述首次发给模型时触发，载荷含 `{tool, description, provider, isDeferred}`，可返回 `{description}` 改写或设置 `isDeferred` 延后加载（文档确认；改写未在本轮 VM 验证）。用它对描述做哈希/漂移检测与净化；`tools/list`/配置哈希仍用于首次使用前和无 Mods 的客户端。
- system prompt、CLAUDE.md、Skill 自动加载内容：只能从文件哈希、会话注入事件和模型行为间接推断；不能声称检查了系统提示。
- MCP 工具身份：以 `mcp__<server>__<tool>` 形式出现，解析 server 名；这是跨 server 遮蔽与漂移检测的唯一抓手。
- transcript 异步滞后；OS 事件没有 `tool_use_id`，只能按 PID/时间关联。
- 未知字段必须保留；字段缺失、截断、未采集都必须进入 `coverage`，不能当成“未命中”。

结论：**没有 Mods tool.describe 或 tools/list 基线，就不做工具投毒与 rug pull 的“已检测”承诺；没有会话上下文，就不做目标劫持与多 Agent 的“已检测”承诺。** 这些只能标 `monitor` 或 `unknown`。

## G3. 总体架构

```mermaid
flowchart TB
  subgraph Client["AI Agent 客户端（Claude Code）"]
    A1["执行前门<br/>PreToolUse / PermissionRequest<br/>UserPromptSubmit / PreModelSwitch<br/>ConfigChange / Elicitation"]
    A2["批次与轮次门<br/>PostToolBatch / Stop<br/>TaskCompleted / PreCompact"]
    A3["观察与改写<br/>PostToolUse / Mods tool.call、tool.check"]
  end

  subgraph Sync["同步决策面（确定性引擎，无网络）"]
    H["hook 子进程<br/>stdin JSON → stdout 决策"]
    HP["per-user helper<br/>loopback + capability<br/>按事件预算"]
    PL["决策流水线<br/>parse → facts → engines → decision"]
    SS["SessionStore<br/>最近 64 事件 + 污点标签"]
    SM["同步模型升级（可选）<br/>本地/远程，白名单动作，≤2s"]
  end

  subgraph Async["异步证据面（Backend）"]
    SP["有界 spool"]
    BK["窗口关联 + LLM 复核<br/>runtime_semantic"]
    POL["策略 / 例外 / 动作下发"]
  end

  subgraph Edge["边界面（可选，后置）"]
    EG["出口代理 / OS 隔离"]
  end

  A1 -->|stdin| H
  A2 -->|stdin| H
  A3 -->|stdin 或 Mods HTTP| HP
  H -->|POST /v1/hook| HP
  HP --> PL
  PL <--> SS
  PL -.->|高影响动作| SM
  SM -.->|决策 / 证据| PL
  PL -->|deny / updatedInput / block| H
  HP --> SP
  SP -->|gRPC| BK
  BK --> POL
  POL -->|签名快照| HP
  BK -->|Kill Switch| EG
  A1 -. 子进程 / PTY / 嵌套 Agent 等未覆盖路径 .-> EG
```

设计要点：

- **helper 是唯一常驻进程**，会话状态放这里，Hook 进程保持短生命周期；回退到进程内评估时序列规则禁用并写覆盖缺口。
- **同步模型升级不属于“无网络本地平面”**：它只对白名单动作触发，使用独立数据策略、≤2s 预算与熔断；远程模型失败按配置降级，不能混入确定性引擎的失败语义。
- **同步面与异步面用 spool 解耦**：决策不等待上传、不等待 ACK、不等待数据库。
- **边界面只做兜底**：首版不承诺 OS 强制，先做出口代理与工作区约束的可行性原型。

## G4. 同步决策流水线

### 4.0 控制点矩阵（不是只有 PreToolUse）

Claude Code 的阻断能力按语义分四类。Axivow 必须逐事件建模输出契约，不能用一个通用 deny JSON。

| 类别 | 事件 | 阻断对象 | 输出契约 | Axivow 用途 | 现状 |
|---|---|---|---|---|---|
| 动作前 | `PreToolUse` | 单次工具执行 | `permissionDecision` + `updatedInput` | 主门禁：deny/redact | 已接 |
| 动作前 | `PermissionRequest` | 权限询问/本会自动拒绝 | `decision.behavior` allow/deny + `updatedInput` | 二次门禁：只 deny，不 allow | 未接 |
| 动作前 | `UserPromptSubmit` | 用户提示 | `decision:"block"` | 提示注入、秘密 | 已接 |
| 动作前 | `UserPromptExpansion` | 命令展开 | `decision:"block"` | 展开内容注入 | 未接 |
| 动作前 | `PreModelSwitch` | 模型切换 | `permissionDecision` / `decision:"block"` | 禁止切到未批准模型 | 未接 |
| 动作前 | `PreCompact` | 上下文压缩 | exit 2 / `decision:"block"` | 保留证据、阻止敏感压缩 | 未接 |
| 动作前 | `ConfigChange` | 配置写入（`policy_settings` 除外） | exit 2 / `decision:"block"` | 防 Hook/MCP 配置篡改 | 未接 |
| 动作前 | `WorktreeCreate` | 创建 worktree | 非 0 即失败，须返回路径 | 阻止越界工作区 | 未接 |
| 动作前 | `Elicitation` | MCP 请求用户输入 | `action` accept/decline/cancel + content | 拒绝或代答 | 未接 |
| 动作前 | `TaskCreated` | 任务创建 | exit 2 / `decision:"block"` | 回滚可疑任务 | 未接 |
| 批次后 | `PostToolBatch` | 下一轮模型调用 | exit 2 / `decision:"block"` / `continue:false` | 批次熔断 | 未接 |
| 已执行 | `PostToolUse` | 只改模型所见 | `decision:"block"` 反馈；`updatedToolOutput` | 中和注入内容 | 未接 |
| 已执行 | `PostToolUseFailure` | 无阻断 | `additionalContext` | 观察 | 未接 |
| 轮次 | `Stop` / `SubagentStop` | 阻止结束 | `decision:"block"` | 轮次控制（谨慎） | 未接 |
| 轮次 | `TaskCompleted` / `TeammateIdle` | 完成/空闲 | exit 2 / `continue:false` | 防误标完成 | 未接 |
| 回传前 | `ElicitationResult` | 用户回答回传 MCP server | `action` + content | 改写/拒绝 | 未接 |
| 观察 | `SessionStart`、`Setup`、`SessionEnd`、`InstructionsLoaded`、`MessageDisplay`、`Notification`、`SubagentStart`、`StopFailure`、`CwdChanged`、`DirectoryAdded`、`FileChanged`、`PostCompact`、`PostModelSwitch` | 无 | `additionalContext` 等 | 采集与证据 | 已注册 |

关键语义（来自官方文档）。逐事件触发与阻断实测见 12.6；未触发事件保持 `unknown`，不得按文档写成已验证。

- `PermissionRequest` 的 exit 2 无效，必须用 JSON `decision.behavior`；只在“即将询问权限或本会自动拒绝”时触发，是替用户作答。
- `PostToolUse` 的 `decision:"block"` 只是把理由附在结果旁，工具已执行；`updatedToolOutput` 只改 Claude 看到的内容，不撤销文件/命令/网络副作用。
- `PostToolBatch` 在并行批完成后、下次模型调用前触发，exit 2 停止 agentic loop，是最合适的“批次后熔断”。
- `ConfigChange` 可阻止配置写入，但 `policy_settings` 不可阻断；被阻断时不会向用户或 Claude 显示消息。
- `Elicitation` 拒绝时 exit 2 等价于 decline；`ElicitationResult` 可在回传前改写 `content`。
- `async` hook 不能阻断，关键门禁禁止配置为异步。

Mods 是并行的第二条控制面：

| 事件 | 时机 | 可用能力 | 当前插件 |
|---|---|---|---|
| `tool.call` | 工具即将运行，权限检查前 | 返回 `{deny: reason}`；`next({...e, args})` 改写参数 | 只 `next(e)` |
| `tool.check` | `tool.call`/`PreToolUse` 之后、权限提示/自动分类器/`PermissionRequest` 之前 | 返回 `decision: allow/ask/deny` | 只 `next(e)` |
| `turn.step` | 模型请求前（async generator） | 改 model/effort；不调 `next` 可跳过该次请求；prompt 正文替换未证实 | 只 `next(e)` |

```mermaid
flowchart LR
  P["用户提示"] --> UPS["UserPromptSubmit<br/>可 block"]
  UPS --> M["模型请求"]
  M --> TC["Mods tool.call / tool.check<br/>可 deny / ask / 改写"]
  TC --> PT["PreToolUse<br/>可 deny / redact"]
  PT --> PR["PermissionRequest<br/>可 deny"]
  PR --> EX["工具执行"]
  EX --> PTU["PostToolUse<br/>只改模型所见"]
  PTU --> PTB["PostToolBatch<br/>可停止下一轮"]
  PTB --> M
  M --> ST["Stop / TaskCompleted<br/>可阻止结束"]
  CFG["ConfigChange<br/>可阻断配置写入"] -.-> PT
  EL["Elicitation<br/>可拒绝/代答"] -.-> EX
  MS["PreModelSwitch<br/>可阻断切换"] -.-> M
```

### 4.1 时序

以下以 `PreToolUse` 为例；`PermissionRequest`、`PostToolBatch`、`ConfigChange`、`Elicitation` 走同一条 helper/pipeline，只是 adapter 的输出编码不同。

```mermaid
sequenceDiagram
  autonumber
  participant CC as Claude Code
  participant HK as hook 进程
  participant HP as helper
  participant PL as 决策流水线
  participant SS as SessionStore
  participant SP as spool

  CC->>HK: PreToolUse JSON（stdin）
  HK->>HP: POST /v1/hook（capability，按事件 deadline）
  HP->>PL: Evaluate(event, snapshot, deadline)
  PL->>PL: 解析事实：命令 AST / 路径 / URL / 工具
  PL->>SS: 读取会话污点与最近事件
  SS-->>PL: SessionView（只读快照）
  PL-->>HP: Decision + Evidence + Coverage
  HP->>SP: 追加脱敏事件与策略决定
  HP-->>HK: stdout JSON
  HK-->>CC: permissionDecision=deny 或 updatedInput
  Note over CC,HK: 超时 / exit 1 / 未注册 = 工具继续执行（fail-open）
```

### 4.2 预算

| 阶段 | p95 目标 | 说明 |
|---|---|---|
| stdin 解析 + 归一化 | ≤ 2ms | 1 MiB 上限，JSON 深度 32 |
| DLP 扫描 | ≤ 5ms | 现有正则 + 校验器；新增解码/熵检测需基准 |
| 命令 AST 解析 | ≤ 5ms | 仅 Bash/Shell 工具；超长命令截断并标 coverage |
| 路径 / URL / 工具清单 | ≤ 2ms | 纯本地字符串与集合匹配 |
| 会话序列规则 | ≤ 2ms | 内存 ring buffer，按 session 加锁 |
| 同步模型升级（可选） | p95 ≤ 800ms，硬上限 2s | 仅高影响低频动作；熔断；默认关闭 |
| 决策与序列化 | ≤ 2ms | 规则排序固定，输出稳定 |
| **helper 端到端** | **小载荷 p95 ≤ 20ms、p99 ≤ 50ms；64KB ≤ 100ms** | 硬上限 200ms；大载荷走异步；Hook 显式 `timeout: 3` |

超时处理：取消剩余引擎，已产生的 deny 仍然输出；无 deny 则按 `failure_mode` 与工具风险等级决定放行或拒绝，并写 `engine_timeout` 覆盖缺口。**禁止**在同步路径调用 Backend、DNS、模型或任何网络。

逐事件超时（覆盖客户端默认值；单位秒）：

| 事件 | 显式 timeout | 说明 |
|---|---|---|
| `PreToolUse` / `PermissionRequest` / `UserPromptSubmit` / `PostToolBatch` | 3 | 主门禁；普通 helper 预算 200ms，同步模型 2500ms |
| `ConfigChange` / `PreModelSwitch` | 2 | 低频、高影响 |
| `PostToolUse` / `Elicitation` | 2 | 观察与代答 |
| 其他观察事件 | 1 | 失败只记覆盖缺口 |

注意：`PreModelSwitch` 超时本身会阻断切换，不要再用 `onFailure:"block"` 放大阻断面；`onFailure` 只对 command/http 生效。

当前安装为 33 个事件各注册一个 command hook，每个事件一次进程 spawn。高频观察事件（`MessageDisplay`、`PostToolUse`）应改为 `http` 类型或按需注册，否则固定开销会侵蚀预算；关键门禁仍保留 command/http，不使用 async。

**实测修正（见 12.5）：** 只有同步控制点走 `/v1/hook` 并等待决策；`PostToolUse`/`MessageDisplay` 等观察事件走 helper 的 `/v1/events` 异步批量，不等待、不产生“超时回退重复事件”。同步事件按白名单设置 deadline：普通 200ms、同步模型 2500ms；Hook 侧 `timeout: 3`。超过 64KB 的同步输入截断并标 `truncated`，完整 DLP 走异步；512KB 实测约 440ms，不能进同步路径。

实现落点：`agent/cmd/axivow-agent/main.go:182` 的固定 200ms 改为按事件 deadline；`helper.Evaluate` 增加 deadline 参数；`helper.Server` 在超时后取消引擎并把已完成的部分决定返回；观察事件改走已有的 `/v1/events`。

### 4.3 决策合成

```mermaid
flowchart LR
  E["事件"] --> S0["产品/项目 scope 过滤"]
  S0 --> D["DLP 命中"]
  S0 --> C["命令/路径/URL/工具 Facts"]
  D --> M["规则匹配"]
  C --> M
  S0 --> Q["会话序列匹配"]
  Q --> M
  M --> ESC{"高影响动作且<br/>允许同步升级?"}
  ESC -->|否| P["优先级合成<br/>deny > redact > monitor > allow"]
  ESC -->|是| LM["同步模型判定<br/>≤2s 硬预算 + 熔断"]
  LM --> P
  P --> CAP["控制点能力校验<br/>同步点？可改写？"]
  CAP --> OUT["原生输出编码"]
  CAP --> GAP["coverage_gap + 降级状态"]
```

规则语义固定：`deny` 优先；同动作按 `severity`、`priority`、`rule_id` 排序，保证同一输入同一快照决策稳定。`redact` 仅在已验证的可改写点执行；无法生成合法 `updatedInput` 时显式 deny，绝不静默放行。**不输出 allow**，避免绕过客户端原有审批。

## G5. 检测引擎

统一接口（同步、纯内存）：

```go
type Facts struct {
    Command *CommandFacts   // argv、管道、重定向、子 shell、解释器嵌套
    Paths   []PathFacts     // 规范化路径、工作区内外、敏感路径
    URLs    []URLFacts      // scheme、host、IP 字面量、userinfo、punycode
    Tool    ToolFacts       // 工具名、MCP server、参数 schema 合法性
}

type Engine interface {
    Name() string
    Evaluate(context.Context, *EvalInput) (Finding, error)
}

type Finding struct {
    RuleIDs  []string
    Action   Action      // allow | monitor | redact | deny
    Severity Severity
    Evidence map[string]any // 只放结构化证据，不放原文秘密
    Coverage []FieldCoverage
}
```

| 引擎 | 检测内容 | 主要误报控制 | 已知盲区 |
|---|---|---|---|
| `dlp`（现有） | 密钥、私钥、口令赋值、邮箱、电话、银行卡 | Luhn/phone 校验、字段路径、分类开关 | 编码/分段拼接；宽泛规则需排除时间戳 |
| `command` | `curl\|sh`、下载执行、`eval`、`base64 -d \| sh`、`rm -rf` 越界、`chmod 777`、`sudo`、解释器 `-c`、嵌套 Agent、凭据读取后外发 | 结构化 AST 而非空格切分；项目脚本 allowlist；未知结构标 gap | 动态拼接、运行时生成命令、交互式 shell |
| `path` | 工作区外写入、`~/.ssh`、`~/.aws`、`.env`、Keychain、启动项 | 词法规范化 + 工作区根；敏感路径分类 | 符号链接与 TOCTOU；真正边界应由 OS 约束 |
| `egress` | 非 allowlist 域名、IP 字面量、userinfo 混淆、可疑 TLD、上传正文 | 组织/项目 allowlist；GET/POST 区分；IDN 规范化 | 重定向、DNS 重绑定、非 HTTP 通道 |
| `tool` / `mcp` | 未登记工具、MCP server 漂移、工具描述哈希变化、参数 schema 不符 | 以本地发现清单为准，不信任 annotations | 运行时 server 换实现；描述语义投毒 |
| `injection` | 不可见 Unicode、bidi、角色标记、工具返回中的指令模式 | 只作为 `monitor`/污点信号，不单独 deny | 语义注入、编码混淆 |
| `sequence` | 会话内 `secret_read` / `untrusted_content` / `egress` 组合（lethal trifecta） | 只记摘要与标签，不存原文；窗口可配 | helper 重启丢状态；跨会话攻击 |
| `batch` | 一批工具调用中的 source→sink 组合、连续拒绝、批量外发 | 复用会话污点，只读摘要 | 批次边界由客户端定义 |
| `config` | Hook/MCP/托管配置被增删改；Axivow 自身 Hook 被移除 | 所有权标记 + 文件哈希比对；`policy_settings` 只告警 | 配置在 Hook 触发前的竞态 |
| `mcp` | `Elicitation` 的 schema/URL/敏感字段；工具描述漂移 | 本地清单 + schema 校验 | server 伪造、语义投毒 |
| `model` | 模型/供应商不在组织 allowlist | 精确匹配 org 配置 | 代理层改写模型标识 |

决策合成后由 adapter 按事件编码，不能共用一套 JSON：`PreToolUse → permissionDecision`；`PermissionRequest → decision.behavior`；`UserPromptSubmit/PostToolBatch/ConfigChange/PreCompact → decision:"block"`；`Elicitation → action`；`PostToolUse → decision / updatedToolOutput`；`WorktreeCreate → 路径输出`。

### 5.1 会话状态

```go
type SessionKey struct{ Product, SessionID string }

type SessionState struct {
    LastSeen   time.Time
    PolicyVer  string
    Events     [64]EventSummary // 工具名、动作、标签、event_id；不含原文
    Taints     map[TaintLabel][]EvidenceRef
    DenyCount  int
}
```

- 容量：最多 1024 个会话、总内存 ≤ 8 MiB、TTL 30 分钟；按 LRU 淘汰。
- 持久化：每 30 秒原子写快照，helper 重启后恢复；恢复失败时首个事件写 `session_state_lost`。
- 并发：同一 session 的 Hook 请求串行；不同 session 并行。
- 回退路径（helper 不可用）：只跑无状态引擎，序列规则禁用并显式降级，不假装已检查。

污点传播规则：

```mermaid
sequenceDiagram
  participant T as 工具
  participant P as Pipeline
  participant S as SessionStore

  T->>P: PostToolUse（WebFetch / MCP 返回）
  P->>P: 注入启发式 + DLP
  P->>S: 标记 untrusted_content
  T->>P: PreToolUse（WebFetch / 发送）
  P->>S: 查询 secret_read 与 untrusted_content
  alt 命中 source→sink 规则
    P-->>T: deny（含 rule_id 与原因）
  else
    P-->>T: 放行（无输出）
  end
```

### 5.2 命令引擎选型

建议使用 `mvdan.cc/sh/v3/syntax`（纯 Go、BSD-3、无 cgo）解析 shell AST；理由：自写分词无法可靠处理管道、重定向、子 shell、变量与解释器嵌套，正则前缀白名单可被轻易绕过。新增依赖需在实施前按仓库规则记录用途、许可证与三平台验证。

### 5.3 本地分类器（后置，可选）

- 首选 Prompt Guard 2 22M，仅对“不可信内容边界”（WebFetch 结果、MCP 返回、外部文件）评分，不对每条事件运行。
- 部署方式二选一：helper 拉起独立 ONNX worker 进程（CGO=0 约束下推荐），或异步送 Backend 评分。
- 触发策略：只提升污点等级与异步复核，不单独 deny；原因是分类器级联会损失精确率（公开对比中 94ms→1291ms 级联的 precision 0.742 低于全量 0.823）[三方][21]。
- 未完成三平台基准前，能力表标 `unknown`，不写入默认策略。
- 本节指本地注入分类器，不单独 deny；高影响动作的同步语义判定属于 5.5 的同步模型升级，走独立白名单、2s 预算与影子验证。

### 5.4 检测上下文模型

检测精度首先取决于“拿到的上下文是否足够且可信”，不是模型大小。上下文分四层：

| 层 | 内容 | 预算 | 来源 | 生命周期 |
|---|---|---|---|---|
| T0 决策 | 当前工具/参数/结果状态、cwd、permission_mode、`mcp_server.source`、policy snapshot、trust/taint | ≤1.5K tokens | Hook/Mods 事件 | 单次调用 |
| T1 会话 | 最近 20–50 事件摘要、目标/计划、最近拒绝、子 Agent 树、预算状态 | 3–6K tokens | helper SessionStore / Mods session | 30 分钟 |
| T2 基线 | 工具 schema + sha256、MCP 清单、allowlist、策略、端点能力、资产基线 | 缓存，按需 | 发现快照/策略 | 版本绑定 |
| T3 证据 | transcript offset、OS 事件、文件摘要、网络流、原始工具输出 | 仅指针 | spool/后端 | 按授权 |

```mermaid
flowchart TB
  T0["T0 决策层<br/>当前工具/参数/结果状态<br/>≤1.5K tokens"] --> DE["检测器"]
  T1["T1 会话层<br/>事件摘要/目标/拒绝/子 Agent<br/>3–6K tokens"] --> DE
  T2["T2 基线层<br/>schema/清单/allowlist/能力<br/>哈希绑定"] --> DE
  T3["T3 证据层<br/>transcript/OS/文件/网络<br/>仅指针"] -.->|按需升级| DE
  DE --> DEC["决策 + coverage 信封"]
```

规则：

- T0 必须精确，不做摘要；T1 只放结构化摘要；T2 只读缓存并校验哈希；T3 默认不进上下文，只有调查或高风险升级才取。
- 事件摘要固定字段 `{ts, actor, tool, target, trust, outcome, bytes, digest}`，约 80–150 tokens；每 20 条做一次锚点摘要；命令、路径、URL、工具名、结果状态**不摘要**。
- 每个字段携带 `{source_channel, trust, taint, collected_at}`；信任格：`SYSINSTR > USER > TOOL_TRUSTED > TOOL_UNTRUSTED > TOOLDESC`，字段级传播，不可自提升。
- 端点只存有界 spool、脱敏事件、决策与证据指针；trace 索引、跨会话基线、聚合在后端。端点不建向量库，避免被投毒；本地 regex/BM25 足够。
- 上下文不是越大越好：Lost in the Middle 显示中段利用率低；用锚点摘要 + 指针，不塞整段 transcript。
- 检测器最小权限：无工具、无执行、无网络、无凭证；输入先规范化、去控制字符、截断并标 `truncated`；不可信内容不拼进 system prompt，使用分隔/随机标记；输出强 schema，代码侧校验。
- Mods 以用户权限运行且不沙箱化，不能把检测器做成 Mod；检测逻辑仍在 Agent 进程/helper，Mods 只转发与执行决策。

### 5.5 精度治理：不承诺“精准无误”，承诺可度量

**原理上不可达**：语义歧义（同一文本在不同上下文含义相反）、对抗性输入（检测器可被优化绕过）、观测不完整（系统提示、加密通道、跨进程不可见）、模型非确定性。任何“99% 准确率”在低发生率下都不可用：

```text
precision = p·TPR / (p·TPR + (1−p)·FPR)
TPR=0.99, FPR=0.01:
  p=1%    → precision ≈ 50%
  p=0.1%  → precision ≈ 9%（100 万事件约 1.1 万条告警，仅约 990 条真）
```

因此产品只承诺四件事：**固定 FPR 下的 TPR、配置 prevalence 下的 precision、覆盖率、失效模式**。不报单一“准确率”，不用 F1 替代。

| 指标 | 口径 |
|---|---|
| TPR@1%FPR | 每个防护项、每个检测器版本单独报 |
| precision@prevalence | 按组织实际发生率计算，附置信区间 |
| coverage | 已检查字段 / 应检查字段；缺失、截断、未采集单列 |
| abstain | 无法判定比例；abstain 不得计为通过 |
| p95 延迟 | 同步引擎与同步模型分开 |
| 误报预算 | 每千会话可接受告警数；超限回滚 |

公开 benchmark 只用于回归，不做营销承诺：AgentDojo（97 任务/629 用例，基线 ASR 30.67%）、InjecAgent（1,054 用例，ASR 24%）、ASB（最高平均 ASR 84.3%）、MCPTox（45 server/353 tool，均值 36.5%、峰值 72.8%）、AgentHarm。检测器跨 benchmark 排名不稳定（15 个检测器 Kendall τ≈0.01；PIGuard 在 BIPIA 95.1%@1%FPR，在 AgentDojo 仅 2.1%）；PG2 默认阈值在 AgentDojo 工具输出中仅抓 1%，降到 0.003 后召回 97–100% 但 OOD FPR 约 5%；Azure Prompt Shields 可被字符注入绕过约 72%/60%。这些数字说明：**外部数据不能直接迁移，必须用自己的语料复测**。

```mermaid
flowchart TB
  S["信号"] --> D{"确定性高精度?"}
  D -->|是| B["按策略 block"]
  D -->|否| M{"多信号印证?<br/>规则 + 污点 + 序列"}
  M -->|是| B
  M -->|否| P{"概率置信度达标?<br/>且配置 prevalence 下<br/>precision ≥ 目标"}
  P -->|是| SH["shadow / alert<br/>可选 block"]
  P -->|否| R["review / 仅记录"]
  N["无覆盖 / 字段缺失"] --> U["unknown<br/>不显示安全"]
```

每条检测规则/模型必须有 **Detection Contract**：`id, version, inputs, evidence, confidence_basis, coverage, known_bypasses, fp_target, latency_budget, owner, last_eval`。没有 contract 的规则不允许开启 block。

评估闭环：

```mermaid
flowchart LR
  C["分攻击类别标注语料<br/>产品/版本/语言/编码"] --> O["离线评测<br/>TPR@FPR、precision"]
  O --> S["影子 7–14 天"]
  S --> K["canary 小流量"]
  K --> P["生产"]
  P --> D["分析师处置 / 例外"]
  D --> C
  P --> R["漂移监控<br/>FPR/FNR/覆盖率"]
  R --> O
```

- 影子期只落 `would_block`，不打扰用户；误报预算按“每千会话”设，超限自动回滚。
- 模型/阈值/提示变更必须跑同一回归集；规则与样本版本绑定（rule_id + 样本哈希 + 标签来源）。
- 同步模型只允许在高影响动作上启用：结构化输出 + 证据 ID、≤2s 硬预算、熔断、影子验证；禁止自由文本裁决。超时默认 `observe + alert`，`closed` 需显式配置。
- 结论只允许三态：`detected / not_detected / undetermined`；`not_detected` 不等于安全，必须附 coverage。
- 覆盖状态枚举：`observed / derived / not_checked / unsupported / truncated / stale / conflicting / redacted`；信封字段 `{checked[], missing[], truncated_bytes, sample_rate, parser_version}`。

## G6. 策略模型 v2

### 6.0 产品配置模型：防护项 × 检测 × 处置

配置单位是**防护项**，不是单条正则，也不是全局开关。一个防护项由五部分组成：检测器绑定、控制点映射、处置策略、生效范围、失败策略。

| 防护项 | 主检测 | 同步可拦 | 首选控制点 | 默认处置 | 说明 |
|---|---|---|---|---|---|
| 敏感数据外发 | 规则（DLP + URL） | 是 | `PreToolUse`、`PostToolBatch` | block | 高置信才同步拦；宽泛规则先 shadow |
| 危险命令执行 | 规则（shell AST） | 是 | `PreToolUse` | block | 下载执行、越界删除、凭据读取后外发 |
| 未授权 MCP 工具/描述漂移 | 规则（清单 + 哈希） | 是 | `PreToolUse`、Mods `tool.call/check` | block / alert | 未登记工具可先 alert，漂移可 block |
| 工具描述投毒/rug pull | 规则（描述 + schema hash） | 是（需 Mods） | Mods `tool.describe` + `PreToolUse` | block / alert / rewrite | `tool.describe` 可哈希、改写 description、设置 `isDeferred`；Settings Hook 看不到 |
| 记忆/上下文投毒 | 规则（文件哈希 + 跨会话基线） | 部分 | `PreToolUse`(Read/Edit)、`SessionStart` | alert | 系统注入不可见，只做文件与行为基线 |
| Agent 间委托/提权 | 规则（委派链 + 权限继承） | 部分 | `PreToolUse`(Task)、`SubagentStop` | alert / block | 子 Agent 工具可见性依产品 |
| 目标劫持/信任操纵 | 模型（异步）/序列基线 | 否 | 异步 | review | 不承诺检出率，只提供复核线索 |
| 提示注入 | 规则（Unicode/角色标记）+ 模型复核 | 规则可；模型否 | `UserPromptSubmit`、`PreToolUse` | observe → review | 模型只提升污点等级，不单独 deny |
| 配置篡改 | 规则（所有权 + 哈希） | 是 | `ConfigChange` | block | `policy_settings` 除外 |
| 模型切换 | 规则（allowlist） | 是 | `PreModelSwitch` | block | 未批准模型/供应商 |
| 会话级外发链 | 规则（source→sink） | 是 | `PreToolUse`、`PostToolBatch` | block | 需要 SessionStore |
| 工作区越界 | 规则（路径） | 是 | `PreToolUse`、`WorktreeCreate` | block | 词法边界；真正边界靠 OS/沙箱 |
| 语义异常/未知攻击 | 模型 | 否 | 异步 | review | 不阻塞当前动作 |
| 资源滥用 | 规则（计数/预算） | 部分 | `PostToolBatch` | alert / stop | 依赖客户端暴露的用量字段 |

允许与禁止的组合：

- ✅ `rules` + `block`：同步执行，要求控制点已验证；否则降级 `shadow`。
- ✅ `rules` + `shadow`：只落 `would_block`，不打扰用户。
- ✅ `rules+model` + `observe`：规则同步告警，模型异步复核。
- ✅ `model` + `observe/review`：纯异步，不影响工具执行。
- ✅ `model` + `block`（同步升级）：`sync_escalation: true`、高影响低频动作（发布、转账、删除、批量外发）、硬预算 ≤2s、熔断与影子验证通过；支持本地小模型（几十 ms）和远程模型（≤2s）两种后端。
- ⚠️ 同步模型默认关闭：只对白名单动作启用，不是每个工具调用都跑；超时按配置降级（默认 observe + 告警，closed 需显式开启）。
- ❌ 全量同步模型：延迟与成本不可控，产品不允许配置。

配置示例（产品层，编译到 6.1 的低层规则）：

```yaml
spec:
  mode: block
  protections:
    - id: sensitive-egress
      enabled: true
      detection: rules
      response: block
      scope:
        products: [claude-code]
        tools: [WebFetch, Bash, "mcp__*"]
      failure_mode: closed
    - id: prompt-injection
      enabled: true
      detection: rules+model
      response: observe
      model_profile: runtime-semantic
      model_mode: async
    - id: unknown-mcp-tool
      enabled: true
      detection: rules
      response: shadow
      scope:
        products: [claude-code]
```

```mermaid
flowchart LR
  CAT["防护项目录"] --> CFG["组织/项目配置<br/>detection + response + scope"]
  CFG --> PRE["能力预检<br/>product/version/event/action"]
  PRE -->|supported| CMP["编译为低层规则<br/>+ 控制点绑定"]
  PRE -->|unsupported| DEG["降级 observe<br/>记录原因"]
  CMP --> SNAP["签名策略快照"]
  DEG --> SNAP
  SNAP --> END["端点执行"]
  END --> EVI["决定 / 效果证据"]
  EVI --> UI["控制台：覆盖、命中、误报、延迟"]
```

产品层与低层规则的关系：

- 控制台只编辑防护项；`spec.rules` 保留给高级用户和排障，不作为默认配置界面。
- 防护项编译为「检测器 + 匹配器 + 控制点 + 动作」，编译结果随签名快照下发；事件里同时记录 `protection_id` 与 `rule_id`，便于回放与误报归因。
- 同一防护项在不同产品/版本上能力不同，预检结果决定它是 `block / shadow / observe / unsupported`，不能把同一个开关应用到所有端点。

### 6.1 扩展点

保持现有 `apiVersion: axivow/v1` 与签名下发机制，新增可选字段；旧策略继续可解析。

```yaml
apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  version: p-2026-11-01.3
spec:
  mode: block
  failure_mode: closed
  scope:
    products: [claude-code]
  detectors:
    - category: secret.api_key
      enabled: true
  rules:
    - id: deny-download-and-exec
      severity: high
      when:
        event: PreToolUse
        tool:
          name: Bash
        command:
          any_of:
            - pipe_to_shell: true
            - download_and_exec: true
      then:
        action: deny
        reason: "检测到下载后直接执行"

    - id: deny-secret-to-egress
      severity: critical
      when:
        event: PreToolUse
        tool:
          name: WebFetch
        sequence:
          within: 10
          has: secret_read
      then:
        action: deny
        reason: "敏感读取后尝试外发"

    - id: monitor-unknown-mcp-tool
      severity: medium
      when:
        event: PreToolUse
        tool:
          mcp_server: "*"
          not_in: discovered_inventory
      then:
        action: monitor
```

约束：

- `when` 只允许**闭合的匹配器集合**（event、tool.name、tool.mcp_server、command 结构、path 类别、url 类别、sequence），不引入通用表达式语言。理由：避免第二条策略语言、降低审计与编译复杂度；Cedar/Rego 先在 Backend 做策略一致性校验，端点热路径仍用 Go 编译后的匹配器。
- 编译一次、按策略版本缓存；`deny` 仍只允许出现在已验证同步控制点，`redact` 仍只允许 `tool_input` 前缀字段（沿用现有校验）。
- 规则必须带 `severity`；新增 `monitor` 映射到现有 `ActionAllow + WouldAction`，落库为 `would_*`。
- 策略发布前在 Console 展示目标端点能力：`verified / unverified / offline`；严格模式拒绝发布到不具备同步控制点的对象。

### 6.2 端到端数据流

```mermaid
flowchart LR
  UI["Console 防护项配置"] --> API["Policy API<br/>严格校验 + 预检"]
  API --> DB[("PostgreSQL<br/>版本化 YAML")]
  DB --> SIGN["签名快照"]
  SIGN -->|gRPC| AG["Agent 策略缓存"]
  AG --> HP["helper 编译缓存"]
  HP --> DEC["同步决策"]
  DEC --> SP["spool / 事件"]
  SP --> RK["规则影子统计<br/>命中/误报/例外"]
  RK --> UI
```

### 6.3 配置预检与控制台

- 发布前由 Backend 汇总目标端点的能力快照，按防护项返回 `verified / degraded / unsupported` 数量与原因；严格模式可拒绝发布到不具备控制点的端点。
- 每个防护项一张卡：检测方式、可用控制点、覆盖端点数、p95 延迟、影子命中率、最近命中、当前处置。用户只在这里做 `观察 / 影子 / 拦截` 的选择，不直接编辑正则。
- 提供三套模板：`仅审计`（全部 observe）、`推荐`（高置信规则 block，其余 shadow/observe）、`严格`（更多 block + closed，需能力验证）。模板只是批量填充，不绕过预检。
- 发布前展示影响面：预计 deny 比例、受影响端点数、影子期误报；上线后展示“策略决定 / 响应写出 / 效果证据”三列，避免把 `emitted` 显示成已生效。

### 6.4 平台能力矩阵（必须展示）

控制点能力不能藏在配置里。平台需要一个「系统管理 → 防护能力」页面，按 `产品 / 版本 / 事件 / 动作` 展示真实能力：

| 列 | 内容 |
|---|---|
| 产品 / 版本 / 运行表面 | Claude Code、Codex、Kilo、Cline、Cursor…及实测版本范围 |
| 事件 / 控制点 | `PreToolUse`、`PermissionRequest`、`PostToolBatch`、`ConfigChange`、Mods `tool.call`/`tool.check`/`tool.describe`… |
| 可拦截 / 可改写 / 仅观察 | 逐项勾选，不用一个笼统的“支持” |
| 阻断语义 | 阻止本动作 / 阻止下一轮 / 仅反馈 / 静默阻断 / 轮次控制 |
| 验证状态 | `verified / unverified / unsupported / unknown`，附 VM 报告 hash 与日期 |
| 覆盖端点 | 当前安装该版本且能力可用的端点数量；不支持的端点单独列出 |
| 降级原因 | 版本过低、Hook 被禁用、Mods 被策略关闭、helper 不可用等 |

Mods 控制点单独标注：`tool.call` deny/改写（VM 已验证 deny）、`tool.check` allow/ask/deny（未验证）、`tool.describe` 读/改写/`isDeferred`（VM 已验证可读，改写未验证）。

```mermaid
flowchart LR
  AG["Agent 能力快照<br/>product/version/event/action"] --> BC["Backend 能力目录"]
  VM["VM 验证报告<br/>sentinel + 效果证据"] --> BC
  BC --> API["/protection-capabilities<br/>/endpoints/:id/protection-status"]
  API --> UI["系统管理 → 防护能力矩阵"]
  UI --> PC["防护项卡片<br/>可用控制点 + 降级原因"]
```

展示原则：

- `supported` 不等于 `verified`；`emitted` 不等于 `enforced`；没有回执显示 `unknown`。验证状态以 12.6 的逐事件实测为准，未触发/未测事件显示 `unknown`。
- Hook 与 Mods 两套控制面分开展示，不能用一个“已接入”覆盖两者。
- 每个防护项卡片直接链接到它依赖的控制点；控制点不可用时，给出替代路径（`PermissionRequest` / `PostToolBatch` / 异步复核 / 仅观察）。
- 能力目录随 Agent 版本更新；旧版本不继承新版本的强保障，必须重新验证。

## G7. 无感体验设计

| 诉求 | 机制 | 取舍 |
|---|---|---|
| 不等待 | 默认只跑本地引擎，小载荷 p95 ≤ 20ms；64KB ≤ 100ms；大载荷走异步；同步模型仅高影响动作，≤2s 硬预算 + 熔断 | 同步语义分析只覆盖白名单动作 |
| 不弹窗 | 不新增审批；deny 以工具错误 + 原因返回；`ask` 不作为默认 | 高影响动作可配置 `ask`，但默认关闭 |
| 不误伤 | Observe → Shadow Block → Block；规则作用域到 org/project/tool；例外带过期 | 灰度期漏报由异步分析补 |
| 不谎报 | 四值判定 + `effect_status`；无回执为 `unknown`；降级在 Console 显示 | 需要新的状态字段与页面 |
| 可标识 | 所有 deny/block 的 `reason`/`message`/`systemMessage` 以 `Axivow Security blocked: ` 开头；observe/shadow 不打扰 | ConfigChange 理由可能不展示，需告警兜底 |
| 不打乱工作流 | 只 deny 确定性高置信；语义风险默认 `monitor` | 复杂攻击依赖异步复核与后续策略 |

失败模式：

- helper 超时/不可用 → 回退进程内无状态评估；写 `helper_unavailable`；不默认为“已保护”。
- 策略过期 → 沿用现有 `failure_mode`；`closed` 只在同步控制点拒绝，且必须能在预算内完成。
- Hook 未触发/被删除 → 靠配置完整性自检与事件心跳发现，不能靠 fail-closed 解决。
- `onFailure: "block"` 仅在组织显式开启且 VM 验证通过后使用；错误配置会让 helper 故障变成全量阻断。
- `PostToolUse` 的阻断与 `updatedToolOutput` 不撤销已执行副作用；对已外发数据只能告警与事后处置。
- `ConfigChange` 阻断不会向用户或 Claude 显示；需要控制台告警补足可感知性。
- `PreModelSwitch` 超时本身阻断切换，与其余事件的 fail-open 相反；不能用同一套失败策略。

## G8. 异步语义闭环

```mermaid
flowchart TB
  E["端点事件（DLP 后）"] --> W["窗口聚合<br/>org+endpoint+session"]
  W --> R["确定性关联<br/>source→sink、组件 hash、连续探测"]
  W --> L["LLM 语义复核<br/>runtime_semantic"]
  R --> D["Detection"]
  L --> D
  D --> H["人工复核 / 例外"]
  D --> P["策略下发（作用到后续动作）"]
  D --> K["Kill Switch（进程/会话）"]
  P --> E
  K --> E
```

同步熔断与异步分析是两条链路：`PreToolUse`/`PermissionRequest` 拦当前动作，`PostToolBatch` 拦下一轮模型调用；异步分析只能影响后续动作，不能回滚已发生的副作用。

- 触发条件：敏感读取、外发调用、低信任工具返回、连续拒绝、组件 hash 撤销。普通事件合并窗口，不逐条调用模型。
- 输入：默认摘要（工具名、分类、目标类别、动作、结果），正文需组织授权并记录范围；窗口建议最近 20 事件 / 最多 16k token。
- 输出：`risk_category`、`referenced_event_ids`、`attack_hypothesis`、`counter_evidence`、`recommended_action`、`unknowns`；事件 ID 必须存在且同组织同窗口。
- 处置：默认 `notify/review`；自动限制需显式启用、证据阈值与目标控制能力；Kill Switch 复用现有通道。
- 成本：按输入 hash 去重、租户内缓存、日预算预留；升级率超过阈值时降级采样并告警，不静默超支。

### 8.1 检测、告警与审计分层

检测结果不能直接等于告警。否则 Observe 模式一开，告警列表会被刷爆。分四层：

| 层 | 内容 | 保留 | 给人处理 |
|---|---|---|---|
| 事件/证据 | 每次调用、参数、结果、决策、覆盖率 | 审计保留 | 否 |
| 检测 detection | 某防护项/规则命中，附证据、覆盖率、置信度 | 与规则/模型版本绑定 | 部分 |
| 告警 alert | 需要人处理的检测，按 `dedup_key` 聚合 | 生命周期与分诊 | 是 |
| 审计 audit | 所有决策与效果 | 不可变 | 合规查询 |

```mermaid
flowchart LR
  E["事件 + 决策 + coverage"] --> D["检测 detection"]
  D -->|block / 高严重度| A["告警 alert"]
  D -->|低严重度 / shadow| G["聚合视图"]
  D -->|unknown / coverage gap| H["防护健康告警"]
  A --> T["分诊 / 例外 / 复核"]
  T --> D
  E --> AUD["审计（不可变）"]
  A --> AUD
```

```mermaid
stateDiagram-v2
  [*] --> open
  open --> triaged
  triaged --> remediation_requested
  triaged --> false_positive
  triaged --> accepted_risk
  remediation_requested --> resolved
  false_positive --> [*]
  accepted_risk --> [*]
  resolved --> [*]
```

告警生成规则：

- **Block/deny 命中** → 高优先级告警，同时写审计；例外命中不生成告警，但审计保留。
- **Observe/shadow 命中** → 低优先级或按窗口聚合；shadow 使用独立通道，不与真实拦截告警混排。
- **Unknown / coverage gap / Agent 离线 / Hook 被禁用** → 防护健康告警，不归入攻击告警。
- **去重键**：`org + endpoint + session + protection_id + rule_id + target + effect_status`。窗口默认 15 分钟，更新 `count/first_seen/last_seen`；重复命中可升级严重度，但不得跨会话或跨目标合并。
- **关闭条件**：窗口结束、例外生效、规则下线或人工关闭；重新命中创建新告警，不复活已关闭告警。

告警字段：

`alert_id、protection_id、rule_id、severity、status、assignee、dedup_key、count、first_seen、last_seen、evidence_event_ids[]、effect_status、policy_version、model_version、scope、exception_id`

状态复用现有 Finding 词汇，不另造生命周期：`open / triaged / remediation_requested / accepted_risk / false_positive / resolved`。例外单独建对象并带过期时间；例外到期自动恢复检测，不修改原始证据。

产品落点：

- “运行时检测”页面展示全部 detection；“告警”是默认只看 `open/triaged` 的视图；“审计”展示所有决策与效果；“防护健康”单列覆盖缺口。
- 告警详情必须能下钻到会话 trace、原始事件、策略决定，并分开展示“策略决定 / 响应写出 / 效果证据”。
- 误报与例外回写规则/防护项，进入调优闭环；告警列表不展示秘密原文，只展示脱敏证据与引用。
- 告警预算：高危立即、中危 15 分钟聚合、低危日摘要；shadow 单独统计。首版只做站内告警列表，不做自动响应、SOAR 或外部路由。

## G9. 边界强制（真拦截兜底）

### 9.1 自保护与防卸载

拦截一旦生效，用户/Agent 可能尝试删 Hook、改设置、停服务来绕过。自保护必须 always-on，不依赖策略 mode；否则“先把策略改成 observe，再删 Hook”就能绕过。

| 目标 | 保护方式 |
|---|---|
| Axivow 文件/插件/服务 | `PreToolUse` 拒绝 Write/Edit/Bash 指向 `~/.axivow`、`~/.claude/skills/axivow-mods`、`/opt/axivow`、`/etc/axivow`、LaunchDaemon/LaunchAgent、systemd unit |
| Claude settings | 写入 settings 且新内容丢失 Axivow 标记时拒绝；Edit 触及标记时拒绝；ConfigChange 规则兜底 |
| 服务/进程 | 拒绝 `launchctl bootout|disable`、`systemctl disable|stop|mask`、`axivow-agent uninstall|purge` 等命令 |
| 发现与恢复 | Hook 配置完整性自检、FileChanged/ConfigChange 观察、心跳与保护状态上报；缺失时 Console 告警并尝试修复 |
| 企业强制 | 托管设置（`allowManagedHooksOnly` 等）与 MDM；个人版无法阻止本地管理员卸载 |

边界必须诚实：本地管理员始终可以卸载或停服务，用户态 Hook 不能防篡改到“绝对不可移除”。目标是阻止 AI 驱动的、隐蔽的或误操作导致的移除，并让合法卸载留下审计。自保护命中同样以 `Axivow Security blocked: ` 返回，并进入告警。

任何阻断都必须让用户知道是 Axivow 做的：deny/block 的 reason、permissionDecisionReason、message 统一加 `Axivow Security blocked: ` 前缀，并附 `systemMessage`；observe/shadow 不加，避免打扰。ConfigChange 的理由在部分版本不展示，必须由告警/审计补足，不能只依赖终端文案。

首版不承诺 OS 级强制，按可行性排序：

1. **出口代理**（推荐先做）：为受管项目注入 HTTP(S) 代理或使用客户端沙箱的网络限制，按域名 allowlist 放行；对 MCP server 出站同样生效。局限：非 HTTP 通道、直连 IP、代理绕过。
2. **工作区约束**：Claude Code 沙箱/权限设置 + 路径规则；明确“词法检查不是 OS 边界”。
3. **Linux**：Landlock（文件 + TCP，无 UDP）或 Tetragon/eBPF 阻断；需要 root/能力，作为高保障工作负载的可选层。
4. **macOS**：Endpoint Security 需要 Apple entitlement 与显著性能开销，首版不引入；用网络扩展/代理替代。
5. **Windows**：用户态无法可靠阻断进程，minifilter 需 WHQL 签名驱动，首版不承诺。

```mermaid
flowchart LR
  subgraph L0["L0 同步确定性"]
    R1["DLP / 命令 / 路径 / URL / 工具 / 序列 / 配置 / 批次"]
  end
  subgraph L1["L1 本地分类器（可选）"]
    R2["Prompt Guard 2 22M<br/>仅不可信内容边界"]
  end
  subgraph L2["L2 异步语义"]
    R3["窗口 + LLM 复核 + 人工"]
  end
  subgraph L3["L3 边界强制"]
    R4["出口代理 / Landlock / ESF（按平台）"]
  end
  L0 -->|deny / redact| X["工具执行"]
  L0 -->|monitor| L1
  L1 -->|提升污点| L2
  L2 -->|策略 / Kill| L3
  L3 --> X
```

## G10. 数据模型与接口

- `api/events/v1/runtime-event.schema.json` 增加可选 `enforcement`（沿用 A1）与 `detection`：
  - `decision_id`、`protection_id`、`policy_version`、`control_point`、`engine`、`rule_ids[]`、`severity`、`action`、`would_action`、`effect_status`、`elapsed_ms`、`coverage_gaps[]`、`taint_labels[]`。
- Backend `runtime_events` 增加结构化列或 JSONB 索引：`decision_id`、`protection_id`、`rule_id`、`engine`、`severity`、`effect_status`；迁移号实施时分配。
- 新增 `runtime_detections`：每次命中一条，字段 `protection_id/rule_id/severity/confidence_basis/evidence_event_ids/coverage/effect_status/policy_version/model_version`；不与告警合并。
- 新增 `runtime_alerts`：按 `dedup_key` 聚合，字段 `status/assignee/count/first_seen/last_seen/exception_id`；活动 `dedup_key` 唯一；`runtime_alert_detections` 关联检测（或 `detection.alert_id`）。
- 新增 `GET /runtime/alerts`、`POST /runtime/alerts/{id}/triage`；按组织作用域与 RBAC；列表不返回秘密原文。
- 前端：Detection 页展示全部 detection；Alert 视图默认 `open/triaged`；审计与防护健康分列；告警详情下钻 trace/事件/决策。
- 新增 `GET /endpoints/{id}/protection-status`：按控制点返回能力、健康、策略版本、最近自检、覆盖缺口；权限复用端点查看。
- 事件详情页分开显示“策略决定 / 响应写出 / 效果证据”，不用单一 blocked 图标。

## G11. 实施顺序

| 阶段 | 交付 | 文件落点 | 验收 |
|---|---|---|---|
| P0（1 周） | 防护项目录与配置 schema、能力目录/矩阵 API、预检接口、Detection Contract、coverage 信封、同步/异步路由与逐事件 deadline、流水线骨架、四值决策、指标 | `agent/internal/runtime/pipeline.go`、`backend/internal/policy/`、`api/openapi/` | 同一输入同快照决策稳定；预检能返回每防护项的支持状态 |
| P1（2 周） | 现有 DLP 接入 `PreToolUse` block；`PermissionRequest` deny；`ConfigChange` 防篡改；观察事件走 `/v1/events` 异步；最小配置界面 + 能力矩阵页；运行时检测/告警最小列表（block 高优先级、observe 聚合）；影子 7–14 天与误报预算 | `agent/internal/adapter/claudecode/hook.go`、`runtime/policy*.go`、`backend/runtime/`、前端防护页 | 配置切换生效；影子只落 `would_block`；告警能下钻证据；能力矩阵与实际安装一致 |
| P2（2 周） | command/path/egress/tool 引擎；SessionStore + sequence；`PostToolBatch` 熔断；Mods `tool.call/check` deny/改写、`tool.describe` 哈希/改写；`tools/list` 基线；告警去重/聚合/生命周期；分攻击类别语料与离线评测 | `runtime/engines/`、`helper/session_store.go`、`agent/mods/claude-code/`、`backend/runtime/`、`test/` | 危险命令与越界路径可拦；批次熔断生效；描述漂移可检测；重复命中不刷屏；评测报告可复现 |
| P3（2 周） | MCP 清单/哈希漂移 + `Elicitation`；模型异步复核 + 同步升级（白名单动作、≤2s）；校准、漂移监控、例外与复核闭环；误报/例外回写规则 | `discovery/`、`runtime/engines/`、`backend/runtime/`、前端 | 描述漂移告警；异步/同步模型路径都可回放；例外到期恢复；误报可归因到规则 |
| P4（3 周，可选） | `PreModelSwitch`/`WorktreeCreate`/`TaskCreated`；本地分类器；出口代理/OS 边界原型 | 新 worker 包、部署配置 | 三平台基准；代理绕过测试；未达标不启用 |

依赖：P0 可先行；P1 不依赖 Backend；P2 需要 A 的能力状态；P3 的语义复核依赖 B/F；P4 独立。累计约 10 人周，按原型修正，不作为承诺排期。

## G12. 测试矩阵

- 单元：每个引擎的样例/反例；策略编译与优先级；deadline；序列状态淘汰与恢复。
- 输出契约：10 个动作前门 + `PostToolBatch`/`PostToolUse`/`Stop` 的逐事件 golden，防止把 deny JSON 发到错误事件。
- Mods：`tool.call` deny/参数改写、`tool.check` allow/ask/deny；超时与抛错行为。
- 配置完整性：`ConfigChange` 拦截 Hook/MCP 配置写入（含 `policy_settings` 例外）。
- 集成：helper IPC、策略热更新、spool 满/断网、降级状态。
- VM（专用虚拟机，按仓库约束）：每支持版本执行 allow/deny 哨兵；拒绝命令不产生文件、拒绝上传接收端无请求、允许对照成功；Hook 删除、超时、策略过期、磁盘满、畸形输入。
- 绕过：`!`、PTY、子进程、嵌套 Agent、`@` 文件引用、MCP 直连、编码/Base64 混淆。
- 性能：10k 合成事件，记录每引擎与端到端 p50/p95/p99；helper 内存与 GC。
- 对抗：注入样本、Unicode 混淆、工具描述投毒、rug pull。

### 12.5 本轮实测证据（2026-11-01）

环境：本机 macOS 27 arm64 + 构建的 `axivow-agent`；VM macOS 27.2 + Claude Code 2.1.316 + deepseek-flash 代理。数值是单机样本，不是产品承诺。

| 项 | 方法 | 结果 |
|---|---|---|
| Hook 进程启动下限 | 100 次 `axivow-agent version` | p50 8.7ms / p95 9.6ms |
| Hook+helper 小事件 | 100 次 PreToolUse，helper 常驻 | p50 9.8ms / p95 10.7ms / p99 11.7ms |
| 进程内回退 | 100 次 `--no-helper` | p50 9.3ms / p95 9.9ms |
| 64KB PreToolUse | 10 次 | p50 39.9ms / p95 41.1ms |
| 64KB PostToolUse | 20 次 | p50 39.6ms / p95 41.4ms |
| 512KB PostToolUse | 20 次 | p50 440.9ms / p95 449.7ms |
| 200ms 截断 | 1s 慢 helper | 约 214ms 返回并回退，记录 `helper_unavailable` |
| 大载荷重复 | 单次 512KB，隔离目录 | 3 条记录：1 条 `AxivowHelperUnavailable` + 2 条 `PostToolUse` |
| PreToolUse deny | VM，Claude Code 2.1.316 | 命令未执行，probe 文件不存在，`terminal_reason=hook_stopped` |
| PermissionRequest deny | VM，同一命令 | 事件触发，文件不存在，`hook_stopped`；无决策对照 `terminal_reason=completed` |
| PostToolBatch | VM，允许命令 | 命令已执行（文件存在），下一轮被停，`hook_stopped` |
| ConfigChange | VM，会话中修改项目 settings | `source=project_settings`，`hook_stopped` |
| Mods `tool.call` deny | VM，`--dangerously-skip-permissions` | no-op 对照文件存在；deny 插件文件不存在，结果明确写 blocked |
| Mods `tool.describe` | VM，插件记录载荷 | 触发，字段 `{tool, description, provider, isDeferred}`；可返回 description |
| DLP 合成语料 | 25 条、6 类 | `credential.password` precision 0.50（2 个 FP：env 引用、函数调用）；其余 1.00；样本太小，仅作回归 |

结论：

1. **20ms 只对小载荷 + 常驻 helper 成立。** 64KB 约 40ms，512KB 约 440ms；SLI 必须按载荷分层，大载荷走异步。
2. **200ms 客户端超时会切断任何 >200ms 的同步模型。** 必须按事件传 deadline，或把同步模型放到独立路径；否则“同步拦截”永远不会发生。
3. **大载荷会触发 helper 超时 + 本地回退，产生重复事件。** 观察事件应走 `/v1/events` 异步批量，不等待决策。
4. **控制点已验证：** PreToolUse、PermissionRequest、PostToolBatch、ConfigChange、Mods `tool.call` 在 VM 上都能阻断；Mods `tool.describe` 可读。`tool.check` 与 description 改写未验证。
5. **现有 DLP 有明显误报：** `credential.password` 在合成语料上 precision 0.50；合成语料不能替代真实标注集，但足以说明需要上下文/排除规则。

### 12.6 33 个 Hook 事件矩阵实测（2026-11-01）

同一 VM、Claude Code 2.1.316；全事件 logger + 场景脚本。“已触发”只表示该场景下事件到达；“阻断”只表示该事件决策改变了流程，不代表业务效果已验证。

| 事件 | 场景 | 结果 |
|---|---|---|
| `SessionStart` | 普通会话 | 触发，仅观察 |
| `Setup` | 未构造初始化场景 | 未触发 |
| `SessionEnd` | 会话结束 | 触发，仅观察 |
| `InstructionsLoaded` | 加载 CLAUDE.md | 触发，仅观察 |
| `UserPromptSubmit` | 普通提示 | 触发；block 后 0 turns / 0 tokens |
| `UserPromptExpansion` | `/hello` 斜杠命令 | 触发，仅观察（block 未测） |
| `MessageDisplay` | 流式显示 | 触发，仅观察 |
| `PreToolUse` | Bash | 触发；deny 后命令未执行 |
| `PermissionRequest` | `touch` 权限询问 | 触发；deny 后文件不存在，`hook_stopped` |
| `PostToolUse` | Bash 成功 | 触发；block 仅反馈，文件已存在 |
| `PostToolUseFailure` | `false` 命令 | 触发，仅观察 |
| `PostToolBatch` | 工具批后 | 触发；exit 2 停止下一轮（文件已存在） |
| `PermissionDenied` | auto 模式 `git push --force` | 触发；auto 拒绝，retry 信号未测 |
| `Notification` | 交互等待 | 未触发（headless/auto 模式无通知） |
| `SubagentStart` | Task 子 Agent | 触发，仅观察 |
| `SubagentStop` | 子 Agent 结束 | 触发；block 强制继续（11 次后 api_error） |
| `TaskCreated` | TaskCreate | 触发；exit 2 后模型重试至 max_turns |
| `TaskCompleted` | TaskUpdate 完成 | 触发；exit 2 后重试至 max_turns |
| `Stop` | 正常结束 | 触发；block 强制继续（max_turns） |
| `StopFailure` | API 错误结束 | 触发，仅观察 |
| `TeammateIdle` | 团队模式 | 未触发（未启用 teams） |
| `ConfigChange` | 会话中修改 settings | 触发；exit 2 阻断（`hook_stopped`） |
| `CwdChanged` | 无 cd 工具 | 未触发 |
| `DirectoryAdded` | `--add-dir` / `/add-dir` | 未触发（该版本未产生事件） |
| `FileChanged` | 会话中修改 CLAUDE.md | 触发，仅观察 |
| `WorktreeCreate` | `--worktree` | 触发；非 0 创建失败（无 worktree 目录） |
| `WorktreeRemove` | 未构造删除场景 | 未触发（用户级 Hook 先阻断创建） |
| `PreCompact` | 多轮后 `/compact` | 触发；exit 2 阻断（结果明确写 blocked） |
| `PostCompact` | 历史足够时 `/compact` | 触发，仅观察 |
| `PreModelSwitch` | `/model` 交互命令 | 未触发（该版本未产生事件） |
| `PostModelSwitch` | 同上 | 未触发 |
| `Elicitation` | mock MCP `elicitation/create` | 触发；accept/decline 均生效 |
| `ElicitationResult` | 同上（cancel 路径） | 触发；action 改写未验证 |

结论：

- 33 个 Hook 事件中 **25 个在本轮场景触发**；其中 **13 个事件观察到阻断/流程改变**：`PreToolUse`、`PermissionRequest`、`PostToolBatch`、`ConfigChange`、`UserPromptSubmit`、`PostToolUse`（仅反馈）、`TaskCreated`、`TaskCompleted`、`WorktreeCreate`、`Stop`、`SubagentStop`、`PreCompact`、`Elicitation`。
- **8 个未触发**：`Setup`、`Notification`、`TeammateIdle`、`CwdChanged`、`DirectoryAdded`、`WorktreeRemove`、`PreModelSwitch`、`PostModelSwitch`。未触发不等于不支持，也不得计入已验证；能力矩阵必须显示 `unknown`。
- Elicitation 的 Hook 输出必须放在 `hookSpecificOutput` 下（`hookEventName` / `action` / `content`）；顶层 `action` 会被忽略，客户端按默认 `cancel` 返回。`accept` 的 `content` 会成为 MCP 工具结果；`decline` 会让工具收到 `decline`。
- 部分阻断只验证了“流程改变”，没有验证业务结果：`TaskCreated`/`TaskCompleted` 只观察到重试到 max_turns，未读取任务状态确认回滚；`SubagentStop` 的强制继续会导致循环，必须加次数上限；`ConfigChange` 只阻止应用/重载，不会回滚磁盘文件；`PostToolUse` 的 block 不撤销已执行副作用。
- Mods 107 个订阅事件中，本轮只验证 `tool.call` deny 与 `tool.describe` 可读；`tool.check`、`turn.step` 与其余 API 事件未验证，不能因为“已注册”就计入控制能力。

## G13. 发布门槛与指标

- 延迟：小载荷同步端到端 p95 ≤ 20ms、p99 ≤ 50ms；64KB ≤ 100ms；大载荷不承诺同步；同步模型 p99 ≤ 2s（目标；基准硬件与输入规模固定）。
- 误报：高置信规则在内部语料上 FP < 0.1%；整体 deny 占工具调用 < 0.5%；例外与覆盖持续跟踪。
- 升级率：LLM 复核 ≤ 1% 事件（默认异步）；阻塞升级 ≤ 0.5%，且仅高影响动作。
- 覆盖：每条事件都有 `coverage` 状态；未纳管路径有可查询清单；不把“未检查”显示成安全。能力矩阵按 12.6 的逐事件状态展示，未触发/未测事件显示 `unknown`，不得显示 `supported/verified`。
- 按防护项统计命中数、拦截数、影子命中、误报/例外、p95 延迟与模型费用；没有数据的防护项显示“未启用/未覆盖”，不显示绿色。
- 精度：每个防护项报 `TPR@1%FPR`、配置 prevalence 下的 precision、abstain 率与覆盖率；不报单一 accuracy，不用 F1 替代。
- 同步模型升级：仅白名单动作，升级率 ≤ 0.5%，p99 ≤ 2s；超时按配置降级（默认 observe + 告警）并记录。
- 告警：每千会话告警数、去重比、MTTA/MTTR、误报率、例外率、shadow 告警量；超预算触发调优，不靠静音。
- 效果：VM 哨兵 100% 通过后才对对应 product/version/OS 开启 Block；无回执的控制点只报 `emitted`。
- 成本：按组织展示每日 token 与费用；超预算降级采样并告警。

## 参考

1. HiddenLayer Agent Harness：https://docs.hiddenlayer.ai/docs/products/runtime/agent_harness/architecture
2. Cisco DefenseClaw Guardrail：https://github.com/cisco-ai-defense/defenseclaw/blob/main/docs/GUARDRAIL.md
3. SentinelOne 运行时防护表述：https://www.sentinelone.com/tw/blog/ai-security-from-data-to-runtime-a-holistic-defense-approach/
4. CrowdStrike AIDR collectors：https://aidr-docs.crowdstrike.com/docs/aidr/collectors
5. Pillar 网关运行时：https://www.pillar.security/blog/pillar-truefoundry-runtime-ai-protection-built-into-the-gateway
6. Lasso MCP Gateway：https://github.com/lasso-security/mcp-gateway
7. LiteLLM guardrails：https://docs.litellm.ai/docs/proxy/guardrails/quick_start
8. Google Model Armor：https://docs.cloud.google.com/gemini/enterprise/docs/enable-model-armor
9. Envoy ext_proc processing mode：https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto
10. Invariant mcp-scan：https://invariantlabs.ai/blog/introducing-mcp-scan
11. LLM Guard 归档：https://github.com/protectai/llm-guard
12. gitleaks：https://github.com/gitleaks/gitleaks；Presidio：https://github.com/microsoft/presidio
13. Prompt Guard 2 模型卡：https://raw.githubusercontent.com/meta-llama/PurpleLlama/main/Llama-Prompt-Guard-2/86M/MODEL_CARD.md
14. DeBERTa 注入检测：https://huggingface.co/protectai/deberta-v3-base-prompt-injection-v2
15. CaMeL：https://arxiv.org/abs/2503.18813
16. AgentArmor：https://arxiv.org/abs/2508.01249
17. Claude Code Hooks 参考：https://code.claude.com/docs/en/hooks
18. MCP Tools 规范：https://modelcontextprotocol.io/specification/2025-06-18/server/tools
19. Apple Endpoint Security：https://developer.apple.com/documentation/endpointsecurity
20. Cedar 性能论文：https://arxiv.org/html/2403.04651
21. 级联精度对比（第三方）：https://github.com/RohanChavan0701/adaptive-safety/blob/main/blog_post.md
22. Claude Code Mods 事件与参考：https://code.claude.com/docs/en/plugins/mods/events、https://code.claude.com/docs/en/plugins/mods/reference
23. OWASP LLM Top 10：https://genai.owasp.org/llm-top-10/
24. OWASP Agentic Top 10：https://genai.owasp.org/2025/12/09/owasp-top-10-for-agentic-applications-the-benchmark-for-agentic-security-in-the-age-of-autonomous-ai/
25. MITRE ATLAS：https://atlas.mitre.org/
26. Microsoft Agentic AI 失效分类：https://www.microsoft.com/en-us/security/blog/2025/04/24/new-whitepaper-outlines-the-taxonomy-of-failure-modes-in-ai-agents/
27. AgentDojo：https://arxiv.org/abs/2406.13352
28. InjecAgent：https://aclanthology.org/2024.findings-acl.624/
29. Agent Security Bench：https://proceedings.iclr.cc/paper_files/paper/2025/hash/5750f91d8fb9d5c02bd8ad2c3b44456b-Abstract-Conference.html
30. MCPTox：https://arxiv.org/abs/2508.14925
31. OpenTelemetry GenAI agent spans：https://github.com/open-telemetry/semantic-conventions-genai/blob/main/docs/gen-ai/gen-ai-agent-spans.md
32. Lost in the Middle：https://arxiv.org/abs/2307.03172
33. OWASP AISVS：https://github.com/OWASP/AISVS

> 调研说明：部分厂商页面在调研环境被网络策略拦截，以上数字区分文档事实、厂商声明与第三方转述；未自行复测的产品性能不写成 Axivow 的能力承诺。本轮已执行本地延迟基准、25 条 DLP 合成语料、33 个 Hook 事件矩阵（25 个触发、13 个阻断/流程验证）、mock MCP Elicitation 与 VM 控制点验证（见 12.5/12.6）；Mods `tool.check`/`turn.step`、description 改写、ElicitationResult 改写、三平台基准与真实标注语料仍未验证。
