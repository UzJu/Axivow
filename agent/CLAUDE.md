# Endpoint Agent 开发约定

本目录只实现安装在用户端点的 Agent/Probe。产品边界和通用规范继承根目录 `CLAUDE.md`；当前约定以本文档和代码为准。

## 配置与协作约束

- Agent 运行配置只从显式指定的 YAML 文件加载；禁止 `os.Getenv`、`os.LookupEnv`、环境变量覆盖、dotenv 和 `${VAR}` 插值。CLI flag 仅用于指定配置文件路径或执行一次性操作。
- 唯一支持运行期热加载的配置项是 `runtime.egress.verified`：省略时默认启用，Agent 上报 `policy:egress:v1=supported`，出口策略随安装/升级直接可用；显式 `false` 才回退 `pending_review`（后端扣留 egress 段）。Agent 每 30 秒按内容哈希轮询 `--config` 文件，变化后严格重新解析并重报能力；文件非法或不可读时保留当前值。其余配置（含 egress 的结构性参数）仍只在启动时读取，变更后需重启。
- Endpoint Agent 是 macOS/Windows/Linux 原生程序，不放入 Control Plane Docker Compose。容器部署仅用于平台服务和隔离评测 runner；Agent 发布/安装边界见 [`docs/architecture/deployment.md`](../docs/architecture/deployment.md)。
- 新增 Agent 配置必须同时更新 YAML schema/Go 类型、`configs/agent.yaml`、严格字段及范围校验、安装/升级/卸载行为和本文档；不要在 Agent 内硬编码可部署配置。
- 产品 Hook 安装参数放在 `integrations.<product>`：Cursor 使用 `enabled`、`scope`（both/project/user）、`project_roots`、`hook_timeout_seconds`（1–120）、`fail_closed`。`project_roots` 为空时继承 `discovery.workspace_roots`；`enabled=false` 或客户端版本低于 3.0.0 时不写任何 hooks 文件，Hook 子命令退出 0。安装器只增量管理带 `--managed-by axivow` 的条目，不覆盖用户条目与未知字段。
- `integrations.claudecode.decision_budget_ms` 控制 Claude Code 同步 Hook 决策预算（毫秒）：安装器不写客户端 Hook timeout，因此 0（默认）按平台下发的 `runtime.judgment.sync.timeout_ms` 加 1s 传输预留推导（同步未启用或未声明时回到 2000ms），显式值只允许 300–29000，必须严格小于 Claude Code 最紧的同步 Hook 超时（UserPromptSubmit 默认 30s），且大于 `runtime.hook.observe_budget_ms` 与 `response_reserve_ms`。helper 内部等待上限为 15000ms；`runtime.hook.decision_budget_ms` 非 0 时仍作为所有产品的最终覆盖。该字段只影响探针预算，不写入客户端配置。
- 每用户 helper（`helper --ensure-integration`）启动后立即安装/修复一次产品接入，随后按 `integrations.ensure_interval_seconds`（30–1800，默认 60）周期复查，使 helper 启动后新安装的产品无需重启即可接入。循环绑定 helper 的 ctx（SIGTERM/SIGINT 退出），不阻塞 HTTP 服务。快速路径：实现 `integration.InstallChecker` 的产品（当前为 Codex：CLI 可解析、hooks.json 指纹与安装状态一致）无变化时不执行 Install，绝不重写 hooks.json；未实现的产品回退完整 Install。单产品安装失败按指数退避重试（基础间隔起翻倍，上限 10 分钟），成功恢复基础间隔，重复错误日志节流。
- Secret 只允许通过 YAML 引用权限受限文件或受控凭证存储，不得写入 YAML 示例或普通日志。
- Agent 开发者只拥有 `agent/` 内分配给自己的文件；涉及根级文件、`go.mod`、`api/`、共享配置时先与集成/契约负责人确认文件所有权及协议，再动手修改。
- 多 Agent 并行时每个 Agent 只写被明确分配且不重叠的文件集合，不改其他负责人的工作区文件；协作细则见 [`docs/architecture/development-workflow.md`](../docs/architecture/development-workflow.md)。

## 配置字段维护

- 字段默认值、范围、互斥与跨字段校验以 `agent/internal/config/config.go` 和 `configs/agent.yaml`（含注释）为准；本文档不维护逐字段台账。新增或修改字段仍必须同步 YAML schema/Go 类型、样例、严格校验、安装/升级/卸载行为和本文档的语义约束。
- `backend.grpc_tls` 安全约束：回环指 `localhost`、`127.0.0.0/8`、`::1`；`enabled` 省略时非回环默认 TLS。有效 TLS 为 true 时不得同时 `allow_insecure: true`；有效 TLS 为 false、地址非回环且未显式 `allow_insecure` 时必须启动失败，错误信息提示设备令牌会明文传输。`ca_file` 为空使用系统根证书，仅在有效 TLS 时校验可读；`backend.allow_plaintext` 语义不变。

## Agent 通用性原则

- Axivow Agent 面向多种 AI Agent 产品。Claude Code 是首批 adapter；Hermes、OpenClaw 等后续产品应通过新增 adapter 接入，不得把 Agent 核心实现成 Claude Code 专用客户端。
- `internal/adapter/` 定义通用发现、能力协商、Session、标准事件、策略执行接口；每个具体产品 adapter 单独维护其版本探测、配置发现、Hooks/插件/可视接入和原始 schema。未来 adapter 不能直接互相依赖。
- 通用事件信封至少保留产品类型/版本、adapter 版本、运行表面、原生事件名/版本、原生 Session/Agent/工具 ID、标准化字段和原始扩展字段。未知数据保持可回放，不能假设不同 Agent 的事件语义完全相同。
- 能力按 Agent 产品、客户端版本、运行表面、事件和动作粒度声明；Observe、改写、阻断分别报告。某产品缺少某能力不能关闭其他产品或其他事件的能力。

## 责任边界

- Agent 扫描本机 AI Agent、Skill、MCP、Plugin、Prompt 配置和模型端点证据；敏感凭证值默认不采集。Skill 完整内容上传是独立的资产采集流程，按平台授权原样上传供检测，不属于运行时事件 DLP 处理对象。
- Claude Code adapter 必须同时实现 Settings/command Hooks 的 Go handler 与 Mods API 的 JS/TS plugin adapter。Go handler 主接经典事件；Mods adapter 接入公开的 Mods 事件与 API 方法。`classic.<Event>` 仅作 Go Hook 无法注册时的逐事件回退，同一原生事件不得重复启用。其他 AI Agent 的扩展点按各自 adapter 契约接入，不能复用 Claude 专属事件假设。
- Claude Code Mods adapter 是 Agent 的受控端点组件：随 Agent 安装、签名、版本化、健康检查、远程升级和卸载；以可审阅的 ES module 形式安装为 Claude Code 插件。Agent 的安装/修复/卸载只增量管理 Axivow 自己的插件和 Hook 注册，绝不覆盖其他插件或用户配置。它使用 Claude Code 自带的受限 Mods runtime，不要求端点单独安装 Node.js。
- Claude Code 能力探测按客户端版本和运行表面（CLI、Desktop、VS Code）逐事件进行；其他 Agent adapter 使用对应产品版本/运行表面能力目录。客户端不支持某事件时，只将该项标记不可用，其他事件和 Agent 产品继续工作；不能把“已装 adapter”计为所有事件已生效。
- Agent Hooks/Mods 事件与 OS Probe 证据分层。每个 Agent adapter 负责其产品暴露的生命周期事件；平台适配器负责操作系统可见的进程、文件、网络和权限信息。
- Claude Code Mods hook 只做轻量解析、事件封装和必要的同步门禁。同步策略决策经本地、认证的 Agent IPC 完成，不等待 Backend 网络；观察数据走有界异步缓冲。loopback bridge（`agent/internal/modsbridge/`）只允许绑定 `127.0.0.1:0`、实际 URL 与每次启动轮换的 capability 写入 0600 state 文件；Mods sandbox 的 `$.http.fetch`/`$.process.run` 能力、管理员 API 策略与超时语义仍需实机验证，未验证前不得视为已锁定；绝不通过公网中转端点事件。
- 对 Mods 超时、异常、Agent 不在线和客户端跳过 Hook 的行为按事件类型明确记录；只有已验证的同步控制点才可阻断。Observe 模式继续采集可见事件；Block 模式不可将 adapter/Agent 故障伪报成已阻断。
- 本地只执行已验证、已确认并适用于当前版本/OS 的策略；向平台报告策略版本、接收确认和实际执行结果。
- 发往 Backend 前，对任一 AI Agent adapter/Probe 实际可见的运行时事件数据尽力执行 DLP 和凭证过滤；不能把不可见字段标成已检查。该脱敏不得静默改写独立上传的 Skill 原文。
- 事件先写入有界本地缓冲，按 Backend ACK 续传；队列空间、保留时间、重试间隔和磁盘用量必须受限。
- Hermes shell hook 安装只增量维护 `~/.hermes/config.yaml` 中命令含 `--managed-by axivow` 的条目：保留用户 hooks、`hooks.outbound`、未知键、注释与键顺序；`hooks` 或事件键结构不符时拒绝写入（`ErrHooksConflict`）。`integrations.hermes.enabled` 默认 false（显式 opt-in）；`hook_timeout_seconds` 默认 10、范围 1–120；`fail_closed` 只写到 `pre_tool_call` 条目，hook 进程从 `--config` 读取，不使用命令行开关或环境变量。安装器只读 `~/.hermes/shell-hooks-allowlist.json` 与顶层 `hooks_auto_accept` 判断 consent，绝不写入；错误信息只含路径与键名，`config.yaml` 可能含明文 provider key，禁止把配置内容写进错误或日志。

## 代码结构约定

- 代码分析优先使用 codegraph：先通过 `codegraph_explore` 获取相关符号源码与调用关系，再决定是否需要直接读取文件。
- 禁止在单个 Go 文件中堆叠超长内容。新文件保持单一职责、规模可控（通常不超过约 500 行）；当文件因承担多个职责而明显超长时必须拆分到独立文件（类型/配置、核心逻辑、传输与适配、测试各自成文件），不得机械按行切割。已超长的现有文件不得继续在其中追加新职责或大段逻辑，新增内容放入新的聚焦文件。
- `cmd/axivow-agent/` 只负责读取配置、装配模块、启动服务和优雅退出。
- `cmd/axivow-agent/` 的子命令清单见 [`README.md`](README.md)，`internal/app/` 装配以代码为准；逐产品能力与实机验证状态只能由代码、测试和实机记录支撑，历史快照不作状态依据。
- `internal/adapter/` 定义通用描述、安装实例、能力状态、事件信封和 adapter 注册表；产品特定接入必须放在 `internal/adapter/<product>/`，内置 adapter 清单见 [`README.md`](README.md)；OpenClaw 通过 `internal/integration/openclaw.go` 装配，桥接插件源码与嵌入资源在 `agent/plugins/openclaw/`。
- `internal/adapter/codex/` 负责 Codex 只读资产发现与 hook 接入，支持两种互斥 scope：`user` 以增量方式维护 `$CODEX_HOME/hooks.json` 中命令含 `--managed-by axivow` 的 command handler；`system` 由 root 机器服务维护 `/etc/codex/hooks.json`（Linux/macOS），Codex 将其视为 `managed`，无需用户 TUI 信任，`codex exec` 无头可用。系统 hooks 的命令指向 Agent 可执行文件同目录的 `axivow-codex-hook` 包装器，包装器按调用者 `$HOME` 解析 `~/.axivow/agent.yaml`，HOME 缺失/配置不存在/未知事件时消费 stdin 并 exit 0（fail-open）。系统安装只管理带 `--managed-by axivow` 的条目，保留管理员条目、`description` 与其他顶层字段；已存在的 `/etc/codex` 必须是 root 所有且组/其他不可写，hooks.json 必须是常规文件、非符号链接且 root 所有，写入后强制 0644 root:root；状态记录在 `/var/lib/axivow/codex-system-integration.json`（0600）。Windows 的系统 hooks 尚未实现，`system-install` 返回 `ErrProductUnsupported`，不得静默成功。`scope=system` 时 per-user helper 不写用户级 hooks 并清理旧的自有条目；系统 hooks 生效时 helper 还在用户 `$CODEX_HOME/.axivow-hook-state.json` 维护 `trust_required=false` 的运行状态（缺失时触发一次补建，首个真实事件刷新 `last_hook_event_at`），使 `hook:runtime` 能上报首事件证据。用户级 `install` 还以系统 `/etc/codex/hooks.json` 是否含 Axivow 标记为权威跳过条件（用户 YAML 默认 user，但机器配置可能是 system），避免系统与用户 hooks 叠加。两种 scope 不得同时启用，否则每个事件执行两次。安装前读取 `config.toml` 与托管 `requirements.toml` 判断 hooks 是否被禁用，安装后在 `codex-integration.json` 记录期望命令指纹、`trust_required` 与完整性状态。能力上报按版本/托管策略/完整性/信任与首事件证据逐事件给出；系统 hooks 存在且可读时 `hook:trust` 报 `supported`（managed，无需信任），system scope 但系统文件缺失时报 `pending_review`；用户级信任状态只读 `config.toml` 的 `[hooks.state]`（按 hooks.json 中自有 handler 的实际组/处理器索引匹配），绝不写 `trusted_hash`。首个 hook 事件时间等运行证据记录在 `$CODEX_HOME/.axivow-hook-state.json`（0600）。
- `integrations.codex` 控制 Codex 接入安装：`enabled=false` 只跳过安装（卸载始终清理自有条目），`scope`（`user` 默认/空值等价，`system` 需 root；显式 `both` 或其它值在配置校验时被拒绝），`hook_timeout_seconds`（1–120，默认 10）与 `hook_timeout_short_seconds`（1–3，默认 3，用于 `SessionEnd`/`Interrupt`）写入每个 handler 的 `timeout`。`axivow-agent system-install` / `system-uninstall` 是系统 hooks 的显式入口；daemon 启动时在 scope=system 且为 root 的情况下后台幂等补装一次。
- `integrations.kilocode` 控制 Kilo Code 全局 JS 插件接入：`enabled` 缺省 true（`false` 只跳过安装，卸载始终清理 Axivow 自有插件与状态文件），`plugin_dir` 为空按平台解析（非空必须是绝对路径），`binary_path` 为空回退 PATH 探测 `kilo`/`kilocode`（非空必须是绝对路径），`hook_timeout_ms`（200–5000，默认 1500）、`fallback_timeout_ms`（500–10000，默认 3000）、`observe_throttle_ms`（0–60000，默认 1000，0 关闭节流）。Kilo 自身配置不被 Axivow 修改。
- `internal/adapter/kilocode/` 与 `mods/kilocode/` 是 Kilo Code 预览接入：只安装全局插件 `~/.config/kilo/plugin/axivow.js`（Windows 路径未验证，可用 `plugin_dir` 覆盖），不写项目 `.kilo/`，也不修改 `kilo.json(c)`/`opencode.json(c)`。能力必须按产品/版本/运行表面逐事件声明：只在经过工具流水线且有实机证据时声明 observe/阻断/改写；已注册但未经单独实测的事件保持 `unknown`，运行时未接线的权限弹窗层 deny 保持 `unsupported`。插件加载失败、被删除或设置 `KILO_PURE` 时 Kilo fail-open，无法保证失败关闭；用户 `!`、skill/command 模板 shell、PTY 与外部 MCP 不经过工具流水线，附件在 hook 前已被读取，均不得声称可阻断。逐事件状态以代码、测试和实机记录为准；未在真实 VS Code 与 Windows 上验证前不得视为已验证。
- `integrations.openclaw` 控制 OpenClaw 桥接插件：`hook_timeout_seconds`（1–30，默认 5）与 `max_observe_inflight`（1–64，默认 16）；安装/卸载只维护 `axivow-security` 插件条目、允许列表与加载路径。安装按探测到的 Gateway 版本决定是否写入 `hooks.allowConversationAccess`（2026.4.24 起存在，更早版本省略，未知版本保持写入）。插件对每个 hook 单独注册并逐项 try/catch：新版回退到 2026.4.x 后，缺失的 `before_agent_run` 只告警不影响其他事件；`before_agent_start`/`before_prompt_build` 作为旧版观察点接入，只写事件，不声明 `message.user`、不进入 P0 事件目录，也不得据此声称阻断。旧版 CLI 没有 `config patch` 时安装器回退 `config set --batch-file` / `config unset`，并按纯文本 “Config path not found” 处理未设置路径；OpenClaw 自身拒绝较新版本写入的配置或存在悬空 `plugins.load.paths` 时，安装器只能如实报错，需先修复配置。插件在网关进程内用 `OPENCLAW_SERVICE_VERSION` 或入口 package.json 取得实时版本，事件信封不再使用安装时快照，并把新值写回 `bridge.json`；`openclaw-integration.json` 的版本字段可能滞后，仅作展示。旧版回退必须按探测到的版本降级上报能力：低于完整验证基线的版本不得声明 `before_agent_run` 或阻断已生效，`hook:block:before_tool_call` 保持 `pending_review`，未验证的中间版本保持 `unknown`；旧版 `message_received` 缺少会话标识时保持未绑定观察，不按内容猜测会话。版本门槛、旧版观察点与回退要求以本文档和代码为准。
- `internal/adapter/deepseekharness/` 与 `internal/integration/deepseekharness.go` 提供 DeepSeek Harness（`deepseek-harness`，源码核对基线 `0.2.2-alpha.2`）的原生 Cordis bundle 接入；bundle 资源在 `agent/plugins/deepseek-harness/`。安装只通过 `dsh plugin --profile <profile> add/remove` 完成，绝不直接编辑 profile manifest/lockfile/patch。`integrations.deepseek_harness` 是显式 opt-in（`enabled` 默认 false），`hook_timeout_seconds`（1–30）、`fail_closed`、`max_observe_inflight`（1–64）。`agent/pre-step` 用 `reject` 拒绝，`tools/pre-execute` 由 `ctx.tools.guard()` 单调执行拒绝；参数不可改写，不声明 redact。helper 与 CLI 都没有给出决策（含空输出）时默认放行并记覆盖缺口，`fail_closed` 时只在两个同步控制点拒绝；集成禁用时 Agent 返回显式 allow。状态文件与 bundle 目录按 `(home, profile)` 分键，卸载以记录的状态为准，manifest/状态不可读或目录越界时拒绝删除。同步控制点只由 always-on 自保护联锁产生确定性拒绝，上下文研判由 per-user helper 追加；未验证控制点在实机验证前一律上报 `pending_review`，不得声称阻断已生效。发现覆盖 Skill/MCP/指令/模型端点并给出逐 surface 结论；CLI 未解析且未显式配置 `binary_path` 时不产生安装资产（未安装是正常状态，不是覆盖缺口），`not_found` 仅用于声明存在但缺失的来源（profile 选中的 bundle、显式配置的 CLI 路径）；bundle 的 `inventory.js` 发布有界运行时注册表摘要，handler 落 per-user cache 后由发现流程合并，工具来源未知时保持 unassigned。契约以本文档和代码为准。
- `internal/adapter/qoder/` 负责 Qoder CLI 国际版（`qoder`）与国内版（`qoder-cn`）：以 `Variant` 参数化命令、配置目录（`~/.qoder` / `~/.qoder-cn`）与环境变量前缀；逐用户增量维护 `<configDir>/settings.json` 中命令含 `--managed-by axivow` 且 `--agent <product>` 的 exec-form command handler，保留注释、用户条目与键顺序；损坏 JSON 绝不覆盖。契约以本文档和代码为准。
- `integrations.qoder` 与 `integrations.qoder_cn` 分别控制两个 Qoder 变体：`enabled=false` 只跳过安装（卸载始终清理），`config_dir` 是可选绝对路径覆盖，`hook_timeout_seconds`（1–120，默认 10）写入每个 handler 的 `timeout`。安装按 `app.DiscoveryHomes` 枚举的每个真实用户 home 分别执行，失败只影响该用户实例。产品存在性前置条件：未发现 CLI、`settings.json` 缺失或只含 Axivow 自有 handler、且无真实 Hook 事件时不创建配置目录/`settings.json`，并清理旧版自有 handler；只含自有 handler 的 `settings.json` 不被发现层当作产品证据。
- Qoder 的 `PreToolUse` 只在 `acceptEdits`/`bypassPermissions` 下允许 redact 改写；其余事件只观察。`disableAllHooks`、`hooksConfig.enabled=false`、`hooksConfig.headlessFastMode` 等旁路只检测并上报，不修改用户配置。
- `internal/adapter/workbuddy/` 负责 WorkBuddy 只读资产发现与用户级 `settings.json` Hook 接入：国内版 `.workbuddy` 与国际版 `.workbuddy-ai` 两个数据根可同机共存，只增量管理命令含 `AXIVOW_MANAGED_HOOK=1` 与 `--agent workbuddy` 的 handler，保留用户条目；`disableAllHooks=true` 视为不支持且不写配置；安装后写 `workbuddy-integration.json`。未发现数据根时报告未安装，不创建目录。
- `integrations.workbuddy` 控制 WorkBuddy 接入安装：`enabled=false` 只跳过安装（uninstall/purge 始终清理自有 Hook、备份与 `workbuddy-integration.json`），`hook_timeout_seconds`（1–120，默认 10）经 `InstallOptions.HookTimeoutSeconds` 原样写入每个 Axivow handler 的 `timeout`，adapter 内不得另立默认常量。配置加载失败时 CLI 跳过 WorkBuddy 安装，不得以 timeout 0 写入 settings。命令 Hook 的 stdin 读取失败或超过 1 MiB 时先向 stdout 输出合法 `{}` 再返回非阻断退出码，避免 WorkBuddy 把空 stdout 当非法 JSON；Claude Code/Codex 同样将 `{}` 视为无意见。
- `internal/adapter/hermes/` 与 `internal/integration/hermes.go` 提供 Hermes Agent 只读发现、`integrations.hermes` shell hook 安装与同步 hook 处理；生命周期 `preview`。`enabled=true` 时向 `~/.hermes/config.yaml` 增量注册命令含 `--managed-by axivow` 的各生命周期事件条目（清单以代码和契约为准）。安装条目、consent、重启和首个事件是不同状态，不得仅因条目已写入就宣称 Hook 已生效；能力上报通过 `CapabilitiesWithSettings` 反映 `enabled=false`。`--config` 未加载时 install 跳过 Hermes（无法确认 opt-in），hook 的 `fail_closed` 也只在 YAML 可读时生效。
- `integrations.cline` 控制 Cline 文件式 Hook 脚本安装：`enabled`（缺省 true）、`install_scope`（`global`|`workspace`，缺省 `global`）、`workspace_roots`（`workspace` 时必填且必须绝对路径）、`manage_hooks_enabled`（缺省 false，只读）。安装器只写入第 2 行为 `# axivow-managed-hook: cline/v1` 的脚本，状态文件 `cline-integration.json` 记录 sha256 与权限；卸载只删除标记与哈希都匹配的文件，冲突时保留并报告，`hooksEnabled` 只在 Axivow 改过且已无自有 Hook 时恢复。安装前必须发现 VS Code 系扩展/CLI/JetBrains/Desktop 安装表面或真实 Hook 运行证据；否则不写任何文件并清理清单中的自有脚本，避免 `~/Documents/Cline/Hooks` 变成产品证据。
- `internal/adapter/cline/` 负责 Cline VS Code 系扩展的文件式 Hook，生命周期 `preview`：按扩展版本（最低 `3.36.0`）、`hooksEnabled` 与 Axivow 自有 `cline-runtime.json` 事件证据逐项上报能力。只注册源码核对基线中已接线的事件；未接线或未实机确认的事件只在能力表标 `unknown`，不注册。`hook:redact` 与 `kill:session` 必须上报 `unsupported`；不得以 VS Code 扩展能力代表 JetBrains/Desktop 等其他表面。逐事件状态以代码、测试和实机记录为准。
- `mods/claude-code/` 是可安装的 observe-only Mods 插件源；插件由 Agent 安装器按官方布局生成到 `~/.claude/skills/axivow-mods/`，并与 Go Agent 统一版本和卸载生命周期。运行时实机验证状态只能由实机记录支撑，历史快照不作依据。
- `internal/{discovery,runtime,transport,spool}/` 按产品维护发现、事件、策略与上传路径（`internal/discovery/` 下按产品分子包）；不得因目录或 adapter 存在推断产品已覆盖，能力必须有测试或实机证据。
- 用户 home 枚举：`app.DiscoveryHomes` 返回守护进程自身 home 加真实用户 home 集合。`discovery.user_homes_glob` 非空时优先使用该 glob；为空且 `discovery.enumerate_user_homes`（缺省 true，`applyDefaults` 写入指针）启用时使用平台默认 glob（macOS `/Users/*`、Linux `/home/*`、Windows `C:\Users\*`），因此以 root/SYSTEM 运行的机器服务默认覆盖每个真实用户。`enumerate_user_homes: false` 时只扫描服务账户自己的 home；共享/隐藏目录、`Guest` 与其他非目录项始终跳过。
- 全用户安装：`axivow-agent install --all-users --config <机器配置>` 由机器服务调用，遍历 `DiscoveryHomes`，跳过 symlink home、未检测到产品的用户，以及机器服务账户自身的 home（root / SYSTEM 等）。服务账户按进程身份识别（Unix `euid==0`、Windows 进程令牌 SID 为 SYSTEM/LocalService/NetworkService），不能按 home 属主判断——Windows 普通用户目录的属主也可能是 SYSTEM；机器级产品安装会让服务账户 home 看起来“已检测到”，但它没有可运行 helper 的交互会话。adapter 通过可选接口 `integration.PerUserInstaller` 声明逐用户安装，`PresenceChecker` 判断产品是否存在，`HomePreparer` 在 root 写入前以用户属主创建 `~/.claude`/skills 等目录。每个用户生成独立 `~/.axivow/agent.yaml`（只含地址与 spool/policy 路径，不含设备令牌或安装密钥），Hook 命令的 `--config` 必须指向该用户配置。成功后注册 per-user helper（macOS LaunchAgent、Linux systemd user unit、Windows `AxivowAgentHelper-<SID>` 交互式计划任务），并写 `.axivow-managed.json` 与机器级 ledger `<state>/user-integrations.json`。helper 以 `<home>/.axivow/helper.lock` 单实例互斥（Unix `flock`、Windows `LockFileEx`）；计划任务与手动启动重复拉起时后启动进程输出提示并退出 0，避免两个 helper 竞争同一份 `helper.json`。`integrations.install_all_users`（默认 false，安装器新装写 true）与 `integrations.user_repair_interval_seconds`（60–3600，默认 300）控制自动修复；macOS/Windows 由机器服务子进程循环，Linux 由独立 `axivow-agent-users.timer` 以 `--if-due` 触发，主服务保持 `ProtectHome=read-only`。周期修复只重装 Axivow 自有条目，缺口以 `AxivowCoverageGap` 上报（reason 使用 `user_hook_missing`/`user_hook_install_failed`/`user_helper_missing`/`user_config_unreadable`，detail 只含产品、阶段与 `platform.HashPath(home)`）。多 home 能力上报在完整 per-user 协议落地前按最差状态聚合，reason 只写 N/M，不写用户名或 home。
- Agent 配置样例位于仓库根目录 `configs/agent.yaml`；入口必须通过 `--config` 加载 YAML，缺文件、未知字段或非法 endpoint 必须使启动失败。
- OS 专属代码位于 `internal/platform/{darwin,windows,linux}/`，通过平台构建约束隔离；通用逻辑不得依赖系统专属包。
- Agent 只依赖 `api/` 共享协议和 Agent 内部包；绝不导入 `backend/internal/`。
- 不在 Agent 中实现平台身份/授权决策的最终权威逻辑；平台策略由 Backend 管理，Agent 执行已确认版本。
- 安装、升级、卸载和服务管理必须可观察、幂等；Agent 支持单命令引导安装、平台远程下发升级、失败回滚和完整本机卸载。卸载移除 Agent 自有服务、程序、凭证、缓存/队列/日志和各 adapter 安装的接入组件，只保留用户及平台明确要求保留的数据，且不得删除无关用户配置。

## 验证要求

- 每个 OS Adapter 声明编译目标、最小 OS 版本、所需权限、采集字段、阻断能力和已知缺口。
- 每个平台至少验证安装、注册、心跳、事件 ACK/断线续传、策略同步、Observe/Block 配置、远程升级回滚和无 Axivow 本地残留的卸载清理路径。
- Go 工具链基线对应最低 macOS 12、Windows 10/Server 2016、Linux kernel 3.2；Probe 使用的原生系统 API 可能要求更高版本，需在兼容矩阵中注明并实机验证。
- 不在未验证 Settings Hook/Mods/Probe 控制点时声称已成功阻断；区分策略下发、adapter 决策、端点确认和效果验证。
- 本地构建：在仓库根目录运行 `go build ./agent/cmd/axivow-agent`；跨平台构建需显式设置 `GOOS`、`GOARCH`，并为每个平台单独验证。
