# Axivow 管理员操作手册

> 版本：2026-12-06 ｜ 适用：Axivow 自托管 Control Plane、端点 Agent 与 AI Security Gateway
>
> 读者：平台管理员、安全管理员、安全分析员、端点管理员
>
> 这是一份按任务组织的操作手册，回答“怎么做完一件事”。页面逐项说明和截图见[产品功能展示](axivow-product-guide.md)；部署、升级、备份见[部署架构](../architecture/deployment.md)和[Docker 部署操作](../../deployments/docker/README.md)。

## 1. 使用前提

开始前确认：

1. Control Plane 已部署并能通过浏览器访问控制台。
2. 已有可用的平台管理员账号。空库首次启动会创建初始管理员，首次登录必须修改密码；已有数据卷请使用既有管理员账号。
3. 需要接入的端点满足 Agent 的系统要求：macOS、Windows 或 Linux，具备管理员/root 权限，并能访问控制台的 Agent gRPC 端口（Compose 默认 `9443`）。
4. 需要使用的模型能力（AI 研判、Skill AI 检测、会话摘要）已在「系统管理 → 系统配置 → AI 模型」中配置并通过连通性测试。

建议先完成三条基础链路：**创建账号 → 接入一台终端 → 确认资产上报**。之后再做检测、防护和 Gateway 配置。

## 2. 角色与权限

控制台内置五个不可修改的角色。后端对每个请求重新校验权限，菜单显隐只影响体验，不代表授权。

| 角色 | 适合谁 | 主要能力 | 明确不包含 |
| --- | --- | --- | --- |
| 平台管理员 `platform_admin` | 平台负责人 | 全部权限：账号与角色、端点、Agent 发布、资产审批、检测、运行时、策略、审计、Gateway、OpenAPI 密钥、沙箱 | — |
| 安全管理员 `security_admin` | 安全团队负责人 | 安全评估、策略草稿与发布、响应动作、审计校验/导出、Gateway 配置、沙箱管理；可查看敏感运行时内容 | 不管理账号与角色，不发布 Agent 制品，不创建 OpenAPI 密钥；默认不能查看 DLP 原文和 Gateway 正文 |
| 安全分析员 `security_analyst` | 一线研判人员 | 查看资产与运行时（含敏感内容）、研判与处置告警、运行 AI 研判、执行沙箱任务 | 不发布策略，不发起响应动作，不改 Gateway 配置，不审批资产 |
| 端点管理员 `endpoint_admin` | 终端运维 | 端点注册、升级、吊销、删除，查看资产与风险，查看检测结果和动作状态 | 不查看运行时会话与告警内容，不做策略和 Gateway 变更 |
| 只读查看者 `viewer` | 审计、汇报、旁观 | 只读查看端点、资产、检测发现、运行时概况和策略 | 不查看敏感原文，不处置，不做任何变更 |

需要更细的权限组合时，在「系统管理 → 角色管理」新建自定义角色：

1. 点击「新建角色」，填写角色名和权限。
2. 角色代码创建后不可修改，只支持小写字母、数字和下划线。
3. 自定义角色只能授予创建者自己拥有的权限；成员在「系统管理 → 用户」中调整。

常用权限代码见[附录 A](#附录-a权限代码)。

## 3. 首次登录与基础配置

### 3.1 登录与改密

1. 打开控制台地址，使用初始管理员账号登录。
2. 首次登录会进入强制改密页；新密码设置完成后重新登录。
3. 连续登录失败会触发限流或短时锁定，等待后重试。不要通过修改数据库密码或关闭强制改密来绕过。

### 3.2 配置 AI 模型

进入「系统管理 → 系统配置 → AI 模型」（需要 `models:write`，默认仅平台管理员）：

1. 添加模型供应商，填写名称、协议类型、Base URL 和 API Key。密钥只提交到后端，保存后不回显。
2. 添加模型 Profile，指定模型标识、用途（文本/向量）和输出上限。
3. 设置默认模型。
4. 使用「测试」验证连通性。测试通过只说明模型可调用，**不代表 AI 研判或语义检测已经启用**。

### 3.3 配置技能评估

在同一页的「技能评估」页签：

- **自动检测**：控制新采集的 Skill 是否自动创建检测任务，以及默认检测器（规则、AI）。
- **沙箱验证**：控制是否对检测任务追加沙箱执行，以及触发模式（全部任务或仅风险发现）和最低严重度。
- 沙箱开关依赖部署侧已经配置 Sandbox Manager；未配置时页面会提示不可启用。

保存后对后续自动任务生效；已经创建的任务不会回滚重跑。

## 4. 用户、角色与组织

### 4.1 新建用户

1. 进入「系统管理 → 用户」，点击「新建用户」。
2. 填写用户名、显示名，选择内置角色。用户名用于登录，创建后不可修改。
3. 创建后系统生成一次性初始密码，只显示这一次。把它通过安全渠道交给用户；用户首次登录必须改密。
4. 用户离职或停用时，在编辑抽屉把账号状态改为禁用，不要删除账号以保留审计归属。

### 4.2 组织目录与终端归属

1. 进入「系统管理 → 组织目录」，创建一级部门或子部门。
2. 在「AI BOM → 终端」打开终端详情抽屉，在「归属信息」中指派部门和负责人。
3. 归属部门用于组织治理、终端筛选、安装密钥的部门范围和升级计划的设备组范围（升级计划按所选部门精确匹配，不包含子部门）；不改变终端可见范围、策略执行或账号权限。

## 5. 接入端点 Agent

### 5.1 安装

1. 进入「AI BOM → 终端」，点击「注册并安装 Agent」。
2. 抽屉会自动读取所选组织或部门的安装密钥并生成带密钥的安装命令（也可在抽屉中切换部门），不需要手工生成注册码。
3. 在目标机器以管理员/root 执行：

   macOS / Linux：

   ```bash
   curl -fsSL https://<控制台地址>/api/v1/install/agent.sh | sudo sh -s -- --install-key <安装密钥>
   ```

   Windows（管理员 PowerShell）：

   ```powershell
   irm https://<控制台地址>/api/v1/install/agent.ps1?download=1 -OutFile agent.ps1
   powershell -ExecutionPolicy Bypass -File .\agent.ps1 -InstallKey <安装密钥>
   ```

   实际命令以抽屉显示的为准，其中已包含安装密钥（未提供密钥时脚本会提示隐藏输入一次性注册码）。

4. 安装脚本会识别系统和架构，下载匹配的制品、校验 SHA-256、安装二进制和配置、注册系统服务，并完成设备注册。
5. 回到控制台刷新终端列表，确认设备上线、Agent 版本和资产已上报。

> 安装密钥等同批量接入凭据，会以 `--install-key`/`-InstallKey` 出现在安装命令、shell 历史和进程参数中；不要写入工单、聊天记录或仓库，共享机器优先使用脚本的隐藏输入或 `--enrollment-code-file`（文件权限 0400/0600）。轮换安装密钥只影响新安装，已注册设备保持在线；重装或升级会复用本机 `installation.id`，不会新增设备记录；切换部门范围时重跑安装脚本需加 `--re-enroll`（Windows 为 `-ReEnroll`）才会应用新部门凭证。

### 5.2 确认上线与采集

1. 终端列表的在线状态来自心跳；超过配置的离线阈值会转为离线。
2. 点击终端名打开详情，核对 AI 产品、组件、观测范围和逐项证据。
3. 需要立即重新采集时，在终端行操作列点击「立即扫描」创建扫描任务，资产要等端点执行并下一次上报后才会更新，不是即时结果。工具栏的「刷新资产」只重新加载页面列表，不会触发扫描。

### 5.3 升级单个端点

1. 在终端行点击「升级」。
2. 选择发布索引中与端点系统/架构匹配的目标版本；索引不可用时才手工输入版本号。
3. 提交后先做服务端预检：目标版本必须存在、端点必须有对应制品、目标版本必须高于当前版本、不能低于最低来源版本。
4. 任务显示为 pending/已下发，随后由 Agent 下载、校验、替换并重启。版本列会显示「已下发·等待回报」「端点已接受」「下载中」「校验中」「应用中」或失败原因等阶段（带升级动作记录时以该阶段标签为准）。
5. 当升级动作记录清除且 Agent 重启后上报的版本等于目标版本时，版本列才显示「已确认」。**已下发不等于已升级。**

常见失败原因：

| 阶段 | 原因 | 处理 |
| --- | --- | --- |
| 预检 | `release_index_invalid` | 发布索引缺少目标版本，重新发布制品 |
| 预检 | `artifact_missing` | 缺少该 OS/架构制品，补发对应平台 |
| 预检 | `already_on_version` | 端点版本已不低于目标版本，普通升级不允许降级 |
| 预检 | `below_min_source_version` | 先升级到允许的中间版本 |
| Agent | `signature_invalid` | offer 验签失败，检查端点平台公钥与后端签名密钥是否配对 |
| Agent | `artifact_digest_mismatch` | 制品 SHA-256 不一致，重新发布 |
| Agent | `offer_expired` | 超过 offer 有效期，重新下发 |
| Agent | `downgrade_rejected` | 非回滚计划尝试降级 |

### 5.4 批量升级与灰度

进入「AI BOM → Agent 发布」（`/inventory/rollouts`，页面标题为「升级计划」）创建升级计划：

1. 点击「创建升级计划」，向导第 1 步选择目标版本、设备组（可多选）；需要可回滚时同时选择回滚版本，并确保两个版本都有覆盖所有目标 OS/架构的制品。创建时会保存目标终端快照，后续设备组变更不影响本次计划。设备组即「系统管理 → 组织目录」中的部门，按部门精确匹配、不包含子部门；先在组织目录建部门并在终端「归属信息」中指派。控制台创建向导当前只提供设备组范围；管理 API 还支持标签匹配和百分比抽样；向导不提供新建设备组入口。
2. 第 2 步配置批次比例（默认 10%/40%/50%，合计必须为 100%）、自动推进开关（默认开启）、执行窗口（可选，仅约束自动推进）和失败阈值（默认 10%）。自动推进需要 Worker 正常运行；关闭自动推进后需在详情页手动启动和推进。窗口、失败阈值及自动推进规则见运维手册。
3. 点击「下一步」进入第 3 步预检与确认：检查问题列表、候选/可升级台数、批次预览和确认字段；第 1 步范围区域在预检完成后还会展示排除终端数、系统/架构/来源版本分布、目标包可用性和排除原因。当前版本已不低于目标版本的终端会自动排除并在排除原因中显示，不会导致端点级预检失败；若全部被排除则提示范围内没有可升级端点。
4. 预检通过后点击「创建计划」：
   - 自动推进且未设置窗口或当前时间在窗口内：创建后立即启动第 1 批并投递 upgrade offer；
   - 自动推进且窗口在未来：创建后等待，Worker 在窗口开始后自动启动第 1 批；
   - 自动推进且窗口已过期：不启动，Worker 下一轮扫描会按窗口已结束自动暂停，需要新建有效窗口计划；
   - 手动推进：创建为「进行中 · 未启动」，需在详情页点击「启动」。
5. 详情页展示计划摘要、验证进度、批次进度和终端执行列表；点击终端行打开「终端执行回执」查看错误码、错误详情和各阶段时间。详情页可执行启动、推进下一批、暂停、恢复、中止和计划级回滚。暂停只停止新批次和新 offer，已物化的升级仍会完成；只有终端状态达到「已验证」才算升级完成。
6. 计划级回滚会按回滚版本创建新的反向计划（固定手动启动），且只纳入源计划中已验证并上报 `agent:upgrade_offer_v2` 的端点；需要在反向计划详情页点击「启动」投递降级 offer。源计划状态不会被隐式修改。

控制台操作步骤、状态与错误码、自动推进规则和排障见[Agent 升级计划操作与运维手册](../operations/agent-rollout.md)。

### 5.5 卸载、吊销与删除

- **远程卸载**：向端点下发卸载动作，等待 Agent 回报执行结果；下发成功不等于已卸载。
- **撤销令牌**：设备令牌立即失效，端点需要重新注册后才能继续上报。
- **删除终端**：永久删除终端及其观测到的资产、会话和运行时事件，审计与操作历史保留；不可恢复。

三个操作都在「AI BOM → 终端」的终端行操作列中，执行前会二次确认（详情抽屉不提供这些操作）。「删除」仅在终端已撤销或已卸载后才显示，未撤销/卸载的终端不能删除。

## 6. 资产与 AI BOM

「AI BOM」下按六个视角组织：

| 页面 | 路径 | 用途 |
| --- | --- | --- |
| 终端 | `/inventory/endpoints` | 哪台电脑装了什么、在线状态、归属、采集覆盖 |
| Agent 发布 | `/inventory/rollouts` | Agent 制品发布与灰度升级计划 |
| AI Agent | `/inventory/assets` | 按 Agent 产品聚合终端、组件、模型地址与风险 |
| Skill | `/inventory/skills` | Skill 版本、来源、观测终端、风险与检测状态 |
| MCP | `/inventory/mcp` | MCP Server 使用终端、工具数量、配置风险 |
| AI 模型 | `/inventory/models` | 模型地址、使用终端、访问控制状态 |

常用操作：

- 用名称、产品、风险、检测状态等条件筛选；筛选条件会体现在 URL 上，便于分享定位。
- 点击名称打开详情抽屉，查看来源、路径、版本和逐项证据。
- 工具栏「刷新资产」只重新加载列表；需要触发采集时在终端行点击「立即扫描」创建扫描任务，结果异步到达。
- Skill 资产可由有权限的用户发起重新检测；检测任务在「安全检测 → Skill 检测」查看。
- 未命中规则、未发现风险或覆盖不完整都不等于安全，页面会保留覆盖缺口。

## 7. 安全检测

### 7.1 发起 Skill 检测

1. 进入「安全检测 → Skill 检测」，点击「新建检测」。
2. 选择 Skill 和要检测的内容版本。内容尚未上传的版本不能检测。
3. 选择检测方式：
   - **规则检查**：静态规则扫描，不调用模型。
   - **规则 + AI 分析**：在规则基础上追加 AI 语义分析；需要模型配置可用。
4. 选择 AI 模型（可选高级设置），点击「创建任务」。
5. 任务列表展示检测对象、来源终端、检测方式、状态和风险发现；点击进入任务详情。

### 7.2 阅读检测结果

任务详情包含检测报告、风险发现、结构和处置记录：

- 报告展示风险总数、严重度分布、带文件与行号的主要发现、AI 使用的模型与 token。
- 覆盖缺口（`coverage.*`）、不可判定、沙箱未执行等状态会明确展示；`partial`/`inconclusive` 不是安全通过。
- 静态检测不执行 Skill 内容；沙箱证据来自独立 Worker，以实际 runtime 标注为准。

### 7.3 处置发现

在检测任务详情或 Skill 详情中，对单条发现做处置（需要 `findings:triage`）：

- 请求修复
- 标记误报
- 接受风险
- 标记已解决

处置需要填写理由，写入审计。人工结论不会改写原始检测证据。

### 7.4 MCP 检测与沙箱

- **MCP 检测**按配置与清单做风险核对，不做代码静态检测；未命中规则不代表安全。
- **沙箱运行时**由独立 Manager/Worker 提供。没有注册 Worker 时页面为空态，这是环境未接入，不是“没有风险”。
- runc 共享宿主内核，Kata 提供微虚拟机隔离；界面会标注实际 runtime，不能把 runc 结果表述为微虚拟机隔离。

详见 [Sandbox Runtime 运维手册](../operations/sandbox-runtime.md)。

## 8. 运行时安全

### 8.1 会话回放

「运行时安全 → Agent 会话」支持按时间、终端、Agent、用户和关键词筛选。详情有四个视图：

- **会话回放**：按时间顺序查看用户消息、工具调用和结果。
- **执行链路**：查看工具调用与策略判定。
- **安全研判**：查看 AI 结论、证据与覆盖情况。
- **采集详情**：查看原始事件、来源和字段缺失。

覆盖缺口表示 Agent 看不到该字段，不能当作已检查。

### 8.2 告警研判与处置

「运行时安全 → 运行时告警」区分三类事实：

1. **AI 研判**：模型结论和建议，只是建议，不覆盖策略。
2. **策略决定**：观察/拦截模式下的实际策略动作。
3. **实际结果**：Agent 回报的执行结果；未回报时显示“执行结果未读取”。

处置步骤：

1. 打开告警详情，先看 AI 研判、策略决定和实际结果，再沿事件链核对证据。
2. 点击「记录处置结论」，选择状态：
   - 待处理
   - 已分诊
   - 请求修复
   - 接受风险
   - 标记误报
   - 标记已解决
3. 填写判断依据或后续动作，保存。处置只更新告警状态和备注，不改写 AI 建议、策略动作或执行结果；提交写入审计。
4. 影子告警只记录判定，不改变告警、阻断或执行结果，界面会明确标注。

需要 `runtime:triage` 才能处置；查看 AI 研判需要 `runtime:judgment_read`。

### 8.3 敏感数据事件

「运行时安全 → 敏感数据事件」按时间、终端、Agent、事件类型和分类筛选。打开「查看证据」可看命中字段、脱敏片段、采集来源、策略动作和执行结果。

- 原文片段默认脱敏；查看原文需要 `dlp:reveal`（默认仅平台管理员），并写入审计。
- 数据受采集策略和保留期限约束；看不到正文可能是 `metadata_only`、权限不足或已过保留期。
- 端点只对实际可见字段做检测和脱敏；不可见字段标记为未知。

### 8.4 可观测性与响应动作

- **可观测性**按终端汇总会话、风险会话、覆盖缺口、在线状态和最近心跳；未上报字段显示未知。
- **响应动作**管理扫描、升级、Kill Switch 等动作，区分已确认、已成功、失败和已过期。详情包含时间线和恢复操作；下发成功不等于执行成功。

## 9. 安全防护配置

### 9.1 敏感信息防护

「安全防护 → 敏感信息防护」：

1. 内置识别分类（当前版本 33 类，以页面计数为准）覆盖云凭据、代码托管令牌、数据库连接串、邮箱、密码等；可以新增自定义分类。
2. 在「识别分类」中控制每类是否参与匹配。
3. 在「运行规则」中组合分类、配置动作（观察·仅记录 / 拦截·执行动作）。
4. 保存只更新草稿；发布后由 Backend 生成新策略版本，端点在下一次策略同步后执行。
5. 列表区分“已配置”“已下发”“仅观察”；终端实际执行结果以回报为准。

需要 `policies:draft`、`policies:publish_observe` 或 `policies:publish_block`。观察模式不会阻断，不要把它描述成已拦截。

### 9.2 运行时 AI 研判

「安全防护 → 运行时 AI 研判」有五个页签：

- **研判与执行**：同步兜底研判、异步告警研判、影子模式、灰度范围和会话风险阻断阈值。
- **语义检测**：控制语义检测是否启用及运行模式（影子/主链路）。
- **模型与上下文**：选择模型 Profile、数据策略、上下文范围和内容来源。
- **会话记忆**：配置最近窗口、相关性上限、输入 token 预算。
- **语义摘要**：配置摘要模型、分段、调用预算和空闲触发。

关键语义：

- **影子模式**是执行语义开关，与同步/异步无关；开启后照常记录结论，但不改变真实动作。
- 同步研判在工具执行前调用模型；异步研判只对已产生的告警给建议，不改变已发生的动作。
- `metadata_only` 不发送提示正文，AI 无法判断多轮意图；需要正文时使用 `redacted_excerpt`。
- 保存后由 Backend 处理后续事件；端点在下一次策略同步后按新配置执行。

### 9.3 模型访问控制

「安全防护 → 模型访问控制」展示端点上报的模型地址、分类、上报终端/Agent、阻断规则、终端下发和执行结果：

1. 选择模型地址，点击添加阻断规则。
2. 发布后由端点在下一次策略同步时执行；列表区分“已配置阻断”“已下发”“仅观察”。
3. 执行结果以端点回报为准；仅配置或仅下发都不等于已阻断。

## 10. AI Gateway

AI Gateway 是独立数据面，只覆盖**实际经过 Gateway** 的模型请求；端点本地观测不会出现在这里。

### 10.1 启用

Gateway 不随默认 Compose 启动。部署侧使用：

```bash
docker compose -p axivow -f deployments/docker/compose.yaml \
  -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
```

或 `bash scripts/deploy-local.sh --with-gateway`。启动前需要 `gateway-control-token`、`bundle.pub` 等 secret，详见 [Gateway 运维手册](../operations/gateway-runbook.md)。

### 10.2 创建应用与虚拟 Key

1. 进入「AI Gateway → 应用与接入」，点击「创建虚拟 Key」。
2. 填写应用标识、Key 名称（可选）和允许模型（全部或指定）。
3. 创建后完整 Key 只显示一次，立即保存到受控位置。
4. Key 创建后可能先处于“尚未发布到网关”状态；按页面提示发布后网关才会接受请求。
5. 「接入示例」抽屉给出 Base URL、协议、请求路径、模型标识和 Anthropic SDK / cURL 示例。

### 10.3 配置路由与上游

1. 「模型与路由」按请求 Host / Path 配置入口匹配、上游服务、协议、接入方式和流式策略。
2. 「上游服务」维护上游地址与凭证。
3. 保存只更新草稿；**发布后**网关才按新版本拉取。修改后不要只看保存成功。

### 10.4 请求、可观测与用量

- **请求记录**展示应用/Key、模型/协议、HTTP 结果、安全决策（放行/告警/阻断/拒绝）、耗时和详情，可筛选并导出。
- **可观测**按会话展示调用链、模型、输入输出 token、总延迟和 TTFT；正文是否可见由 trace 采样和 `gateway:body_read` 权限决定。
- **用量与健康**展示请求数、Token、趋势、模型分布和延迟/检测覆盖；`readyz` 持续 503 通常表示没有可用 Bundle 或 secret 缺失。

## 11. 系统维护与审计

### 11.1 OpenAPI 密钥

「系统管理 → OpenAPI 密钥」用于程序化访问管理 API（需要 `openapi_keys:write`，默认仅平台管理员）：

1. 新建密钥，选择权限 scope（不能超过创建者自身权限）。
2. 完整密钥只显示一次；请求使用 `Authorization: Bearer axo_...`，不需要 Cookie 和 CSRF。
3. 按用途拆分密钥并定期轮换；停用后立即失效。

### 11.2 审计日志

「系统管理 → 审计日志」记录身份、策略、动作和数据访问：

- 支持按时间、操作人、操作和结果搜索。动作筛选目录当前未收录 `agent.rollout.*` 等升级计划动作，这些记录会直接显示原始 action 名称，也无法通过动作下拉筛选。
- 详情包含操作人、动作、结果、目标、请求 ID 和变更摘要。系统自动动作的操作人会显示为「未知操作人 · system」。
- 审计链健康检查展示链状态、链头序号和最近校验结果；校验和导出分别需要 `audit:verify`、`audit:export`。

### 11.3 备份、恢复与升级

```bash
bash scripts/backup-control-plane.sh --project axivow
bash scripts/upgrade-control-plane.sh --project axivow
bash scripts/restore-control-plane.sh --project axivow --file <dump> --yes
```

- 备份导出 PostgreSQL 自定义格式 dump，包含 Skill 内容；`secrets/`、`install_state`、`models_config` 以及使用控制台上传发布包时的 `release_uploads` 卷需要单独备份。
- 升级脚本先备份，再重建/重启并检查健康；API/Worker 启动时自动应用迁移。脚本会自动加载运行中的运行时配置 `compose.runtime.yaml`（保留 `--secure-cookies`/`--grpc-tls` 等配置），并处理运行中的单机 Skill 沙箱和 Gateway。
- 手工叠加的 `compose.production.yaml` 不会被升级脚本自动加载：若使用生产加固覆盖，请显式组合该文件执行 `docker compose up -d --build`，或在升级脚本执行后重新叠加启动；否则加固参数会被重置。
- 恢复脚本只恢复数据库，不恢复 `secrets/` 或任何命名卷；恢复后会沿用现有运行时配置重新启动。
- 迁移不可逆时不能只回退旧镜像，只能恢复升级前备份。

## 12. 日常巡检

**每日**

- 终端在线率、离线终端、Agent 版本分布和升级失败。
- 待处理告警、AI 判定恶意但执行结果未核查的告警。
- 检测任务失败、沙箱排队/超时、覆盖缺口。
- Gateway 请求错误率、阻断/拒绝比例、`readyz` 和延迟。

**每周**

- 新增高风险资产、未审批 Skill/MCP、长期未处置告警。
- 策略草稿是否已发布、端点是否已确认执行。
- 审计链校验、OpenAPI 密钥和安装密钥的使用情况。
- 磁盘、数据库容量、备份是否成功。

**每月**

- 复核自定义角色和账号状态，清理离职账号（禁用而非删除）。
- 复核模型配置、数据策略和保留期限。
- 做一次恢复演练或升级回滚演练。

## 13. 常见问题

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 登录返回 401/423 | 密码错误触发限流或短时锁定 | 等待后重试；不要改数据库密码绕过 |
| 写操作返回 403 `invalid_csrf` | 会话 CSRF 令牌过期 | 刷新页面或重新登录 |
| 终端一直离线 | 服务未启动、网络不通、gRPC TLS 不匹配、令牌失效、时钟偏差 | 检查服务状态和日志、`9443` 连通性、证书 SAN、重新注册 |
| 资产不更新 | 扫描任务已创建但端点未上报 | 查看响应动作状态和端点心跳；等下一次上报 |
| 升级一直“已下发·等待回报” | 端点离线、Agent 未处理或网络中断 | 检查端点状态和动作详情；超过有效期会转 expired |
| 升级预检失败 | 版本不存在、缺制品、已同版本、低于最低来源版本 | 按 `details.issues[].code` 处理，见 5.3 |
| Agent 升级失败 | 验签、摘要、降级或 offer 过期 | 按 `reason` 处理，见 5.3 |
| 控制台看不到新 Agent 版本 | 制品未发布或缺少该 OS/架构 | 用 `package-agent.sh` 补发，或在控制台上传发布包 |
| AI 研判显示未启用/不可判定 | 未配置模型、未启用语义检测、影子模式或覆盖不足 | 检查系统配置、组织研判设置和覆盖缺口 |
| 敏感原文看不到 | 无 `dlp:reveal`、`metadata_only` 或已过保留期 | 确认权限和数据策略，不要关闭脱敏来排障 |
| Gateway `readyz` 503 | 没有可用 Bundle、secret 缺失、控制面不可达 | 按 Gateway 运维手册检查 Bundle/LKG 和 secret |
| 沙箱页面为空 | 未注册 Sandbox Worker 或 Manager 不可达 | 检查 Worker 注册与心跳；空态不是“无风险” |
| Skill 无法新建检测 | 内容版本未上传或模型不可用 | 等待内容上传；规则检测不需要模型，AI 检测需要 |

## 附录 A：权限代码

| 领域 | 代码 |
| --- | --- |
| 用户与角色 | `users:read`、`users:write`、`roles:write` |
| 模型配置 | `models:read`、`models:test`、`models:write` |
| 端点 | `endpoints:read`、`endpoints:enroll`、`endpoints:update`、`endpoints:revoke`、`endpoints:delete` |
| Agent 发布 | `agent_releases:write`、`install_keys:write` |
| 资产 | `assets:read`、`assets:content_read`、`assets:approve` |
| 检测 | `assessments:run`、`findings:read`、`findings:triage` |
| 运行时 | `runtime:read`、`runtime:read_sensitive`、`runtime:triage`、`runtime:judgment_read`、`runtime:judgment_run`、`dlp:reveal` |
| 策略 | `policies:read`、`policies:draft`、`policies:publish_observe`、`policies:publish_block`、`policies:rollback` |
| 动作 | `actions:issue`、`actions:read`、`actions:cancel`、`actions:recover` |
| 审计 | `audit:read`、`audit:verify`、`audit:export` |
| OpenAPI | `openapi_keys:read`、`openapi_keys:write` |
| Gateway | `gateway:read`、`gateway:write`、`gateway:body_read` |
| 沙箱 | `sandboxes:read`、`sandboxes:manage`、`sandboxes:exec`、`sandbox_workers:read` |
| 引用目录 | `references:read` |

## 附录 B：控制台路径

| 功能 | 路径 |
| --- | --- |
| 安全概览 | `/overview` |
| 终端 | `/inventory/endpoints` |
| Agent 发布（升级计划） | `/inventory/rollouts` |
| AI Agent / Skill / MCP / 模型 | `/inventory/assets`、`/inventory/skills`、`/inventory/mcp`、`/inventory/models` |
| 运行时会话 / 告警 / 数据事件 / 可观测 / 动作 | `/runtime/sessions`、`/runtime/alerts`、`/runtime/data-events`、`/runtime/observability`、`/runtime/actions` |
| Skill 检测 / MCP 检测 / 沙箱 | `/detection/skills`、`/detection/mcp`、`/detection/sandbox/list` |
| 敏感信息 / 运行时研判 / 模型访问 | `/protection/sensitive-data`、`/protection/runtime`、`/protection/model-access` |
| Gateway 应用 / 路由 / 请求 / 可观测 / 用量 | `/gateway/apps`、`/gateway/routes`、`/gateway/requests`、`/gateway/observability`、`/gateway/usage` |
| 用户 / 角色 / 组织目录 / 配置 / OpenAPI / 审计 | `/system/users`、`/system/roles`、`/system/directory`、`/system/settings`、`/system/openapi-keys`、`/system/audit` |

## 附录 C：端口与文件

| 项 | 默认值 |
| --- | --- |
| 控制台（web） | `80`，生产由 CLB 终止 HTTPS |
| 管理 API | 容器内 `8080`，只经 web 的 NGINX 反代 |
| Agent gRPC | `9443` |
| Gateway | `8443`（仅启用时） |
| Backend 配置 | `deployments/docker/backend.yaml`，只读挂载到 `/etc/axivow/backend.yaml` |
| Secret | `deployments/docker/secrets/` |
| Agent 发布目录 | `deployments/docker/agent-releases/`（只读）与控制台上传卷 |
| 迁移 | API/Worker 启动时自动执行，无需独立 migrator |

## 相关文档

- [产品功能展示](axivow-product-guide.md)：逐页截图与功能说明
- [部署架构](../architecture/deployment.md)：拓扑、网络、TLS、备份与升级
- [Docker 部署操作](../../deployments/docker/README.md)：一键部署、Agent 制品、Gateway
- [Agent 人工验收](../operations/agent-manual-test.md)：三平台安装、升级、卸载验收
- [Agent 升级计划操作与运维](../operations/agent-rollout.md)：控制台创建向导、推进、暂停、回滚与排障
- [Gateway 运维](../operations/gateway-runbook.md)：Bundle、凭证、KEK
- [Sandbox Runtime 运维](../operations/sandbox-runtime.md)：节点、Worker、排障与扩容
