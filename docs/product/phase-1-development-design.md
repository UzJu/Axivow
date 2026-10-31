# Axivow 首阶段开发设计

- 状态：待评审
- 日期：2026-10-31
- 依据：[Axivow 整体产品规划](product-roadmap.md)、[Backend 与 Agent 技术栈](../architecture/backend-stack.md)、[自托管容器部署架构](../architecture/deployment.md)

## 目标

交付一个可在企业自托管环境中运行的 Axivow 首阶段产品闭环：企业安全管理员登录平台、创建/管理用户并配置 RBAC；从平台获取 Endpoint Agent 下载/安装入口；在 macOS、Windows、Linux 端点安装、注册、升级、卸载 Axivow 自有探针；Agent 发现并上报 AI Agent 资产与组件；安全团队在控制台审查资产、Skill 风险和 Agent 多 Session 运行时事件，并通过平台发布策略、观察执行/阻断结果和审计记录。

首批实际接入 Claude Code。平台、协议和 Agent 核心保持产品无关，使后续扩展其他 AI Agent 主要通过新增 adapter/API 能力描述和配套前端迭代完成，不重写身份、资产、策略、Session/Trace、存储和控制台通用框架。

## 已确定的计划组织方式

先冻结共享协议与领域边界，再由 Backend、Agent、Frontend 按文件所有权并行开发，按端到端验收门逐步集成。共享协议包括 Agent 注册/控制、资产快照与差异、完整 Skill 内容上传、运行时事件/Session、策略和控制结果、检测任务/发现、登录/RBAC 管理 API。所有接口先写入 `api/` 契约，再由各模块实现。

## 首阶段必须交付

### 平台身份与 Agent 生命周期

- 自托管 Control Plane 使用本地账号密码登录，不依赖 OIDC/SSO。首次初始化管理员账号为 `admin` / `123456`，首次登录必须修改密码后才能进入控制台；密码使用 bcrypt cost 12 或更高代价哈希保存，不保存明文。提供登录/登出、用户管理、内置角色及资源授权；Backend 对每个请求执行认证、RBAC、租户隔离和审计。
- Endpoint Agent 注册、身份凭证签发/轮换/撤销、设备绑定、心跳、版本/OS/能力状态、最后在线状态、策略版本、事件接收状态。
- 控制台提供按平台/版本生成的 Agent 下载入口；macOS/Linux 提供安全校验的一条安装命令，Windows 提供签名安装包下载。
- Agent 支持原生安装、重复执行安全的升级、远程升级与失败回滚、完整卸载；卸载清理 Axivow 自身服务/二进制/身份/缓存/日志和其安装的 Claude Code 集成，不删除无关用户数据。
- macOS、Windows、Linux 均有可发布探针；采集和阻断按 OS/权限/客户端版本声明能力，不用一种系统的结果代替其他系统。

### AI 资产、组件与 Skill 评估

- Claude Code 发现和上报 Agent 产品/版本/路径/配置来源、工作区、Skill、MCP Server/Tool、Plugin、Prompt/指令文件、Hooks，以及模型 API 声明地址；支持的 OS 上关联进程实际网络端点。来源、端点和置信度有证据，不采集密钥值。
- 资产使用稳定 ID、版本/哈希、来源端点、首次/最近发现时间、Observed/Approved 状态和关系；重复、移除、离线及部分扫描状态可被解释。
- Agent 将授权的 Skill 完整内容和哈希通过独立上传 API 传到 PostgreSQL；明确内容访问权限、失败重试、大小限制、保留/删除、审计和存储加密。运行时事件 DLP 不改写 Skill 证据内容。
- Skill 检测含规则/静态分析与 AI 语义分析，带文件/行级证据、风险、置信度和建议；高风险/需验证任务进入独立 Linux gVisor `runsc` runner 沙箱。沙箱默认无网、一次性执行、不挂真实凭证或主机目录，生成可追溯评估报告。

### Claude Code 运行时保护

- Go Agent 生命周期、Settings Hooks 与随 Agent 发布的 JS/TS Mods adapter 均接入统一事件和策略管线；按 Claude Code 版本、CLI/Desktop/VS Code 表面逐事件报告覆盖能力。
- 同一端点支持多个并行/恢复 Session。运行事件按 Agent Instance、Session、Trace、Span/Event 关联；乱序、重复、断网重连不会串 Session，服务端幂等处理并可审计 ACK。
- 提供用户输入、模型回合可见扩展点、工具调用前后、权限请求、工具失败、子 Agent、会话结束等客户端支持事件；同步控制点支持 Observe/Block 策略，不把事后检测描述为事前阻断。
- 三平台 Probe 提供已批准范围内的 Hook 外可视证据，包括 Agent 进程、子进程、文件活动和网络端点；逐 OS 显示需要的权限、观察/阻断差异和未知范围。实际模型端点与配置声明分开记录，提供批准/已知中转/未知等可解释分类。
- Agent 对 Hooks/Mods/Probe 实际可见的发送前和运行时数据尽力检测并脱敏；记录未观察/未检查字段。阻断归平台策略配置，端点负责执行并回报下发、确认和可验证效果状态。
- 提供平台 Kill Switch/紧急停止控制，按 OS 和动作能力执行并显示命令、确认、失败、不支持、恢复及审计状态。

### 控制台与自托管交付

- 前端完成管理登录、用户/角色管理、Agent 下载/安装入口、端点在线/版本/策略状态、AI BOM 资产清单与关系、Skill 内容/扫描结果、Agent 与 Session 运行时 Trace、模型端点证据、Observe/Block 策略、事件调查、Kill Switch、审计和部署/覆盖缺口视图。
- 列表、详情、筛选、分页、时间线、加载/空/错误/无权限/未检测状态均使用 Backend API；不在前端做安全授权或策略判定。
- 以 Docker Engine + Compose v2 部署 Control Plane、Console、PostgreSQL；Gateway 不进入首阶段 Compose 发布包。隔离评测 runner 在独立 Linux 主机运行。配置、Secret、升级/迁移/备份遵守部署架构文档。

## 不作为首阶段范围的内容

- Hermes、OpenClaw 等额外 Agent 的可运行 adapter；只要求首阶段提供可扩展的通用协议、能力模型与前端呈现。
- 将 OS Hook 外 Probe 宣称为对所有进程/文件/网络的完整可见或强制阻断；各平台仅交付经过权限与效果验证的能力。
- AI Security Gateway 的实现与流量接入；它保留为平台后续能力，不作为首阶段部署、DLP 或验收依赖。首阶段 Agent 运行时 DLP 只覆盖 Hook/Mods/Probe 实际可见的内容，并报告未检查范围。
- 不承诺绕过 Agent 的网络行为可以被完整发现或拦截。
- Kubernetes/多节点高可用、多区域、自动弹性扩缩；首阶段按既定 Compose 自托管基线交付。

## 首阶段完成判定

首阶段不是以“服务能启动”或“收到事件”作为完成。必须在自托管环境中完成以下端到端验收：管理员建用户并分配角色；从控制台获取正确 OS 的 Agent 安装物；探针安装、注册、心跳、资产上报、在线升级和完整卸载可用；资产与完整 Skill 内容可查看并完成规则/AI/隔离评测；Claude Code 多 Session 运行时事件与策略结果可在 Trace 中追溯；Observe 不改变行为，已验证控制点的 Block 可拒绝命中动作；模型端点证据、Agent 可见字段 DLP 覆盖范围、Kill Switch 与审计在平台中可见；macOS/Windows/Linux 分别通过声明能力的验收；Docker Compose 安装、升级、备份恢复流程通过部署验收。Gateway 不作为本阶段部署或通过条件。

## 后续迭代方向

首阶段验收后，后续版本以扩展版本化协议/API、实现新的 AI Agent adapter 和支持能力、补充该 Agent 的资产/事件语义，并迭代通用前端呈现为主。新增能力需遵守既有资产、事件、Session/Trace、策略和授权边界；只有产品能力本身需要新域对象时才扩充通用模型。
