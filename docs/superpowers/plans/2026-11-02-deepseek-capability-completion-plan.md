# DeepSeek Harness 能力补齐：调研、分步实施提示词与测试方案

> **追记（2026-12-05）**：提交 `bce2394` 已删除本地规则引擎、`agent/internal/integration/ruleexec`、`rulepack` 与评估回执机制。本计划中依赖这些路径的 S04/S05 等验收标准只作历史记录；DSH 当前同步门禁只执行 always-on 自保护联锁，以 `agent/README.md` 的当前状态段与 `docs/architecture/deepseek-harness-adapter-hooks.md` 为准。

## 0. 一句话命题

在固定 Harness 版本、明确用户与 profile、保持事件身份和权限边界的条件下，补齐 DSH 从脚本安装、发现、规则评估、资产关联到页面证据的链路；每项能力只按实际取得的证据声明。

日期：2026-11-03（调研始于 11 月 2 日，文件名保留初始日期）。Axivow 基线：`36e45c7`。Harness 源码核对基线：`ce7073d51254c26cd63b22a60835b8f948deb447`，现有 adapter 版本门槛为 `0.2.2-alpha.2`。

**本文状态：方案完成；S00–S13 的代码实施已于 2026-11-03 完成到 E0/E1/E2；S14 的单 Session 取消已实现本地协议，参数改写与沙箱按证据保持不支持；E3 已在 Linux、Windows、macOS 的 GitHub 托管 runner 完成；规则级内置语义仍按 would_block 保守处理。** 实际改动、测试数量、压测结果与未验证项见 [`docs/superpowers/reports/2026-11-03-dsh-capability-completion.md`](../reports/2026-11-03-dsh-capability-completion.md)。下文仍保留原始方案与提示词，作为契约与验收标准；未完成项不得按已完成读取。

首轮（2026-11-02）只核对本地和上游源码、编写文档；没有安装/运行测试 Agent，没有修改 DSH 用户配置，没有执行下文业务测试。实施轮没有安装真实 Harness，也没有在 VM 上执行安装脚本。

## 1. 定义与记号

### 1.1 对象与证据等级

- DSH：DeepSeek Harness 产品，协议产品名始终为 `deepseek-harness`。在其他 Agent 中使用 DeepSeek 模型，不构成 DSH 安装。
- Endpoint Agent：Axivow 机器探针；注册它只证明设备身份建立，不证明任何产品插件已安装。
- Harness 实例：用户身份、Harness home 和 profile 的组合。CLI、Desktop、SDK 的 home/profile 可以不同。
- Session：持久逻辑会话；run：一次 live Agent 生命周期。同一 Session 恢复产生新 run，idle 不产生新 run。
- E0：静态文件/源码证据；E1：合成单元或组件测试；E2：跨进程及测试库；E3：指定 OS、版本、入口的真实 Harness。较低等级不能推出较高等级。
- 发现：读取安装或配置证据；可见：某个作用域的运行时注册表返回该项；调用：有结构化调用事件。三者分别计数。
- 正文：用户输入、助手输出、工具参数/结果、指令和 Skill 内容。DLP 脱敏不等于获得正文读取权限。

### 1.2 不变量

1. `event_id`、原生 Session/run/工具 ID、源时间和源序号在 helper/CLI 重投中不变。产品与用户之间不共享规则状态。
2. 规则使用脱敏视图，原生事件名保留；canonical 映射只供规则检测，不覆盖存储信封。
3. 控制点的静态接线、决策写出、工具实际没有执行是三种事实。`pending_review/unknown` 不等于 `block`。
4. 不完整快照不得删除旧资产。一个 agent scope 的工具消失不等于该 MCP Server 在整台机器上卸载。
5. 普通 REST、Trace、SSE 和低权限投影使用同一个正文权限规则。正文不得绕经新字段、嵌套字段或原生载荷泄露。
6. 发现器不执行 `!!js`、Skill、MCP Server 或插件。DSH 已加载的运行时服务可被只读观测，不由发现器额外激活。
7. Axivow 业务配置继续使用 YAML。`CC/CGO_ENABLED` 是构建工具参数，不是业务配置入口。

### 1.3 路径和命令约定

下文命令默认在仓库根目录执行；前端命令标明在 `frontend/` 执行。PowerShell 不依赖文件通配符展开，Node 测试逐文件列出。

`reports/<步骤>.md` 指**拟新增**的 `docs/superpowers/reports/2026-11-02-dsh/<步骤>.md`。真实连接信息与凭据放在既有忽略路径或本机受控文件，报告只记脱敏身份、版本、事件 ID、计数和结果。

## 2. 已知与未知

### 2.1 本地缺口及依据

| 项目 | 已核对事实 | 证据/含义 |
| --- | --- | --- |
| 环境 | CGO 关闭，未定位 GCC/Clang；AST 编译探针失败 | tree-sitter 是当前源码构建前置，不能把正在运行的旧二进制当作当前源码构建结果 |
| 容器构建 | Backend Dockerfile 仍强制 `CGO_ENABLED=0` | 装 Docker 本身不能解决该构建冲突 |
| 用户报告 | 获取安装脚本并注册 Endpoint Agent 后没有 DSH | 用户观察，具体部署的首个断点仍须取证 |
| 安装模板 | `install_script_sh.go`、`install_script_ps1.go` 生成的配置不包含 DSH 接入设置；部分成功判定与文案仍依赖 Claude | 源码层已证实的安装入口缺口；不能只在前端补一个名字 |
| 用户环境 | 有运行中的 DSH Desktop；仅观测到 `desktop` profile，未选中 Axivow bundle | 上轮本机只读观察，不作为 VM 验收 |
| 接入默认值 | 样例 `enabled=false/profile=web/binary_path=""` | 与上述 Desktop 不匹配；不能改全仓默认值来代替显式选择 |
| 规则 | DSH handler 直接调用 `runtime.Decide`；无 DSH canonical 分支 | 新 `ruleexec`、内置规则和自保护接入不完整 |
| 能力矩阵 | Backend `product_support.go` 固定列表没有 DSH | 平台逐产品能力展示与 Agent 注册目录脱节 |
| 正文投影 | `runtime/sensitive.go` 只列出 prompt/tool_input/tool_response | DSH output/tool_result 别名需要纳入服务端权限边界 |
| 资产 | DSH discovery 将 skills/mcp_servers/instructions/model_endpoints 标 unresolved | 是当前发现器缺口，不是上游没有这些能力 |
| Skill 关联 | 两段 SQL 限定 PreToolUse 和 tool_name=Skill | DSH 原生调用无法直接匹配 |
| 执行证据 | 告警页面读取 tool_response/error，按工具 ID 查找 | 缺 DSH tool_result/tool_status；跨 run 同 ID 还须防串联 |
| 刷新 | 列表和终端页已接调度器，SessionObservability 未接 | 详情仍只有 active SSE，交付报告对此有过度声明 |
| SSE | 发出 sequence 作为 ID，读取用 observed_at/sequence 游标 | 不能直接补读 Last-Event-ID 就声称续传正确 |

本地关键文件：`agent/internal/adapter/deepseekharness/{hook,event,capabilities}.go`、`agent/internal/integration/ruleexec/canonical.go`、`backend/internal/dlp/product_support.go`、`backend/internal/storage/postgres/skill_linkage.go`、`frontend/src/pages/runtime/alerts/execution-evidence.ts`。

### 2.2 本轮上游调研结论

下表均是固定提交的 E0 证据，尚无 E3 结论。

| 编号 | 上游提供的结构 | 可以据此设计什么 | 不能据此保证什么 |
| --- | --- | --- | --- |
| U1 | [ToolsService](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/tools/src/index.ts) 有 definitions/schemas、作用域、条件激活与 tools/change | 采集注册/作用域工具元数据和定义哈希 | 全部定义都对本次模型请求可见 |
| U2 | [工具管线](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/tools/src/pipeline.ts) 在调度前检查 guard；[契约](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/tools/src/contracts.ts) 定义参数和结果 | 单调拒绝；区分 deny、结果错误和取消 | 执行前原地改写被冻结的参数；对自定义旁路执行器生效 |
| U3 | [Skill 服务](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/skill/skill/src/index.ts) 有 list/get、provider、scope、skills/change | 查询当前胜出的 Skill 元数据；标记 provider/来源 | list 成功就代表所有 provider 完整扫描；可静态找到所有虚拟 Skill |
| U4 | [filesystem provider](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/skill/skill-filesystem/src/index.ts) 定义项目 .dsh/skills、.agents/skills，用户 dshHome/skills、agentsHome/skills，以及 custom/bundled 根 | 有界、可解释的静态 Skill 发现 | 磁盘上同名条目就是本次胜出的条目 |
| U5 | [tool-skill](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/skill/tool-skill/src/index.ts) 注册工具 skill、参数 name；显式调用使用 skill-invocation 来源，目录发布使用 skill-catalog | 区分工具加载、用户显式调用和目录展示 | 目录发布等于一次调用；用户输入中出现 /name 就一定调用成功 |
| U6 | [MCP client](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/mcp/mcp-client/src/index.ts) 有 stdio/streamable-http 配置；[工具桥](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/mcp/mcp-client/src/tools.ts) 持有 serverName/rawName | 静态 server 配置与当前工具定义发现 | 反向拆 mcp__ 字符串可靠还原 server/rawName：长名会截断并附 hash |
| U7 | [指令加载器](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/context/agent-instructions/src/index.ts) 与[配置](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/context/agent-instructions/src/config.ts) 提供候选文件和实际注入来源 | 配置文件存在证据与实际加载证据分开显示 | 扫到 AGENTS.md 就能证明它已进入模型请求 |
| U8 | [Session 类型](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/session/src/types.ts)、[Agent 类型](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/agent/src/types.ts) 有 usage、model/selection、parentSession/origin/delegationDepth | 后续接模型选择、用量与显式子会话事实 | parentSession 一律表示委派；缺 usage 表示零用量 |
| U9 | [Agent runtime](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/packages/core/agent/src/runtime-types.ts) 有 cancel/whenIdle 和 pre-step 的 modelSelection | 研究精确 Agent 取消与进入模型前的选择检查 | 单调用 cancel 就已完成远端单会话 Kill Switch |

环境参考：[上游 package.json](https://github.com/deepseek-ai/deepseek-harness/blob/ce7073d51254c26cd63b22a60835b8f948deb447/package.json) 要求 Node >=24.9.0，源码开发锁 pnpm@11.28.5。Axivow 前端继续使用自己的 npm/package-lock，不因此换包管理器。

### 2.3 外部假设和作废条件

需要独立测试 VM、能连接测试 Control Plane 的地址、指定 DSH 制品及可用模型测试入口。缺少任一项时，可继续 E0/E1 文档与合成测试，但不能填写对应 E3 通过。

现场版本与固定提交不一致、实际使用自定义 executor、动态配置无法解析、profile 选错时，相关映射保持 unknown，重新做 S01 对照；禁止直接扩大支持版本范围。

## 3. 核心论证

1. **先分离发现与安装。** 未开启插件也应该能发现已有 DSH 安装或 profile；不能因为没有插件事件而把产品从端点页隐藏。
2. **先修权限再增加正文消费方。** 否则新页面即使正确展示，也可能突破已有权限边界。
3. **先冻结身份与幂等再接有状态规则。** Backend 的去重只能防重复入库，不能阻止端点规则在重试时重复累计预算或改写状态。
4. **先接共同规则入口再列能力。** Agent 实际执行范围与 Backend product_support 必须来自同一份可检查映射，且能力依赖版本、安装状态和验证证据。
5. **静态与动态资产分别证明。** 静态扫描证明“配置存在”，运行时证明“某 scope 可见”；只有确定来源映射才能关联 MCP Server 或 Skill 版本。
6. **展示绑定原始证据。** 工具结果以 Session/run/tool ID 配对；Skill 关联以调用事实和来源版本配对；禁止用规则命中代替执行结果。
7. **刷新补可发现性，游标补续传效率。** 按源时间排序的 SSE 会漏掉游标之前的迟到事件，因此详情完整重查仍须保留。

## 4. 奇点与反例

| 反例 | 错误结论 | 本方案要求 |
| --- | --- | --- |
| DSH 只有 Desktop，自带 CLI 不在 PATH | 未安装 DSH | profile/桌面安装证据可显示“发现，CLI 未定位” |
| 用户只装 DSH，没有 .claude | 安装脚本失败 | Endpoint 注册、DSH 集成、可选产品结果独立，不用 Claude 文件作全局成功条件 |
| 有 desktop profile，配置默认 web | 注册成功所以已保护 Desktop | 显示实际选中 profile，拒绝把写入 web 计为 Desktop 生效 |
| 两个 run 都使用 call-1 | 取第一个结果 | 按内部 Session + run + tool ID 配对；身份不足显示不确定 |
| helper 已执行规则但响应丢失，CLI 回退 | 再累计一次调用/预算 | 同事件复用规则回执；并发序列化并校验 payload 一致性 |
| 未授权用户请求 tool/result | 已 DLP，可以返回全文 | tool_result、output 等同样受正文权限控制 |
| Skill catalog 有 release-notes | 已调用该 Skill | 只记“可见”；需要工具加载或结构化显式调用事实 |
| MCP 名称被归一化或截断 | 按 __ 拆出 server | 未取得来源就不归属，保留 unassigned 和覆盖原因 |
| 注册表缺少一个工具 | 从全部资产中删除 | 仅撤销对应 runtime/scope 可见性；磁盘安装资产不受影响 |
| 迟到事件源时间早于 SSE 游标 | 续传保证完整 | SSE 不保证此类完整性，周期完整重查补齐 |
| cancel 返回后后台 job 仍运行 | 单会话终止完成 | 记录请求/接收/静止/超时，单独列后台进程边界 |

## 5. 最小实施方案

### 5.1 执行顺序与交付纪律

推荐顺序：`S00 → S01 → S02 → S03 → S04 → S05 → S06 → S07 → S08 → S09 → S10 → S11 → S12 → S13`。S14 是有明确边界的扩展研究，不阻塞会话与已确认功能的交付；若声称“全部扩展能力已支持”，则也必须通过 S14。

阶段依赖：S04/05 共同完成规则；S06/07 共同提供资产；S08 依赖资产身份；S09 依赖 S02；S11 不替代 S10；S13 必须覆盖用户从安装脚本注册的实际入口。

每步提示词都与下面的“通用前缀”一起交给实施者；建议一次只执行一个步骤。新开会话时同时提供本文件与上一步报告。未开始的步骤不能标完成；失败不能用删除用例或扩大 skip 解决。

**通用前缀（复制到每步提示词前）：**

```text
在当前 Axivow 工作目录执行指定步骤。先阅读根 CLAUDE.md、所属模块 CLAUDE.md/AGENTS.md、docs/architecture/development-workflow.md 和本方案。
先输出不超过8行：目标、输入输出、不变量、失败条件；再声明本步文件范围。
先确认git状态与前一步证据，不覆盖他人改动，不创建worktree，不提交/推送/部署。
只修改本步分配文件；共享契约先由本步指定消费者核对，生成物用生成命令更新，不手改。
真实Agent/DSH安装、事件、策略和卸载仅在专用VM；本机只做合成单测、构建和静态检查。
业务配置只读YAML，秘密只用文件引用；不要输出模型配置、凭据或会话正文。
将源码实现、测试执行、实机通过分开报告。测试列表必须有最小正例和反例。
测试名带Proposed的是拟新增用例；实施时改成真实用例名，逐项核对实际执行数量，禁止零用例通过。
每步写 reports/<步骤>.md：提交基线、文件清单、接口变化、实际命令/执行数量/结果、未验证项、下一步输入。
```

### S00：准备可构建、可验证的环境

**责任/范围：** 构建维护者；`deployments/docker/Dockerfile.backend`、必要构建说明、测试 VM 的受控配置。安装器文件已在上轮下载，安装不属于本文已完成内容。

**实施方案：**

1. 记录本地/VM OS、Go、Node、包管理器、C 编译器、CGO 和数据库版本。先运行只编译不执行的 AST 探针，区分环境错误与代码错误。
2. Windows 原生使用 MSYS2 UCRT64 GCC；按照[官方说明](https://www.msys2.org/)安装 `mingw-w64-ucrt-x86_64-gcc`。仅在构建进程指定编译器和 CGO，不盲改整机环境。
3. 将 Backend Docker 构建改为具有 C 工具链的 builder 和 `CGO_ENABLED=1`；用依赖检查决定含 C runtime 的运行层，不把动态程序继续复制进不兼容 static 镜像。版本与镜像摘要在真实构建时锁定，不能虚构 digest。
4. 构建 API/Worker，记录源码 revision 与构建时间。启动 Worker 只连接测试库；不消费现有业务库队列来验收。
5. 前端 Vitest 使用浏览器模式，需要安装 Playwright Chromium。准备独立测试库；检查现有测试清库行为，不得指向 `axivow` 业务库。
6. DSH 源码若需构建，遵守上游锁定 pnpm；仅运行发布包则不要求克隆整仓。沙箱 Docker/runsc 不是本步骤的强制前置。

**提示词：**

```text
执行 S00。修复“当前源码不能在现有CGO设置构建”的环境与镜像路径。
先验证tree-sitter编译失败原因，再按官方MSYS2 UCRT64步骤准备GCC；不要通过禁用AST或删除依赖获得通过。
为Backend镜像启用CGO，并验证最终运行层能加载真实构建产物依赖。
构建API/Worker与Agent，记录revision；准备专用测试库、VM和Chromium，给出可重复构建命令。
保留当前业务数据库和运行服务；只有明确的测试配置才可启动Worker。
交付环境清单、构建日志与S00报告；没有VM则明确E3未执行，继续允许后续合成测试。
```

**测试详情：**

| 用例 | 操作 | 通过标准 |
| --- | --- | --- |
| ENV-1 | CGO=1 编译 AST | 不再出现 bindings 被排除；运行 AST 单测有实际用例 |
| ENV-2 | CGO=0 对照构建 | 明确报告不兼容，不给出“AST已启用”的结论 |
| ENV-3 | 容器内启动 API/Worker | 无缺动态库错误；连接隔离测试库成功 |
| ENV-4 | 浏览器测试发现与执行 | Chromium 可启动，目标文件与用例数均非零 |
| ENV-5 | 错误 Secret 路径 | 启动失败且日志不含 Secret 值 |

```text
go env CGO_ENABLED CC
go test ./backend/internal/assessment/astscan -count=1
go build -o bin/axivow-backend-check.exe ./backend/cmd/axivow-backend
go build -o bin/axivow-worker-check.exe ./backend/cmd/axivow-worker
go build -o bin/axivow-agent-check.exe ./agent/cmd/axivow-agent
```

以上 `.exe` 为 Windows 示例，Linux 改为对应输出名。在 `frontend/` 执行 `npx playwright install chromium`，再执行实际目标 Vitest 文件；安装浏览器成功不等于用例通过。

### S01：冻结扩展契约、能力等级与夹具

**责任/范围：** 契约维护者；`api/events/v1/`、必要 OpenAPI 源、DSH 两份架构文档、拟新增 `agent/internal/adapter/deepseekharness/testdata/capabilities/`。消费者为 Agent/Backend/Frontend，顺序修改共享文件。

**实施方案：**

1. 对现场 DSH CLI/包版本与 U1–U9 做差异表。Desktop 文件版本不能替代 CLI 版本。固定两种测试 profile：真实使用的 `desktop`，以及隔离的 `web`。
2. 冻结 native→canonical 表：`tools/pre-execute→tool.before`，`tool/result→tool.after`；输入意图只从真实用户输入取，不能把混有工具文本的整段 pre-step messages 当新用户意图。
3. 新增可选 `skill_invocation` 结构：schema_version、name、provider、source_path/content_hash（有证据才填）、invocation_kind、outcome、occurrence_id。值区分 attempted/loaded/failed；目录展示不产生调用。
4. 冻结资产 observation 子契约 `axivow.deepseek-harness.inventory/v1`，用现有 bridge/v2 携带内部观察事件 `AxivowInventoryObservation`。定义 snapshot_id/runtime_id、profile、scope、generation、part_index/part_count、complete、items、coverage。它不属于策略控制点。
5. 冻结规则回执键、状态生命周期、游标版本、正文路径注册表及兼容策略。不存在于旧端的新观察事件降级为覆盖缺口，不重发为同步事件。
6. 明确行为变更：现有 DSH 虽上报 pending_review 仍可能输出 deny；接新规则后，未验证策略/内置规则使用 observe/would_block。可用性 `fail_closed` 独立于规则验证等级；不得用它提升能力声明。自保护同样以实际可验证控制点为上限。
7. 每项夹具标注 `synthetic` 或 `captured_on_vm`，后者记录版本、入口和采集过程。夹具不含凭据或真实正文。

**提示词：**

```text
执行 S01，只冻结契约和夹具，不实现业务。
逐项核对本方案U1-U9与实际版本，输出事件/工具参数、来源标记、作用域和控制语义表。
为skill_invocation、inventory/v1子载荷、规则回执、正文权限和SSE游标写出字段及兼容约定。
列出每个字段的生产者、消费者和缺失时行为；无来源证据的MCP归属不得标matched。
为pending_review仍输出deny的旧行为写清迁移说明；未验证规则应would_block，自保护和fail_closed不能越过能力边界。
保留已有Session/run和Protobuf编号。需要生成物时运行仓库生成命令。
输出可供各模块实施的契约表、正常/反例夹具与S01报告。
```

**测试详情：** schema 正例/缺必填项/未知版本；无 Session 的 inventory 合法且不造 Session；带 Session 的 v2 缺 run 非法；未知新事件在旧端产生 gap；既有 v1/v2 会话夹具仍可读。核对 `api/gen/` 无无关手改。

拟新增 `contracts_test.go`，用例名前缀 `TestDSHContract`：正确的分片数量、schema版本与scope能通过；part_index越界、重复片内容冲突、任意目标写入路径、未知枚举必须失败。执行 `go test ./agent/internal/adapter/deepseekharness -run 'TestDSHContract|TestV1|TestV2' -count=1 -v`；先确认夹具文件数与表驱动case名称，不能只有现有v1/v2测试执行。

**完成条件：** 任一消费者无需猜测缺失值、身份与策略等级；所有新增结构都有明确版本。

### S02：先统一 DSH 正文权限投影

**责任/范围：** Backend；`backend/internal/runtime/sensitive.go`、现有投影测试、HTTP Trace/SSE 权限测试。正文路径如有契约变化由 S01 先登记。

**实施方案：** 将 `output/tool_result` 与已有正文别名纳入共同投影；新增结构中可能含正文的路径按字段注册，不按页面删字段。无权限时 Raw/native payload 始终不可见；无法解析的 normalized JSON 使用保守空投影并记录缺口，不能回传未检查数据。保留调用 ID、run、状态、计数等非正文证据。

**提示词：**

```text
执行 S02。先补服务端正文权限，不修改前端以假装解决。
审查所有DSH normalize字段，给output/tool_result及本轮新正文路径建立统一权限投影；REST、trace、SSE使用同一规则。
保留非正文身份和结果状态；无权限时不返回native payload，解析失败不透传原值。
用合成秘密哨兵分别测试有/无runtime:read_sensitive和跨组织请求；测试不连接真实模型。
保持现有DLP reveal权限与审计流程，正文授权不由脱敏状态替代。
输出S02报告，逐项说明哪些字段仍可见以及原因。
```

**测试详情：**

| 用例 | 输入/请求 | 预期 |
| --- | --- | --- |
| PRIV-1 | 有权限读取 prompt/output/tool_input/tool_result | 返回各自脱敏值，不返回 captureOriginal 样本 |
| PRIV-2 | 无权限读同事件 | 正文路径全部消失，ID/run/tool_status仍在 |
| PRIV-3 | 普通 REST、trace、SSE | 三者权限结果一致 |
| PRIV-4 | 另一组织的 Session/游标 | 404 或既有拒绝语义，不返回正文 |
| PRIV-5 | 无效 JSON、嵌套正文别名 | 保守处理，不回退原文 |
| PRIV-6 | 前后投影对照 | 不修改输入对象，避免高权限缓存污染低权限响应 |

命令：`go test ./backend/internal/runtime -run 'Project|Sensitive' -count=1`；HTTP 用例拟新增 `TestDSHContentProjection*`，实施后用真实名称执行并确认非零。

### S03：补“脚本注册 Agent 后没有 DSH”的发现与安装入口

**责任/范围：** 集成维护者顺序协调 Backend/Agent/Frontend；`backend/internal/transport/http/{installer,install_script_sh,install_script_ps1,installer_test}.go`，必要卸载模板；`agent/cmd/axivow-agent/`、DSH discovery/install/capabilities；`frontend/src/pages/endpoints/install-drawer.tsx` 与 AIInventory 模型/测试。

**实施方案：**

1. 在 VM 复现用户原操作，保留获取脚本的 URL、下载制品版本/hash、实际运行 Agent 的 revision。检查“发布目录还是旧制品”这个独立断点；不能只重新编译开发目录。
2. 逐层核对：脚本生成的机器 YAML → 普通用户 YAML → Agent registry → shouldInstall → DSH discovery → 能力上传 → Backend 产品集合 → 页面筛选/分组。输出首个断点与后续未验证层。
3. 只读发现不依赖 enabled 或插件事件。找到 profile/桌面安装但 CLI 未定位时，显示“发现，CLI 未定位/未启用”，而不是完全消失或已保护。只找到 DeepSeek 模型配置不能创建 DSH 产品。
4. 通用脚本的成功条件分为设备注册、服务启动和逐产品集成结果。移除“必须存在 .claude/settings.json 才算成功”的全局假设；没有任何支持产品仍可以完成 Endpoint 注册。
5. 保持默认 opt-in=false。安装流程提供**明确选择** DSH 的引导，展示实际 home/profile/CLI。普通安装保持发现模式；用户选择后才把 DSH 段通过 YAML 序列化写入相应配置，再运行产品专属 install。可通过下载可审阅配置或脚本终端交互提供选择；不得用环境变量偷偷开启集成。
6. 本步骤固定先实现脚本终端引导：Unix 从控制终端读取，Windows 使用交互输入；非交互场景接受受控 YAML 安装配置文件，否则维持 disabled 并打印后续配置步骤。不得从管道脚本 stdin 误读注册码或 profile。
7. root/SYSTEM 只负责机器服务；针对真实用户解析 home、权限与 CLI。逐用户 profile 不一致时，按实例状态报告，不能全部套用管理员的 APPDATA。
8. 对 Windows npm shim 做实测；Desktop 只有 JS 入口而无可执行 CLI 时，先提供能稳定 exec 的受控 launcher，或在 S01 扩展“可执行程序+参数数组”的 YAML 契约。不要把整段命令塞进 binary_path 字符串。
9. 安装成功必须核对 profile 选择、解析目录和全部模块；复装/升级保留未知配置；卸载只清理自有 bundle。更新“注册并安装 Agent”抽屉的 DSH 接入提示与状态解释，不能把终端说明写成产品全部已保护。

**提示词：**

```text
执行 S03，重点复现用户“获取安装脚本命令，注册为Endpoint Agent后没有DSH”。
从真实发布制品和脚本开始逐层取证，不只检查源码；区分没有产品发现、未启用、未安装、未激活和页面过滤。
修复shell/PowerShell模板中Claude专属成功判定，使仅装DSH的端点可注册并显示产品。
DSH disabled时保持只读发现；通过终端明确选择或受控YAML安装配置开启DSH，不修改默认opt-in规则。
先覆盖desktop profile、自带CLI与npm shim，正确解析真实用户；不在root/SYSTEM的home中误装。
补安装抽屉说明、逐产品结果和升级/卸载回归；前端写组件前查询项目规定的antd信息。
仅在专用VM执行安装脚本，报告安装后首个事件和产品能力状态；没有事件不能写“已激活”。
```

**测试详情：**

| 用例 | 环境/操作 | 通过标准 |
| --- | --- | --- |
| INSTALL-1 | Windows 仅有 DSH Desktop，没有 Claude | 设备注册成功；端点页可见 DSH 发现证据 |
| INSTALL-2 | disabled、profile只有desktop | 不写 bundle；显示未启用，不能假装 web 已保护 |
| INSTALL-3 | 明确选择desktop接入 | 用户 YAML 与实际 profile 一致；index.js/session.js/bridge.json完整 |
| INSTALL-4 | SYSTEM/admin与使用DSH的用户不同 | 发现、安装、helper与spool属于目标用户，其他用户不受影响 |
| INSTALL-5 | 旧制品不含adapter | 脚本报告制品版本不满足，不能用新版页面掩盖旧Agent |
| INSTALL-6 | 无 CLI、版本过低、版本未知 | 分别报告原因；低版本拒绝；未知版本不升级支持声明 |
| INSTALL-7 | 复装、升级、禁用后卸载 | 无重复设备/重复bundle；仅删自有条目，用户插件不变 |
| INSTALL-8 | profile/路径含空格、中文、引号 | YAML可解析，命令以参数数组执行，无额外命令执行 |
| INSTALL-9 | Linux/macOS仅DSH、无 .claude | 不受Claude成功判定阻塞；验证真实用户home |

单测：`go test ./agent/cmd/axivow-agent ./agent/internal/adapter/deepseekharness ./agent/internal/discovery/deepseekharness -count=1`。模板测试：`go test ./backend/internal/transport/http -run 'TestInstallScript|TestDSHInstaller' -count=1`。语法检查不算脚本 VM 执行通过；本机不执行模板。

### S04：接入共同规则入口，并保证重试不重复改变规则状态

**责任/范围：** Agent；DSH `{hook,event}.go`，拟新增 `rules.go/rules_test.go/evaluation_receipts.go`；`integration/ruleexec/canonical.go` 及必要分拆；`runtime/selfprotect*.go`、rulepack 状态接口及测试。

**实施方案：**

1. 建立只读 canonical 视图。工具 gate 映射为 PreToolUse；tool/result 映射为 PostToolUse 并只在检测视图补 tool_response；存储仍用原生 tool_result。
2. 先支持有源码证据的 bash(command)、read/write/edit(file_path)。apply_patch、pwsh、持久shell、run_code、浏览器工具和未知工具先报事实覆盖缺口，不复用不匹配的 Bash 规则。
3. `normalized.Fields` 在调用规则前替换为同次 DLP 的输出字段。平台分类使用该次 Matches；禁止原文另送规则结果或日志。
4. 统一调用 ruleexec，保留 findings、coverage、self_protection、实际动作与 would_action，写入现有决策关联。两个控制点保留，观察事件绝不因canonical别名升级成同步。
5. 状态键包含 product、用户、instance、native Session、run；明确定义跨run是否继承。首版只在同run共享，不推断恢复后的意图/污点仍有效。
6. 对同一有状态键串行化读改写，进程间用有界文件锁；对不同key保持独立。新增持久回执：事件ID+输入摘要对应首次有效策略revision和决定，helper响应丢失后的CLI回退复用，不再次累计资源/usage。
7. 回执、规则状态和计数采用可恢复的同一状态提交边界。重放不重新计数，但可以重写同ID spool记录由Backend去重。receipt超界/过期且无法证明是否处理时，报告replay_unknown，不把它当全新事件计数；限制承诺为已声明的保留窗口。
8. 一个调用可能同时产生 gate/tool-call/工具结果，规则计数与一次操作的身份应分开；同一用户消息出现在user/message和pre-step时只写一次意图。输入摘要只用于一致性，不保存正文。
9. 自保护只保护已确认的Axivow安装/状态路径和自有bundle文件。不能把整个.dsh或所有plugins都判为禁止修改。未验证同步点设置BlockUnsupported，避免always-on绕过验证等级。

**提示词：**

```text
执行 S04。让DSH使用ruleexec，不复制规则判定逻辑。
先写DSH事件/工具/字段canonical映射测试，初版仅支持已确认bash/read/write/edit；未知工具显式coverage。
确保规则接收到同次DLP的字段视图；保留原生事件与ID，输出findings/coverage/决策关联。
实现复合run状态键、跨进程读改写锁和持久评估回执，验证helper已处理但响应丢失后CLI回退不会重复计数。
未验证的策略和内置规则保持would_block；自保护不得因always-on越过BlockUnsupported。
测试每个反例，保留其他adapter行为；报告回执窗口、溢出/损坏/重启语义与S04结果。
```

**测试详情：**

| 用例 | 合成输入 | 预期 |
| --- | --- | --- |
| RULE-1 | bash参数为下载后执行文本；仅解析不执行 | 命中download_exec；未验证状态仅would_block |
| RULE-2 | bash参数为普通echo | 不命中危险命令；不把未支持工具归类为安全 |
| RULE-3 | 同event_id helper→CLI，两进程并发 | 一次状态更新、相同首次决定/策略revision，无死锁 |
| RULE-4 | 同event_id不同输入摘要 | 拒绝复用，coverage；不覆盖既有回执 |
| RULE-5 | 两profile/用户/run同call-1 | 状态与决定独立，不相互污染 |
| RULE-6 | 只读用户意图后写文件；tool结果中含相同意图文本 | 只记录真实用户意图；结果内容不得伪造意图 |
| RULE-7 | 状态损坏、锁超时、receipt淘汰、进程重启 | 显式未检查/重放不确定，不计成正常新调用 |
| RULE-8 | 修改自有bundle与修改用户其他plugin对照 | 仅前者可命中自保护；验证等级限制仍生效 |
| RULE-9 | 秘密哨兵出现在prompt/命令 | 普通findings/spool/回执不含原文 |

```text
go test ./agent/internal/adapter/deepseekharness ./agent/internal/integration/ruleexec ./agent/internal/runtime/rulepack ./agent/internal/runtime -count=1
node --test agent/plugins/deepseek-harness/test/plugin.test.mjs agent/plugins/deepseek-harness/test/session.test.mjs
```

使用 `-race` 的测试在支持且已配C工具链的系统执行；不以不支持race的交叉编译替代并发测试。

### S05：补 Backend 产品能力矩阵与规则展示

**责任/范围：** Backend DLP与Agent能力消费者；`backend/internal/dlp/product_support.go` 及测试、必要接口说明、DSH capabilities与契约对照测试。Frontend原则上消费现有product_support，不再写一套白名单。

**实施方案：** 增加DSH的canonical映射；逐规则检查事实是否可见。S04支持的工具事实可先显示unknown/observe；没有映射的模型切换、委派、usage不能随tool.before一起变block。静态规则支持与具体端点安装状态分别展示；只给完成E3的精确控制面提升验证级别，未知版本保留unknown。

**提示词：**

```text
执行 S05。将deepseek-harness加入Backend逐规则产品能力矩阵，并与S04真实映射做一致性测试。
区分事件存在、事实可见、控制点同步、版本已核对、运行已验证；不要简单给全部规则复制Claude的block状态。
缺失的model/usage/delegation等依赖必须给具体原因；unknown版本或未安装不能显示已保护。
前端沿用product_support通用展示；若存在隐藏产品的白名单则去掉硬编码并补回归。
输出每条规则DSH支持表、兼容说明和S05报告。
```

**测试详情：** 枚举全部内置规则，DSH均有非空状态与原因；未知工具/缺字段不显示可block；全局block配置不能提升不支持产品；Claude/Codex等原结果不变；Agent/native映射与Backend控制点表不漂移。命令：`go test ./backend/internal/dlp ./agent/internal/integration/ruleexec -count=1`。

具体断言：未验证tools/pre-execute不能返回block；版本未知不能返回verified；缺user意图时goal_drift不得完整支持；缺usage时usage_budget不是零预算通过；无parent来源时delegation为unsupported/unknown。拟新增 `TestDSHProductSupportMatrix` 遍历完整目录、`TestDSHCapabilityParity` 对照两端映射；禁用某条规则不能让产品从矩阵消失。

### S06：实现确定来源的静态资产发现

**责任/范围：** Agent inventory；拆分DSH discovery为聚焦文件，如拟新增 `skills.go/mcp.go/instructions.go/models.go`，必要安装证据探测和作用域合并测试。已有文件过长时不继续追加职责。

**实施方案：**

1. 对U4定义的默认根做有界扫描；custom/bundled根必须来自静态可解析配置或运行时明确报告。支持目录包和flat Markdown，保留源路径与内容哈希。
2. 磁盘发现保留同名多来源条目；rank只解释优先级，缺少实际scope不能宣布某个条目已被模型加载。虚拟/远端Skill不猜本地文件。
3. 对已知MCP插件行读取非动态配置的serverName、transport、可执行程序和经过脱敏的目标；只采集env/header键名。动态表达式标unknown，禁止执行或自行连接server。
4. 指令资产记录AGENTS/CLAUDE及已配置候选路径/哈希；local候选也按正文与秘密边界处理，默认不上报内容。静态“存在”与运行时“已加载”分开。
5. 模型资产只从已确认供应商配置的非秘密字段提取路由/端点。禁止读取`.credentials.yaml`凭据值；解析不了就保持unresolved。
6. 合并完整性按用户/profile/根/scope进行。需要保留 `found.Scopes` 的地方同步修改 app 聚合；当前后端粒度不足时保持Complete=false，不通过放大完整性删除资产。
7. 有路径且获授权的Skill内容走现有独立归档上传，不走事件DLP改写。flat Markdown可以原字节放进单文件归档，保留原始路径映射；虚拟Skill没有归档时显示内容未采集。

**提示词：**

```text
执行 S06。依U4/U6/U7及固定版本实现DSH静态Skill、MCP配置、指令和模型端点发现。
读取明确根和静态配置，不执行!!js、不启动server、不读取凭据值，不靠文件名猜模型供应商。
保留同名多来源、版本/hash和scope完整性；修改app聚合时保留各profile结果。
已授权的本地Skill复用既有内容归档上传；不把静态安装等同当前加载，不给虚拟Skill伪造本地路径。
保持产品无关Asset类型，写临时目录夹具测试和S06报告。
```

**测试详情：** 用户/项目/shared/custom/bundled根；同名遮蔽；flat/目录包；不存在与拒绝读取；跨profile同名资产；`!!js`含副作用表达式但计数器不变；符号链接/路径越界；含秘密的header/env只留下键名；局部扫描失败不删除其他scope资产。命令：`go test ./agent/internal/discovery/deepseekharness ./agent/internal/inventory ./agent/internal/app -count=1`，报告明确哪些app既有平台用例无法在当前OS执行。

拟新增 `TestDSHStaticSkillRoots`、`TestDSHDynamicConfigNotExecuted`、`TestDSHScopeFailureDoesNotRemoveOtherAssets`。每项在t.TempDir中创建根、manifest和合成内容，扫描前后比较文件hash与伪执行计数；assert资产product/source_scope/source_path/hash和Complete/Reason。E2再将两次快照送测试库：第一次完整含A/B，第二次仅A成功、B读取失败，B必须保留并标缺口。

### S07：实现运行时目录观察和 MCP 工具基线

**责任/范围：** Agent bridge/inventory；拟新增插件 `inventory.js` 及测试，更新npm files/Go embed；DSH内部inventory观察处理、固定位置cache；`app/discovery.go`、`discovery/mcptools`的产品参数化。完整MCP来源增强另需上游维护者。

**实施方案：**

1. 在工具/Skill服务就绪后和 `tools/change/skills/change` 后合并触发查询；慢服务有超时/取消；限制并发。服务缺失不让bundle整体加载失败。
2. registry定义与step实际可见集合分开。普通definitions只能标registered/visible_in_scope；已有pre-step的toolSet未取得时，不声称model_visible。
3. 只发送名称、来源元数据、稳定定义哈希、字节数、截断与覆盖说明；描述/输入schema正文默认不发送。哈希在本地按明确canonical算法计算，不执行回调，不把序列化异常当空定义。
4. `AxivowInventoryObservation` 在handler中独立分支处理，不能进入runtime.Decide或造Session；写固定用户cache，不使用载荷提供的目标文件路径。复用现有helper认证、CLI回退和上传身份。
5. 分片每片不超过现有信封预算；snapshot_id+scope+generation归并，只有全部片到齐、未截断、来源证明完整才能完成该scope。半份不替换上一完整代；旧generation不覆盖新代。过期缓存显示stale，不产生安装移除。
6. MCP基线改为product参数与隔离文件/命名空间，兼容读取旧Claude基线。所有asset ID/source key含product与scope，DSH不能借用Claude归属。
7. **不改上游的首版：** 发布普通工具定义观察；MCP来源不确定时放unassigned，不能仅凭`mcp__`前缀创建已确认的mcp_tool或server关系。可做工具公共名与定义hash变化的有限观察，不能把该结果冒充完整MCP风险核对。
8. **完整MCP来源分支：** 在独立Harness checkout对mcp-client加只读观察扩展，发布服务器scope、generation、publicName、serverName/rawName与定义hash；名称映射使用已持有的真实值，禁止反向拆串。事件名如`axivow/mcp-catalog`是本方案新增扩展，当前上游不存在。事件发送不改变连接、注册和执行结果，不包含headers/env值。
9. 如采用分支8，锁定fork提交及制品，单独运行上游回归；生产DSH未包含该扩展时保持首版能力，不能隐藏依赖。无需篡改上游私有表或monkey-patch全局register。

**提示词：**

```text
执行 S07。实现可选服务注入的inventory.js，用tools/skills服务做有界只读观测。
按S01协议经过helper/CLI发送内部inventory观察，handler落固定per-user cache，再走现有资产上传；不生成伪会话。
实现分片generation完整提交、旧代隔离、过期说明、产品化MCP基线及Claude旧格式兼容。
先完成不改上游版本：无法确认MCP来源的工具显示unassigned，不拆mcp__恢复rawName。
另为“完整来源”准备独立上游mcp-client只读扩展补丁和回归，锁定fork制品；未包含扩展的产品继续降级。
列出注册集合与本次模型可见集合的差别，更新files/embed/安装包完整性测试。
交付首版和增强分支各自的能力声明、S07报告。
```

**测试详情：**

| 用例 | 输入/动作 | 预期 |
| --- | --- | --- |
| INV-1 | change连续触发、服务慢/卸载 | 查询合并，无无限任务，无未处理拒绝 |
| INV-2 | 同名工具在两scope定义不同 | 独立hash/资产；不全局覆盖 |
| INV-3 | snapshot缺片、乱序、重复、超限、HMR旧代 | 不发布伪完整目录，不删除旧安装资产 |
| INV-4 | 条件工具注册但本step未admit | 不能标本step模型可见 |
| INV-5 | MCP长名/非法字符归一化 | 来源未知保持unknown；增强事件提供真实映射后才关联 |
| INV-6 | 普通plugin伪造mcp__前缀 | 不因名字自动当作MCP Server工具 |
| INV-7 | hash/描述中含合成秘密 | 原文不出cache/spool/普通日志 |
| INV-8 | 旧Claude基线、DSH新基线并存 | Claude结果不变，产品隔离 |

Agent命令：S04的Node两文件命令加拟新增 `agent/plugins/deepseek-harness/test/inventory.test.mjs`；`go test ./agent/internal/discovery/mcptools ./agent/internal/adapter/deepseekharness ./agent/internal/app -count=1`。上游增强补丁在Harness根目录依上游脚本准备native依赖后，运行 `pnpm exec vitest run packages/mcp/mcp-client/tests` 并记录非零收集数；不把补丁文件存在当作产品已包含它。

### S08：实现可解释的 Skill 调用与告警关联

**责任/范围：** Agent+Backend+Frontend消费者顺序修改；插件Skill来源观察、normalize、`backend/internal/storage/postgres/skill_linkage.go`、领域类型和HTTP测试、必要API契约；现有Skill详情与告警关联组件。

**实施方案：**

1. 工具`skill`参数`name`先产生attempted，只有对应成功结果或已确认加载事件才标loaded，失败保留failed。
2. 用户显式调用依赖结构化 `source.kind=skill-invocation`；目录发布`skill-catalog`只记可见。模型正文中的相同文本不触发关联。
3. 工具事件与来源事件若表达同一调用，用稳定occurrence_id归并；无法证明是同一次就保留独立证据和不确定性，不按时间接近强并。
4. 原生来源只给name而不能确定provider/path/version时，候选可以列出，不能挑选当前磁盘同名版本冒充历史调用版本。完整MCP/Skill元数据桥提供胜出来源后再增强。
5. SQL增加产品无关 `skill_invocation` 读模型，兼容旧Claude条件；两段查询使用同一抽取规则。按组织、端点、产品、实例、scope、Session关联；run保留，不从别人的同名资产补证据。
6. 展示attempted/loaded/failed与ambiguous。沿用“同会话调用不证明导致告警”的说明；已有分页计数语义不变。

**提示词：**

```text
执行 S08。把DSH skill工具加载与结构化skill-invocation来源转换为S01定义的调用事实。
Skill catalog、普通文本、失败加载分别处理；成功加载必须有结果证据，同次调用多事件避免重复计数。
改造Skill正向调用记录与告警反向关联的共同查询，不复制两套条件，不按同名自动认定来源版本。
保留Claude历史记录、分页、租户隔离和ambiguous候选；缺provider/hash时明确未知。
在独立测试库构造同名跨用户/profile/组织与版本变化反例，更新前端状态展示和S08报告。
```

**测试详情：** 成功skill(name)；未知Skill失败；显式调用；仅catalog；来源字段由文本伪造；同事件重投；版本在调用后变化；两个候选；跨组织/端点/产品同名；工具与显式路径不可误去重；旧Claude计数保持。命令：`go test ./backend/internal/storage/postgres -run 'Skill.*Invocation|Alert.*Skill|SkillLinkage|DSHSkill' -count=1`，HTTP对应新用例显式执行；测试库准备方式按现有fixture，禁止接生产库。

拟新增表驱动 `TestDSHSkillInvocationEvidence`：一次成功工具加载的attempt/result关联为一次loaded，失败为failed且不算loaded，catalog为零调用；同occurrence重投计数不变。`TestDSHSkillVersionAmbiguous`：调用时没有hash、扫描时已换版本，结果不得声称旧调用使用新版本。双向接口同一fixture必须返回一致的occurrence总数、状态和候选集合，非本组织请求按现有404/403语义拒绝。

### S09：补 DSH 告警执行证据与 run 隔离

**责任/范围：** Frontend证据解析；`execution-evidence.ts`、其测试、相关展示组件与必要服务类型。Backend如新增只读字段先经过S01。

**实施方案：** 保留Profile角色驱动；兼容tool_result/tool_response，但按产品契约选择，不能用字符串包含failure作为唯一失败依据。DSH以tool_status和明确interrupted证据解释，缺状态就unknown。工具身份至少绑定内部Session+run+NativeToolID；缺run且同ID多候选时显示歧义。受限内容与未采集内容分别显示，`AxivowToolOutcome`只是策略命中调用的补充，不再制造第二个工具结果。

**提示词：**

```text
执行 S09。修复DSH告警详情无法展示tool_result、无法依据tool_status解释失败的问题。
按Profile角色找结果，按Session/run/nativeToolID匹配；同ID跨run不得取第一个结果。
分别展示成功返回、失败、取消、无正文权限、空结果、未观测、窗口截断和身份歧义。
不从deny推断未执行，不从缺返回推断成功；S02投影后的低权限事件不能被误报成没采集。
保留Claude/Codex等回归；组件变更先执行规定的antd查询，输出S09报告。
```

**测试详情：** DSH tool/result的ok/error/interrupted/缺状态；空串/空对象/纯元数据；无正文权限；两run同call-1；乱序与重复；有gate无结果；只见策略deny；结果窗口截断；Claude PostToolUseFailure回归。在 `frontend/` 执行 `npx vitest run src/pages/runtime/alerts/execution-evidence.test.ts`，核对用例数，补浏览器页面断言。

断言返回类型、tone、文案与匹配的resultEvent.event_id；同工具ID在run-A/error与run-B/ok同时存在时，分别准确选中。缺run又有多候选必须得到ambiguous，不得任选；被权限移除正文的error事件仍展示“失败、内容不可见”，不能降为“没有采集”。

### S10：将会话详情接入统一刷新调度器

**责任/范围：** Frontend；`SessionObservability.tsx`、`use-session-refresh.ts`及测试、`services/axivow/runtime.ts` SSE封装与测试。

**实施方案：** 复用已有调度器，不另造轮询系统；hook增加可区分SSE/manual的触发入口或等价薄封装。详情对active/resumed订阅，end始终关闭；断流/ended也保留可见页完整重查。元信息独立读取；刷新错误保留已成功画面并显示错误。切Session后清旧数据、丢旧响应；隐藏页暂停自动工作，恢复立即重查，卸载取消任务。SSE不得与周期刷新并发发起trace请求。

**提示词：**

```text
执行 S10。让SessionObservability真正使用现有useSessionRefresh；不要只修改交付文档。
支持active/resumed SSE、end无条件关闭、断流降级和ended迟到数据重查。
区分SSE触发与手动刷新，隐藏页自动请求停止；旧响应不能覆盖新Session，失败保留已有画面。
端点元信息独立加载，展示手动刷新；避免每条通知重复拉全端点。
补组件级生命周期测试，保留列表/终端页选中状态与其他产品回归，输出S10报告。
```

**测试详情：** 首次加载；10秒周期（以上次完成为起点）；大量SSE合并；慢请求期间触发；隐藏挂载/切回；A→B切换后A迟到；刷新失败；end后关闭且不自动重连；resumed恢复；ended后迟到事件被重查发现；卸载后无setState。新增组件测试和现有调度器测试都执行，仅测调度器不能证明组件已接线。

拟新增 `frontend/src/components/SessionTrace/SessionObservability.test.tsx` 与 `frontend/src/services/axivow/runtime.test.ts`：mock请求计数、可控deferred响应、EventSource.close spy及document.hidden，使用假时钟推进。慢请求期间最大并发trace请求必须为1，metadata只按独立依赖加载；切会话后旧event callback和旧Promise均不能改新画面。在frontend执行 `npx vitest run src/components/SessionTrace/SessionObservability.test.tsx src/services/axivow/runtime.test.ts src/pages/runtime/sessions/use-session-refresh.test.ts`。

### S11：实现会话绑定、稳定全序的 SSE 续传

**责任/范围：** Backend存储/HTTP与Frontend服务消费者；`runtime_events`既有UUID主键读取、runtime存储接口、`runtime.go`流handler；拟新增游标模块及测试。需要索引时由Backend添加独立迁移，不手改旧迁移。

**实施方案：**

1. 新游标v1对应稳定全序`(observed_at, sequence, runtime_events.id)`，最后UUID用于同时间同序号的最终排序。存储读取可给StoredEvent追加不序列化的内部StorageID，不能把数据库主键冒充原生event_id。现有业务event_id只在installation内唯一，不作为跨安装唯一排序键。
2. token含version、内部session_id和排序元组，使用有界base64url结构，不含正文。请求的组织来自认证主体，token不能指定组织；验证token里的行属于本Session且元组一致。
3. 初次请求无游标；浏览器重连优先使用Last-Event-ID；显式cursor作为手动恢复，优先级固定。旧after/seq仍兼容；旧纯数字ID只在能定位唯一行时恢复，否则返回明确需要全量重查，不猜时间。
4. 非法/跨会话游标拒绝；已清理的锚点返回cursor_expired语义，前端完整重查后重新订阅，不能吞错变空会话。每轮仍重读Session后决定end。
5. SSE只承诺此排序之后的增量。来源时间更早的迟到事件依赖S10完整重查；验收报告不得写成无条件可靠消息队列。

**提示词：**

```text
执行 S11。先写稳定全序与游标契约测试，再实现Last-Event-ID续传。
使用observed_at/sequence/既有runtime_events.id的完整排序，绑定内部Session并由服务端认证组织；不假设sequence全局唯一。
支持无游标、有效重连、旧after/seq与明确的旧ID降级；非法、跨会话和过期游标按约定处理。
前端处理cursor_expired后完整重查，end始终关流；保留周期重查覆盖旧源时间的迟到事件。
新增SSE读取最新结束状态的独立测试，输出S11报告并写清保证范围。
```

**测试详情：** 首次全量；断线后只读后续；同timestamp/sequence两UUID；不同installation同sequence；畸形/超长/跨Session/跨组织token；锚点清理；来源时间早的迟到事件；Session连接后结束/恢复；无权限正文过滤。命令：`go test ./backend/internal/runtime ./backend/internal/transport/http -run 'DSH|SessionStream|SessionCursor|Sensitive' -count=1`，并执行独立测试库的游标查询用例。前端对服务封装新增真实测试文件。

### S12：接模型、用量、指令加载和子会话的确证事实

**责任/范围：** Agent插件/normalize、ruleexec、Backend能力及Trace消费者。新观察事件必须先回写S01事件目录、DLP字段和Profile契约。

**实施方案：**

1. 模型：保留model/selection与request/header的选择事实；pre-step携带的modelSelection用于进入模型前allowlist检查。它阻止该步请求，不撤销配置变更，两个含义不能混写。
2. 用量：assistant/message.usage为首要来源，按原生消息ID去重。优先使用权威totalTokens；否则按上游互不重叠的input/output/cache字段推导并标derived。reasoningTokens不能重复加入output，缺usage不是零；没有定价就不展示美元金额。
3. 指令：结构化agent-instructions来源映射到S06的路径/哈希，区别存在、注入和失效。只记录元信息与覆盖，不把新的指令正文放入普通资产字段。
4. 子会话：只在origin=subagent且parentSession明确时记录委派；普通fork不等于子Agent。若需要跨进程关系，记录来源边界，不能凭同名ID自动接树。
5. 会话预算、模型检查与委派规则按实际事实逐条开放observe；需要新canonical输入时添加通用事实扩展，不能伪造Claude Mods原生事件存储。

**提示词：**

```text
执行 S12。依据U7-U9扩展模型选择、usage、实际指令加载和子会话事实。
模型allowlist只在确定的请求前控制点检查；model/selection本身是观察事实，不声称配置已被阻止。
按消息身份去重usage，遵守上游input/cache/output互不重叠语义；无价格不算美元，无usage不补零。
子会话要求origin=subagent和parentSession；普通fork、缺父关系和跨进程未知关系保持不确定。
逐项更新事件目录、DLP字段、canonical facts、能力原因和测试，不复制Claude Mods处理器。
输出每项可见/不可见字段与S12报告，未完成实机验证的能力继续unknown/observe。
```

**测试详情：** 同一assistant消息重投；总量缺失/合法零/负数/超界；cache与reasoning不重复；模型配置更改与实际使用不一致；pre-step拒绝后mock provider调用数为0；fork非subagent；真实parent链/环/缺父；指令同内容多来源去重与动态移除；未知版本兼容。补对应Node/Go规则与Backend能力单测，记录新增测试名及执行数。

拟新增 `facts.test.mjs`、`facts_test.go`：用input=10/output=5/cacheRead=3/cacheWrite=2/reasoning=4构造usage，无total时总量为20而非24；给出权威total时保留并标来源，不静默覆盖。usage缺失必须为not_collected，显式0才是observed零。模型测试先证allow能调用mock，再证拒绝分支调用数为0。命令：`node --test agent/plugins/deepseek-harness/test/facts.test.mjs`；`go test ./agent/internal/adapter/deepseekharness ./agent/internal/integration/ruleexec ./agent/internal/runtime/rulepack ./backend/internal/dlp -count=1`。

### S13：完整链路、真实入口验收与受控交付

**责任/范围：** 集成维护者；拟新增 `test/integration/deepseekharness/`、`frontend/e2e/dsh-capabilities.spec.ts`、版本/入口验收报告；发布制品目录按仓库约定生成。不得把测试数据注入现有业务端点。

**实施方案：**

1. E2用可控mock provider和临时目录，跑插件→helper→spool→gRPC→测试Backend/DB→API。校验Session/run、事件身份、规则、资产、Skill关联、正文投影及SSE。
2. E3按用户实际“获取脚本命令→注册Agent→发现DSH→启用正确profile→发起会话”的顺序。必须使用发布目录制品与下载脚本，不能拿开发二进制替换后假装原入口已通过。
3. VM先Windows Desktop；再按支持范围分别测CLI/Web、Linux、macOS、headless/ACP/SDK。没有执行的格子保留not_run，不用一个入口代表其他入口。
4. 规则阻断使用mock工具执行计数/沙箱标记文件验证副作用未发生，并确认宿主正常走完调用；不能只因hook进程退出或全局故障得到0执行次数。先确认allow对照可执行，再测deny。
5. E1/E2默认Observe。E3完成后仍需明确范围和配置才启用Block，不自动发布全局阻断策略。
6. 发布顺序：兼容Backend→版本匹配Agent/bundle→Frontend；核对下载hash、revision、bundle模块和能力上报。回滚保留历史v2事件，只卸载自有接入，不回滚整份用户profile。

**提示词：**

```text
执行 S13，按S00-S12报告逐项验收，不再添加无关功能。
先跑隔离的跨进程链路，再在专用VM完整复现用户的脚本注册流程；检查下载制品revision。
对每个入口记录发现、安装、激活、上传、存储、页面、权限、规则和卸载证据。
用allow/deny对照和mock执行计数证明阻断；强杀、helper/CLI失败、断网、重投与错误profile均有反例。
执行A1-A10兼容验收及下面验收表；每项区分E1/E2/E3与not_run，不把SKIP或零测试算通过。
生成可审阅的发布/回滚说明与S13报告；本步骤测试通过也不自动推送、部署或开启全局Block。
```

**测试详情与最终门槛：**

| 编号 | 必测内容 | 通过标准 |
| --- | --- | --- |
| E2E-1 | 脚本注册、仅DSH端点 | 设备与DSH产品均可见；集成状态准确，不依赖Claude |
| E2E-2 | 错profile/旧制品/CLI未定位 | 能定位首个断点，页面不显示已保护 |
| E2E-3 | 正常一轮输入、工具、回复、结束 | 一Session/一run/一工具区间；列表一个刷新周期内发现 |
| E2E-4 | 恢复与idle继续 | 恢复新run，idle同run，旧run结束不结束新run |
| E2E-5 | helper成功响应丢失、CLI回退、重启 | 事件/状态/规则预算不重复，回执身份可核对 |
| E2E-6 | 同名并发与call-1跨run | 独立配对，error不显示ok |
| E2E-7 | Skill加载/目录/失败/遮蔽 | 关联与计数符合S08，未知版本不伪匹配 |
| E2E-8 | MCP变更、缺来源、半目录 | 不误归属、不误删，增强模式有精确server/tool映射 |
| E2E-9 | 低权限/跨组织访问所有接口 | 正文拒绝一致，含SSE/Trace/资产新增字段 |
| E2E-10 | 断线、隐藏页、旧响应、迟到数据 | 续传范围正确，无并发刷新与跨Session覆盖 |
| E2E-11 | helper/CLI分别失败与同时失败 | fail_closed两档语义正确，Observe放行且记录gap |
| E2E-12 | 模型/usage/子会话缺数据 | 未知有说明，无伪零用量/伪父子关系 |
| E2E-13 | 正常卸载/HMR、进程强杀 | 正常尽力flush；强杀缺尾部不能补正常结束 |
| E2E-14 | 升级、回滚、重装、卸载 | 保留设备身份/历史记录/用户配置，不重复注册或残留自有项 |

命令清单是**实施时执行**，本轮没有运行：

```text
go test ./test/integration/deepseekharness/... -count=1 -v
go test ./agent/internal/adapter/deepseekharness ./agent/internal/discovery/deepseekharness ./agent/internal/integration/ruleexec ./agent/internal/runtime/... -count=1
go test ./backend/internal/dlp ./backend/internal/runtime ./backend/internal/transport/http -count=1
go test ./backend/internal/storage/postgres -count=1
go vet ./agent/... ./backend/...
```

前端在`frontend/`执行：

```text
npx vitest run src/pages/runtime/alerts/execution-evidence.test.ts src/pages/runtime/sessions/use-session-refresh.test.ts
npx vitest run
npx playwright test e2e/dsh-capabilities.spec.ts --list
npx playwright test e2e/dsh-capabilities.spec.ts
npm run tsc
npm run build
npx antd lint ./src
```

新增组件/服务测试也必须纳入实际列表。现有 `npm run e2e` 带 `--pass-with-no-tests`，不能作为验收凭据；--list必须显示拟验收文件与用例。构建与开发服务不同时操作同一前端缓存；构建后按仓库规则恢复单个开发服务。

全量检查出现与本任务无关失败，记录准确用例、基线对照与影响；不能写“全部通过”，也不能为了本方案顺手重构其他adapter。

### S14：边界扩展——参数改写、单会话取消、沙箱

**本步骤不承诺三者都可直接实现。** 其结果可以是具有证据的“不支持”和最小替代路径；不得以“功能补齐”名义伪造上游控制语义。

**责任/范围：** 对应Agent控制、上游工具管线、Sandbox维护者分别领取文件；先写设计/合成试验，未经范围说明不修改共享Host或部署沙箱。

**实施方案：**

- 参数redact：当前参数冻结，不提供原地改写承诺。保留存储DLP和would_redact；需要外发保护可在已验证同步点拒绝整次调用。若必须改写，另定上游管线扩展和身份/日志一致性契约，不能把已执行后结果替换称为执行前保护。
- 单Session取消：利用U9研究受认证本地控制通道，按product/user/instance/Session/run定位live Agent；命令有目标run、command_id、有效期、原因和幂等结果。先要求取消并等待whenIdle，再按结果报告；不能杀共享Host。旧run指令不得取消恢复后的新run；后台job和外部subagent必须另列，不保证自动停止。
- Sandbox：独立Linux runner上配置Docker Engine+runsc、固定镜像、mTLS、资源/网络边界与模型broker。它是平台评估服务，不是DSH端点安装前置。当前runner镜像采用Claude harness；若要用DSH执行Skill评估，需新增受控harness选择和DSH固定镜像，不改名冒充已有支持。[gVisor安装要求](https://gvisor.dev/docs/user_guide/install/)

**提示词：**

```text
执行 S14，仅在单独领取的范围内研究边界扩展。
参数已冻结时禁止声称支持输入改写；给出拒绝整次调用或另行上游扩展的明确结果。
为单Session取消设计受认证、带run和command_id的协议，用两个并发Session证明只影响目标；等待静止，列出后台job/外部subagent边界。
为DSH Skill沙箱另建固定harness镜像和runner配置，普通Docker/runc不能充当已验证沙箱。
分别交付可实现性、接口、测试、失败回退和未支持项；未经E3验证不声明kill:session/redact/sandbox已生效。
```

**测试详情：** frozen参数输入不变；would_redact不展示已改写；仅A取消B继续；过期/重复/旧run命令；取消后非合作工具仍运行则超时/未验证；共享Host存活；后台job边界；runsc缺失直接失败不得回退runc；错误客户端证书拒绝；沙箱默认禁网/无宿主挂载/任务销毁；镜像身份能区分DSH与Claude。取消与沙箱真实测试仅在VM/隔离runner。

### 5.2 覆盖与责任映射

| 需求 | 主步骤 | 必要前置 | 最终证据 |
| --- | --- | --- | --- |
| 安装脚本注册后没有DSH | S03 | S00/S01 | INSTALL-1..9、E2E-1/2，真实发布制品 |
| 新内置规则/自保护 | S04 | S01/S02/S03 | RULE-1..9、E3实际执行对照 |
| 逐产品能力矩阵 | S05 | S04 | 全规则枚举与版本/端点状态 |
| Skill/MCP/指令/模型资产 | S06/S07/S12 | S01/S02 | 静态scope、runtime generation及覆盖边界 |
| Skill调用与告警关联 | S08 | S06/S07 | 两方向SQL、来源/版本/歧义回归 |
| 告警结果正文与失败状态 | S09 | S02 | run隔离、权限与错误状态用例 |
| 会话详情刷新 | S10 | S02 | 组件生命周期、SSE与周期重查 |
| 断线续传 | S11 | S01/S10 | 稳定全序、游标隔离和迟到数据边界 |
| 模型、用量、子会话 | S12 | S04/S05/S07 | U8/U9字段映射、幂等与缺失数据 |
| 完整链路与用户入口 | S13 | S00..S12 | E1/E2/E3分级报告与入口矩阵 |
| 改写/精确取消/DSH沙箱 | S14 | 独立上游/控制协议 | 明确支持或不支持结论，不混入会话完成状态 |

### 5.3 统一完成报告模板

```text
步骤：Sxx；本地commit：；上游commit/制品版本：；OS/入口/profile：
改动文件：
接口/配置/迁移变化：
保持的不变量：
实际执行的命令、文件数/用例数、pass/fail/skip：
最小正例结果：
最小反例结果：
E0/E1/E2/E3状态与证据路径：
未验证层、首个断点、已知限度：
下步可消费的契约/夹具/报告：
```

## 6. 承认与限度

共同结构来自仓库已有的产品adapter、ruleexec/rulepack、资产快照、正文投影、Session/Trace与刷新调度器。上游Cordis、ToolsService、SkillsService、Session/Agent提供扩展与身份结构。本方案补的是DSH映射、缺失链路、证据等级和可执行分步验收，不重新发明这些机制。

本轮新增调研结论纠正了“没有稳定Skill根”的过宽表述：固定版本有明确filesystem roots，也有虚拟provider，因此需要静态与运行时两种来源。完整MCP来源映射依赖额外上游元数据扩展；不改上游时必须接受部分归属未知。

用户所述“脚本注册后没有DSH”已作为S03与最终E2E-1/2的必验问题。源码可证明模板/默认配置与发现链路存在待补处；尚不能证明用户那次部署唯一根因，必须检查真实下载制品、目标用户与profile。

本文没有证明任何新增功能已实现或已实机通过。环境、账户、模型服务、VM与支持版本是外部条件；缺失时对应验收保持未完成。参数改写、自定义executor、非合作后台进程、缺失历史与强杀前未交付事件不在当前保证范围内。
