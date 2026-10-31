# Task 5 详细设计：Claude Code Runtime、Session、策略与 DLP

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 1 的事件和策略契约以及 Task 3 的设备令牌/spool 通道；Hook 与 Mods 按版本能力协商。
- 本文是 Task 5 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 5: Claude Code Hooks/Mods 运行时、多 Session 和策略执行

**Files:**
- Create: `agent/internal/adapter/claudecode/{settings,mods,session,capabilities}.go`
- Create: `agent/mods/claude-code/{package.json,src/index.ts,manifest.yaml}`
- Create: `agent/internal/runtime/{session,trace,event,decision,dlp}.go`
- Create: `agent/internal/platform/{darwin,windows,linux}/{process,file,network}.go`
- Create: `backend/internal/runtime/{ingest,session,trace,query}.go`
- Create: `backend/internal/policy/{policy,decision,dispatch}.go`
- Create: `backend/migrations/00003_runtime_policy_audit.sql`
- Modify: `api/proto/axivow/agent/v1/agent.proto`, `api/events/v1/runtime-event.schema.json`
- Create: tests under Agent adapter/runtime/platform and Backend runtime/policy packages

**Interfaces:**
- Hook/Mods capability matrix is keyed by Claude Code version, CLI/Desktop/VS Code surface, event, action and permission. Go handles Settings Hooks; Mods runtime is bundled with Agent and installed/removed by it. Preserve native event name/schema and unknown payload fields.
- Session key is `(endpoint_id, os_user_id, agent_instance_id, native_session_id)` plus adapter-generated ID/source when native ID is unavailable. `os_user_id` is the stable OS SID/UID, not a display name; `agent_instance_id` identifies a Claude Code installation in that user scope, not a short-lived process. Trace/Span causal parent and Session run/resume are explicit. Event IDs/sequence numbers support idempotent ingestion and ACK-based spool cleanup.
- Policies are platform-owned versioned Observe/Block configuration. Decisions include policy version, source, control point, action, reason and execution confirmation; Agent only executes the assigned policy.
- Endpoint DLP only inspects fields exposed to a validated synchronous Hook/Mods control point. OS process/file/network probe evidence is capability-scoped and separately identifies observation vs enforcement.

- [ ] Write `TestConcurrentSessionsRemainIsolated`, `TestRuntimeEventDeduplication`, `TestObserveDoesNotBlock`, `TestBlockOnlyAtSupportedSynchronousHook`, and `TestUnknownPayloadFieldsArePreserved`.
- [ ] Implement Settings Hook installer/handler for every supported Claude Code hook event and Mods adapter for supported extension events, with per-client-version/surface detection and graceful partial support.
- [ ] Implement session lifecycle, resumed/parallel runs, Trace/Span construction, local bounded spool, ACK/retry/backoff and reconnect replay.
- [ ] Implement platform-managed policy publication, local signed/versioned cache, Observe and validated Block execution, outcomes and audit.
- [ ] Add endpoint visible-field DLP and runtime endpoint identification; keep secrets out of event body and persist explicit `not_observed/not_checked` status.
- [ ] Add OS-specific process tree, file and network observers with per-platform permissions; implement only supported, verified enforcement actions.
- [ ] Implement Kill Switch command authorization, agent confirmation, execution status, unsupported status and recovery record. Never display unconfirmed action as completed.
- [ ] Run Claude Code CLI/Desktop/VS Code test matrix, Agent/Backend runtime tests, `go test ./agent/... ./backend/internal/runtime/... ./backend/internal/policy/...` and cross-platform native integration checks.

## 功能实现设计

### 5. Agent Runtime、Session、DLP 与阻断

#### 5.1 Claude Code 双入口

```text
Claude Settings Hook process ──stdin JSON──> axivow-agent hook 子命令 ─┐
                                                                      ├→ local Policy Engine → 同步 allow/deny/rewrite
Claude Code Mods (ES module) ──短时 IPC──> axivow-agent daemon ───────┘
                                                                      └→ normalized Event → encrypted spool → gRPC（Bearer 令牌）
```

- Agent installer 对 `~/.claude/settings.json` 做 JSON AST merge，写入仅属于 Axivow 的 Hook command；marker 用固定 `AXIVOW_MANAGED_HOOK` ID。升级只替换该 marker 对应的 command；卸载只删该 marker。若 Claude Code/管理员 managed settings 禁止 Hook，记录能力 `unsupported/managed_override`，不能覆盖企业配置。
- Settings Hook command 为签名 Agent 可执行文件的 `hook --agent claude-code --event <event>` 子命令。它只读 stdin 单个 JSON（上限 1 MiB）、严格 parse outer fields、保留原始 JSON 扩展字段、读本地策略快照和调用事件 sink；不能把原始事件写 stdout，否则污染 Claude Code hook response。
- Mods 为随 Agent 签名的 ES module plugin，订阅[当前官方 Mods API 事件/方法](../../../architecture/agent-distribution-and-hooks.md#claude-code-mods-agent-必须支持的函数式-hook-系统)。它只负责 Claude Mod 对象到共享 RuntimeEvent 的映射、必要的 async generator 透传及本地 IPC；不持久化事件、不保存策略或设备密钥、不直连 Backend。IPC 逐 Claude 进程/Session 发短期随机 capability，绑定 loopback、限制方法、body ≤1 MiB、超时 ≤500 ms。若 `$.http.fetch` 被管理员策略禁用，报告 bridge unavailable；其他 Go Hook 保持工作。
- 经典 Settings event 由 Go 主入口处理；Mods 对 `classic.<Event>` 只在 Go Hook 无法注册该事件时启用，注册表保证一个 native event 只有单一主采集源，保留切换原因。

必须以官方事件 schema 回归，而不是把所有事件都当相同结构。每个 event descriptor 定义 `source/input_schema/control_schema/sync_deadline`。PreToolUse 是 tool 运行前同步决策；UserPromptSubmit 可 block 但不能把原 prompt 当作任意替换字段；PostToolUse 只能改写暴露的结果，副作用已经发生；纯通知/SessionEnd 等事件只观察。完整事件表与决策输出格式见 [Claude Code Hooks reference](https://code.claude.com/docs/en/hooks)。

#### 5.2 Session 与 Trace 关联规则

Session database key 使用 Agent-installation scoped composite：`(endpoint_id, os_user_id, agent_instance_id, product_id, native_session_id)`；`os_user_id` 是稳定 OS SID/UID，`agent_instance_id` 是该用户范围内 Claude Code 安装实例 ID，而不是短命进程 ID。各源事件另带 `native_session_id`、`native_agent_id`、`native_tool_id`。有原生 Session ID 时绝不按 cwd 合并。无原生 ID 时 Agent 建 synthetic UUID，来源标 `session_id_source=synthetic`，关联范围限当前 Claude 进程生命周期；不得猜测跨进程恢复为同一个 session。

`SessionStart`/Mods `session.start` upsert active session；`SessionEnd`/`session.end` 标终态；`resume/fork/clear/compact` 记录 run boundary 与 parent session；新进程恢复时同 native ID 续接原 Session，但新建 `SessionRun`。并行 Session 分开 actor、cwd、transcript path，并通过 source-specific adapter 事件建立 `parent_session_id`。每个 Agent installation 在 spool 持久化单调 `sequence`，事件唯一键 `(installation_id,event_id)`；服务端用唯一索引幂等插入，已存在事件仍回 ACK。

Trace 以一次模型 turn/调用链为单位，Span 关联 Prompt→model-turn→tool/MCP→file/network probe→policy/DLP decision；事件没有可靠 parent 时只按同 session 的时间和已知原生 ID建立 link，不推断因果。OpenTelemetry Trace ID 用于 Backend 服务自身遥测，不代替产品 Session/Trace id。

#### 5.3 本地事件队列与通信

Hook/Mods 决策同步处理在本机，网络不参与判定。流程为：读取已验签策略快照→校验当前 capability/control point→匹配规则→产生 Decision→把最小化的脱敏事件 append 到本地队列→返回 Claude 规定的 JSON/退出码。队列使用有界分段加密文件，平台密钥由 OS 权限存储；默认最多 512 MiB、保留 7 天，磁盘写满时先清除已 ACK 段，再按“最旧已脱敏观察事件”淘汰，记录 `events_dropped` 计数和时间范围，绝不删未 ACK Block Decision 后仍报告完整性。gRPC ACK 只删除连续 acked sequence 以前的段。

Agent 双向流连接带设备 Bearer 令牌、心跳 ping、指数退避 1s→60s + jitter。恢复后先发 `last_acked_sequence` 和 capabilities，再批量续传；Backend 返回已接收 event IDs/最大连续序号。网络故障不影响已缓存策略下的本地 Observe/Block。策略签名/有效期失效时，Observe 继续运行；Block 的默认 `failure_mode=open` 并上报告警，安全管理员可对明确控制点配置 `closed`，但该配置要在策略 UI 明示业务中断风险。

#### 5.4 平台策略格式与行为

策略来源是管理员在 Console 创建的 YAML Policy；API 接受 `application/yaml` 原文，Backend 严格解析 `apiVersion: axivow/v1`、拒绝未知字段、校验 regex/事件与动作能力，存原文及规范化 hash/版本。Protobuf `PolicySnapshot` 传送的字段必须是 `policy_yaml`（不是当前 scaffold 的 `policy_json`），Agent 验证平台签名后缓存。禁止将任意 Go expression、shell、脚本或动态规则代码写入策略。

```yaml
apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-outbound-secrets
spec:
  mode: observe # 默认 observe；需管理员审核后显式改为 block
  scope:
    groups: [engineering]
    products: [claude-code]
  failureMode: open
  rules:
    - id: mask-api-keys-before-prompt
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: secret.api_key
      then:
        action: redact
        replacement: "[已脱敏:API_KEY]"
```

这里 `mode: observe` 下的 `action: redact` 仅生成 `would_redact` 事件，不改写实际送给 Claude Code 的字段。切到 `mode: block` 后，若该事件/字段的 adapter 能力明确声明可同步改写，则执行脱敏并回报 `redacted`；若只支持 deny 而不支持改写，则按策略配置拒绝该操作或拒绝发布此规则。所有可改写字段均由版本化能力目录列出，不能因为通用策略 YAML 声明了 `redact` 就推断客户端支持。

Rule priority 数字越小越先评估；同一字段首个 terminal `deny` 优先，`redact` 变换后重新检测一次再决定，最大执行 5ms（regex 使用 Go RE2，无回溯灾难）；观察规则始终记录 `would_action`，返回原数据。每次 Decision 含 policy id/version、rule id、event id、原字段路径、检测类别、动作、hash、execution status；不含原始匹配值。

| 策略模式/动作 | 结果 |
| --- | --- |
| `mode: observe` | 正常返回给 Claude；记录 `detected/would_block/would_redact`，不改写输入或阻断 |
| `mode: block` + `action: deny` | 仅能力目录标记可同步控制的事件可启用；PreToolUse 输出 `hookSpecificOutput.permissionDecision=deny`，UserPromptSubmit 等按对应官方事件 schema 回 `decision=block`；不支持同步控制的事件禁用此规则 |
| `mode: block` + `action: redact` | 仅 `updatedInput`/`updatedToolOutput`/Mods 官方可改写字段可改写；将变换后字段传给 Agent，事件只存类别和变换 hash。若执行面不支持改写，则策略校验失败或按策略显式 deny，不能静默降级 |

策略默认 Observe；从 Observe 切 Block 显示过去 7 天模拟命中量、目标版本/OS/表面、没有同步控制点的规则，以及回滚版本；发布需 `policies:publish_block` 权限并写 AuditRecord。Agent 显示 `received_version/applied_version/last_decision_at`，Backend 分别统计 sent/received/applied/action verified。

#### 5.5 运行时 DLP

检测器只读 hook/mod actual fields：API token/private key 凭证规则、邮箱/电话、信用卡/Luhn、银行/税号可配置规则和自定义正则；字段路径与数据分类版本随 Decision 记录。API key pattern 在 settings/MCP 配置清单中优先做本地分类但不能读取 credential store；运行时事件仅在实际 hook 暴露字段时检测。检测结果区分 `detected/not_detected/not_observed/unsupported/failed`。

Redaction 默认不可逆占位符 `[已脱敏:<分类>]`，首阶段不做可恢复令牌化。数据已进入 Claude 记录/本地 transcript 的事件不声称被发送前脱敏。Before-model 的可用控制点为 Hook/Mods 实际可修改的 Prompt/turn fields；对 `UserPromptSubmit` 只能 block/附加上下文时就不能显示“正文已替换”。这不是 Gateway，不提供完整模型 request/response inspection。

#### 5.6 Hook 外 OS 可视识别

首阶段只实现用户态观察和安全响应，不加入内核扩展/系统扩展/网络驱动。以 Agent 进程、Claude 子进程树、配置/Skill 路径变化、进程 socket endpoint 为对象；每条数据附 `source_api/permission/coverage`。起始发现每 5 秒扫描活跃进程、每 15 秒扫描连接；对 watched settings/skill 根目录使用 OS 文件通知并每 30 秒对账。这些是可调采样默认值，不构成低延迟审计保证。FSEvents 只报告目录树变化且可能合并/丢事件，必须周期对账；Linux inotify 不报告触发进程且有文件系统/队列缺口；Windows TCP 表是采样时连接快照，不等价逐连接审计。

| OS | 首阶段观察实现 | 实际限制/阻断 |
| --- | --- | --- |
| macOS | `libproc` 进程枚举与进程信息、FSEvents 对受管文件根目录变更、可访问的进程 socket endpoint | 不请求 Endpoint Security entitlement 或 Network Extension；受系统 TCC/FDA 限制时明确 `permission_denied`。运行时 block 只依赖 Claude Hooks/Mods；OS 层仅支持停止 Agent 自有 helper/已授权目标进程 |
| Windows | Toolhelp 进程枚举/快照，`ReadDirectoryChangesW` 文件变更，`GetExtendedTcpTable` 提供 PID/TCP 连接快照 | 不安装 WFP callout/内核驱动；无权限读取的 PID 显示覆盖缺口。Block 仅用 Hook，Kill Switch 对本 Agent 管理的 Claude 进程发安全终止并回报退出码 |
| Linux | `/proc` 进程/父子关系及 socket inode 关联，inotify 文件变更；权限允许时 netlink diag 加强 socket 映射 | 不要求 eBPF、fanotify 权限或 root 内核模块；缺权限降级。Block 仅用 Hook，Kill Switch 对 Agent 管理的进程发 TERM、宽限后按策略 KILL |

以上 OS 实现的具体最低版本在实机矩阵验证前标记 `planned`，不得承诺对任意系统文件、任意网络或所有其他用户完全可见。Apple 文档指出 FSEvents 按目录树报告变化，事件可能合并或丢失，必须对账重扫；Linux inotify 不提供触发事件的用户/进程信息，也有网络文件系统和队列等限制；Windows `GetExtendedTcpTable` 返回 TCP endpoint 表而非持续事件流。因此这里的文件/网络证据是有覆盖率标注的用户态观察，不作强制审计承诺。Hook 外数据默认不采文件内容，只记录 path hash、操作类型、时间、PID、目标 host/port；敏感路径可配置排除。系统级 firewall 阻断不在首阶段交付。
## 官方接口参考

Hook/Mods schema 和阻断/改写能力按客户端版本校验：[Hooks](https://code.claude.com/docs/en/hooks)、[Plugins](https://code.claude.com/docs/en/plugins)、[Mods overview](https://code.claude.com/docs/en/plugins/mods/overview)。OS 可视数据源的限制见 [Apple FSEvents](https://developer.apple.com/documentation/coreservices/file_system_events)、[Windows GetExtendedTcpTable](https://learn.microsoft.com/en-us/windows/desktop/api/iphlpapi/nf-iphlpapi-getextendedtcptable) 和 [Linux inotify(7)](https://www.man7.org/linux/man-pages/man7/inotify.7.html)。
