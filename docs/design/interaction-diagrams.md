# Axivow 全产品交互图解

> 配套规范：[交互与前后端逻辑规范](interaction-and-data-contracts.md)，v1.11，2026-10-31（2026-12-05 校订）。
> 本文每个菜单页面均有独立 Mermaid 图；先读总图，再按页面查看。图表示目标交互，不代表所有节点已有代码。AI Gateway 是正式一级菜单，不加进度标签；各能力实现/配置状态在页内说明，例外能力（规划）、部分聚合和可观测性能力仍按主规范逐步实现。
>
> 范围注记（2026-12-05）：图解页面集合以 2026-10-31 的规范为基线；此后新增「AI BOM → Agent 发布」「系统管理 → 组织目录 / OpenAPI 密钥」，安全防护的实际入口为「运行时策略」，这些新增页面与节点尚未补图。当前菜单与路由以 [`interaction-and-data-contracts.md`](interaction-and-data-contracts.md) 的 NAV-01a 和 `frontend/config/routes.ts` 为准。
> 实线表示导航或有明确业务依据的流程；虚线表示跨模块关联或有条件的证据关系。箭头不自动证明已发生调用、已完成执行或具备授权；全部读取与写入仍由后端校验。

## 1. 全产品总图：菜单与核心对象

```mermaid
flowchart TB
  Root["Axivow"] --> Overview["安全概览"]
  Root --> BOM["AI BOM"]
  Root --> Runtime["运行时安全"]
  Root --> Detection["安全检测"]
  Root --> Protection["安全防护"]
  Root --> Admin["系统管理"]
  Root --> Gateway["AI Gateway"]
  BOM --> Endpoint["终端"]
  BOM --> Agent["AI Agent"]
  BOM --> Skill["Skill"]
  BOM --> MCP["MCP"]
  BOM --> Model["AI 模型"]
  Runtime --> Alert["运行时告警"]
  Runtime --> Session["Agent 会话"]
  Runtime --> DataEvents["敏感数据事件"]
  Runtime --> Coverage["可观测性"]
  Runtime --> Response["响应动作"]
  Detection --> SkillScan["Skill 检测"]
  Detection --> MCPScan["MCP 检测"]
  Protection --> DLP["敏感信息防护"]
  Protection --> Threat["威胁操作防护"]
  Protection --> Injection["提示词攻击防护"]
  Protection --> Access["模型访问控制"]
  Admin --> Users["用户与角色"]
  Admin --> Engines["系统配置"]
  Admin --> Retention["数据与留存"]
  Admin --> Audit["审计日志"]
  Gateway --> Apps["应用与接入"]
  Gateway --> Routes["模型与路由"]
  Gateway --> Requests["请求记录"]
  Gateway --> Usage["用量与健康"]
  Endpoint -. "部署与来源" .-> Agent
  Agent -. "组件关系" .-> Skill
  Agent -. "组件关系" .-> MCP
  Agent -. "配置或请求证据" .-> Model
  Agent -. "实例与会话" .-> Session
  Skill -. "固定版本" .-> SkillScan
  MCP -. "固定配置与工具证据" .-> MCPScan
  DLP -. "检测与实际动作" .-> DataEvents
  DataEvents -. "满足规则才升级" .-> Alert
  Alert -. "按对象发起" .-> Response
```

终端与 AI Agent 是两个核心调查维度；Skill、MCP、AI 模型是专项台账。进程/网络保留在终端、会话和告警详情，不另设菜单。

## 2. 全产品总图：数据与处置闭环

对应 OBJ、COUNT、FLOW 全部规则。

```mermaid
flowchart LR
  Probe["端点 Probe / 产品 adapter"] --> Inventory["资产、版本、观测与覆盖缺口"]
  Probe --> Events["运行时事件与健康证据"]
  Inventory --> Views["终端 / Agent / Skill / MCP / 模型视图"]
  Inventory --> Content["完整 Skill 包 · 固定 hash"]
  Content --> Assessment["静态 / AI / 沙箱 · 分来源报告"]
  Assessment --> Findings["组件风险发现"]
  Events --> Sessions["Session / Run / Trace / Event"]
  Events --> Coverage["采集覆盖与数据健康"]
  Sessions --> Alerts["运行时检测与聚合告警"]
  Findings --> Case["关联处置记录"]
  Alerts --> Case
  Case --> Decision["治理决定与目标范围"]
  Decision --> Policy["策略发布与目标应用"]
  Decision --> Action["响应任务"]
  Policy --> Actual["实际执行结果 / 不支持 / 未确认"]
  Action --> Actual
  Actual --> Updated["更新风险、覆盖与处置进度"]
  Updated --> Views
  Gateway["Gateway · 实际承载流量"] -. "有明确关联才合并" .-> Sessions
  Gateway --> GatewayDecision["请求 / 响应检查与执行证据"]
  GatewayDecision --> Alerts
  Audit["授权、脱敏、审计与留存贯穿全链路"] -.-> Case
  Audit -.-> Content
  Audit -.-> Actual
```

## 3. 安全概览

对应 FLOW-01、QUERY、COUNT。摘要由服务端聚合，不能从第一页推全量。

```mermaid
flowchart LR
  Scope["组织授权范围 / 设备组 / 时间窗"] --> Summary["服务端聚合与数据新鲜度"]
  Summary --> Scale["终端 / Agent / 组件规模"]
  Summary --> Risk["资产风险 / 运行时风险"]
  Summary --> Health["覆盖异常 / 任务积压"]
  Scale --> List["带相同筛选进入对应列表"]
  Risk --> List
  Health --> List
  Summary --> Quality{"查询是否完整？"}
  Quality -->|是| Counts["显示明确去重口径的数量"]
  Quality -->|否| Partial["未知 / 局部失败 / 旧值及更新时间"]
```

## 4. AI BOM

### 4.1 终端

对应 FLOW-02、COUNT-01a/01b。每终端的 Skill 必须能打开该机实际观测的内容版本。

```mermaid
flowchart TB
  List["终端列表 · 搜索/组/系统/状态/风险"] --> Host["选择一台电脑"]
  Host --> Scale["Agent / Skill / MCP / Plugin 数量"]
  Host --> Risk["资产风险 / 运行时风险 / 覆盖异常"]
  Host --> Agents["该电脑的 Agent 实例与工作区"]
  Agents --> Components["组件及实际版本 / 路径 / 来源"]
  Components --> Skill["该终端 Skill 清单与授权完整内容"]
  Host --> Models["该终端模型配置与端点证据"]
  Host --> Evidence["关联进程 / 文件 / 网络证据"]
  Host --> Tasks["安装 / 升级 / 卸载 / 诊断任务"]
  Risk --> Detail["带终端与版本条件下钻"]
  Agents -.-> Sessions["该实例会话"]
  Tasks --> Result["等待执行回报，不将创建任务视为完成"]
```

### 4.2 AI Agent

对应 OBJ-01a、FLOW-03。产品汇总不替代精确实例。

```mermaid
flowchart LR
  Product["Agent 产品列表"] --> Summary["终端数 / 风险终端 / 组件与版本分布"]
  Product --> Hosts["关联终端"]
  Hosts --> Instance["终端上的具体实例 · OS 用户/表面"]
  Instance --> Workspace["工作区与 BOM 关系"]
  Workspace --> Version["组件与具体 hash/版本"]
  Version --> Evidence["来源 / 检测 / 风险 / 变更"]
  Instance --> Sessions["会话与运行时告警"]
  Instance --> Coverage["能力与实际覆盖"]
  Summary -. "按风险版本查有效部署" .-> Hosts
```

### 4.3 Skill

对应 FLOW-04/04a、COUNT-01c。存在、加载、使用是不同证据，不是强制顺序。

```mermaid
flowchart TB
  List["Skill 目录 · 资产去重"] --> Skill["选择 Skill"]
  Skill --> Version["选择版本 / 内容 hash"]
  Version --> Deploy["各终端部署、Agent、用户、工作区、路径"]
  Deploy --> Selected["选择终端的实际观测版本"]
  Selected --> Permission{"有内容读取权限且内容可用？"}
  Permission -->|是| Files["完整包文件树 / 授权预览 / 受控下载"]
  Permission -->|否| Reason["元数据保留 · 无权限/失败/超限/过期原因"]
  Version --> Reports["评估报告与历史证据"]
  Version --> Relations["发现 / 配置或加载 / 实际使用证据"]
  Reports --> Impact["部署暴露终端与实际使用终端分别统计"]
  Relations --> Impact
```

### 4.4 MCP

对应 FLOW-03、NAV-01。Server 与 Tool 分层计数。

```mermaid
flowchart LR
  Servers["MCP Server 目录"] --> Server["Server 资产与配置版本"]
  Server --> Config["传输方式 / 命令或 URL / 来源"]
  Server --> Deploy["关联终端 / Agent 实例 / 工作区"]
  Server --> Tools{"是否采集工具清单？"}
  Tools -->|是| ToolList["下属 Tools 与能力"]
  Tools -->|否| Unknown["未检查 · 不推算 Tool 数"]
  Server --> Risk["风险 / 批准 / 覆盖"]
  ToolList -. "有明确调用证据" .-> Calls["关联 Session 与工具调用"]
  Config --> Redacted["凭证仅显示键名/存在性，不返回密钥值"]
```

### 4.5 AI 模型

对应 FLOW-07a。配置普及度不等于调用量，兼容协议不证明中转。

```mermaid
flowchart TB
  Entry["AI 模型"] --> Models["模型页签 · model ID / 别名"]
  Entry --> Endpoints["端点页签 · 规范化 base URL"]
  Config["配置声明 · env_var / endpoint / 来源"] --> Endpoints
  Config --> Identified{"明确采集 model ID？"}
  Identified -->|是| Models
  Identified -->|否| Unknown["模型未识别，仍保留端点"]
  Models --> Distribution["终端 / Agent / 用户与工作区分布"]
  Endpoints --> Distribution
  Distribution --> Popular["配置普及度 · 去重终端数"]
  Requests["明确调用证据 · 时间窗"] --> Active["实际使用终端 / Session / 请求排行"]
  Connections["仅连接证据"] --> Connected["实际连接排行，不算模型调用量"]
  Endpoints --> Classification["目录或人工证据分类"]
  Classification --> Types["供应商直连 / 企业代理 / 已知中转 / 自托管 / 未知"]
  Types --> Approval["批准与风险单独展示"]
```

## 5. 运行时安全

### 5.1 运行时告警

对应 FLOW-05a、FLOW-06、NAV-01a。原始事件不是告警，告警聚合不丢失原始证据。

```mermaid
flowchart LR
  Events["运行时事件 / 策略与 DLP 证据"] --> Detect["适用检测与规则判断"]
  Detect --> Alert["生成告警 · 明确风险依据"]
  Alert --> Group["按定义聚合/去重 · 保留发生次数"]
  Group --> List["运行时告警 · 严重度/终端/Agent/时间/状态"]
  List --> Detail["证据 / 实例 / Session / 资产版本"]
  Detail --> Case["关联处置记录 · 分派与调查"]
  Case --> Action["策略或响应任务"]
  Action --> Result["实际回报与复核"]
  Result --> Close["按依据更新告警状态，不批量假关闭关联风险"]
```

### 5.2 Agent 会话

对应 FLOW-06a。全局列表可直接查，层级树用于下钻，不是进入会话的必经路径。

```mermaid
flowchart TB
  Global["授权范围内全局会话列表"] --> Filter["终端 / Agent 实例 / 工作区 / 时间 / 风险"]
  Host["终端详情"] -. "携带筛选" .-> Filter
  Agent["Agent 实例详情"] -. "携带筛选" .-> Filter
  Filter --> Session["选择 Session"]
  Session --> Overview["身份 / 状态 / 时间 / 风险与覆盖摘要"]
  Session --> Runs["首次启动 / 恢复 / 分支 Run"]
  Runs --> Timeline["时间线 / 有依据的 Turn、Trace、Span 执行树"]
  Timeline --> Calls["模型、工具/MCP、子 Agent、策略/DLP"]
  Timeline --> Evidence["有明确关系的系统证据"]
  Session --> Tabs["关联资产 / 告警处置 / 策略执行 / 采集覆盖"]
  Unlinked["关联不足的事件"] --> Separate["未关联证据区，不强塞入会话"]
  Missing["内容受限或字段未采集"] --> Explanation["权限/覆盖提示，不生成虚假成功节点"]
```

### 5.3 可观测性

对应 FLOW-06b。能力、接入、实际证据和健康是四类不同事实。

```mermaid
flowchart TB
  Scope["终端 → Agent 实例 · OS/版本/表面筛选"] --> Matrix["覆盖矩阵"]
  Matrix --> Columns["生命周期 / 工具MCP / 模型 / 系统证据 / 策略 / 数据健康"]
  Columns --> Cell["展开单元格"]
  Cell --> Capability["理论支持能力"]
  Cell --> Integration["安装 / 启用 / 权限状态"]
  Cell --> Evidence["最近发生与接收时间 / 实际证据"]
  Cell --> Gaps["缺口 / 延迟 / 积压 / 丢弃 / 未关联"]
  Evidence --> Check{"窗口内没有事件？"}
  Check -->|没有适用行为且接入正常| Quiet["近期无事件，不判故障"]
  Check -->|有预期信号缺失或健康异常证据| Fault["采集异常及依据"]
  Check -->|依据不足| Unknown["未知，不能直接刷绿或报故障"]
  Gaps --> Diagnose["诊断 / 修复指引 / 终端或会话"]
  Diagnose --> Recheck["等待新检查与回报再更新状态"]
```

### 5.4 敏感数据事件

对应 FLOW-05d、FLOW-09。命中、实际动作与聚合告警分开，正文受限。

```mermaid
flowchart TB
  Policy["不可变识别规则与策略版本"] --> Input["适用控制点可见字段"]
  Input --> Detect["敏感信息检测"]
  Detect --> Event["保存脱敏命中事实与证据位置"]
  Event --> Action["detected / would_redact / redacted / denied 等真实结果"]
  Event --> List["按终端/会话/类别/规则/动作检索"]
  List --> Detail["受控证据、覆盖缺口与关联请求"]
  Event --> AlertRule{"满足告警条件？"}
  AlertRule -->|是| Alert["聚合告警并关联原始命中"]
  AlertRule -->|否| Record["保留命中，不产生告警"]
  Detail --> Permission["服务端正文权限与读取审计"]
```

### 5.5 响应动作

对应 FLOW-10。恢复限制不等于恢复所有已发生副作用。

```mermaid
flowchart TB
  Select["从终端/实例/会话选择目标"] --> Preview["目标快照、能力、影响、原因"]
  Preview --> Auth["后端授权与幂等检查"]
  Auth --> Task["返回 action ID · 任务已创建"]
  Task --> Send["送达 → 确认 → 执行"]
  Send --> Outcomes["成功 / 失败 / 不支持 / 回滚 / 过期"]
  Task --> Unknown["离线/超时结果未知 · 先查询不重复执行"]
  Outcomes --> Case["更新关联处置与审计"]
  Outcomes --> Recover["有条件发起新的关联恢复任务"]
  Recover --> Recovery["恢复实际回报与不可恢复部分说明"]
```

## 6. 安全检测

### 6.1 Skill 检测

对应 FLOW-04/04b/04c、FLOW-05c。任务与报告/风险发现位于检测页内，复用统一评估模型。

```mermaid
flowchart TB
  Entry["Skill 检测页 / 台账带版本进入"] --> Version["固定 asset_version/hash"]
  Version --> Ready{"完整内容与检测能力可用？"}
  Ready -->|否| Origin{"主动还是自动？"}
  Origin -->|主动| Explain["前置原因与修复，等待请求需独立契约"]
  Origin -->|自动| Intent["去重等待意图 / 超时原因"]
  Intent -->|条件满足| Ready
  Ready -->|是| Run["创建评估任务"]
  Run --> Detectors["静态 / AI / 隔离沙箱，逐检测器记录"]
  Detectors --> Report["报告与版本级风险发现"]
  Report --> Impact["受影响终端 / Agent / 部署版本"]
  Impact --> Triage["处置、风险接受、恶意复核或新运行复评"]
```

### 6.2 MCP 检测

对应 FLOW-05c。MCP 检测不能复用 Skill 包格式假装检查完成。

```mermaid
flowchart TB
  Entry["MCP 检测页 / Server 台账进入"] --> Version["固定配置版本与可得工具证据"]
  Version --> Scope["命令/URL/传输/权限/工具描述/依赖"]
  Scope --> Ready["检查检测器、字段完整性与授权"]
  Ready --> Static["配置与语义检查"]
  Ready --> Dynamic["如需动态连接：独立隔离与网络/凭证边界"]
  Static --> Report["逐来源任务、报告与风险发现"]
  Dynamic --> Report
  Ready --> Missing["缺失工具清单或能力则标未检查"]
  Report --> Impact["关联终端/实例与对应版本影响"]
  Impact --> Triage["分派、修复、复评与治理决定"]
```

## 7. 安全防护

### 7.1 敏感信息防护

对应 FLOW-08a、FLOW-09。识别规则与运行时命中分开，变更必须版本化。

```mermaid
flowchart TB
  Categories["内置 / 自定义敏感数据类别"] --> Rule["正则、样例、反例与排除条件"]
  Rule --> Validate["服务端语法、复杂度与匹配资源校验"]
  Validate --> Preview["服务端引擎样例验证"]
  Preview --> Scope["目标、字段、方向与实际可见控制点"]
  Scope --> Action["告警 / 脱敏 / 阻断 · 能力允许时"]
  Action --> Publish["保存不可变版本并授权发布"]
  Publish --> Deploy["详情内查看部署、应用与实际执行证据"]
  Deploy -.-> Events["运行时敏感数据事件与关联告警"]
```

### 7.2 威胁操作防护

对应 FLOW-08a、FLOW-10。系统观察不等于同步阻断。

```mermaid
flowchart LR
  Object["命令 / 敏感路径 / 工具或 MCP 操作"] --> Condition["条件、例外、目标实例与范围"]
  Condition --> Capability["OS/版本/adapter/同步控制能力检查"]
  Capability --> Mode["观察 或 拦截"]
  Mode --> Publish["校验、修订与授权发布"]
  Publish --> Result["目标应用与真实执行回报"]
  Result --> Evidence["命中、告警与审计"]
  Capability --> Gap["不支持则说明，不把事后发现当已阻断"]
```

### 7.3 提示词攻击防护

对应 FLOW-08a。检测范围与概率判断必须可解释。

```mermaid
flowchart TB
  Range["用户输入 / 工具结果等实际可见内容"] --> Detector["规则/语义检测器、版本与阈值"]
  Detector --> Conditions["目标范围、例外与处理动作"]
  Conditions --> Publish["保存、发布与部署结果"]
  Publish --> Runtime["实际检测与控制点执行"]
  Runtime --> Evidence["置信度、触发依据、动作与覆盖缺口"]
  Evidence --> Alert["满足条件时生成告警与调查上下文"]
  Evidence --> Bound["不宣称完整上下文或全部输出已事前拦截"]
```

### 7.4 模型访问控制

对应 FLOW-07a、FLOW-08a、FLOW-11。批准目录与实际执行分开。

```mermaid
flowchart TB
  Catalog["AI BOM 模型与端点目录"] --> Conditions["允许/禁止、未知/中转处理与目标范围"]
  Conditions --> Path["选择适用路径与检查能力"]
  Path --> Config["配置声明检查"]
  Path --> Hook["受支持的 Agent 控制点"]
  Path --> Network["受支持的网络强制能力"]
  Path --> Gateway["Gateway 实际代理请求"]
  Config --> Publish["校验与发布共享策略修订"]
  Hook --> Publish
  Network --> Publish
  Gateway --> Publish
  Publish --> Evidence["各目标应用与执行结果，不保证所有外联被阻止"]
```

### 7.5 共用机制：版本、部署与例外

对应 FLOW-08、STATE-03。这里是各防护详情的能力，不是新增独立菜单。

```mermaid
flowchart LR
  Draft["草稿与服务端校验"] --> Revision["不可变修订/hash"]
  Revision --> Review["范围、差异、能力与授权检查"]
  Review --> Publish["发布"]
  Publish --> Received["目标收到"]
  Received --> Applied["目标确认应用"]
  Applied --> Result["适用控制点的实际结果"]
  Applied --> Quiet["未发生适用行为，不伪造成功次数"]
  Review --> Unsupported["不支持 / 未确认 / 过期原因"]
  Revision --> Exception["详情内例外申请、授权与有效期"]
  Exception --> ApplyException["限范围下发、到期/撤销与审计"]
  Result --> Rollback["需要时回滚并重新分发"]
```

## 8. 能力与页面边界

检测页复用 AssessmentRun/Finding，防护页复用 Policy/Revision/部署/例外，响应动作复用 Action。资产批准、检测触发、识别规则与运行时防护不可互相替代。正式菜单的存在不证明后台能力已实现，缺少配置或执行能力在页内明确说明。

## 9. AI Gateway

### 9.1 应用与接入

对应 FLOW-11。应用不要求有终端身份。

```mermaid
flowchart LR
  Enable["启用 Gateway 能力"] --> App["登记应用与调用身份"]
  App --> Credential["服务端引用受控凭证"]
  Credential --> Setup["接入地址、授权模型与策略"]
  Setup --> Check["连通性检查"]
  Check --> Traffic["实际代理请求"]
  Traffic --> Proof["接入证据与覆盖范围"]
  App -. "可选且有明确依据" .-> Endpoint["Endpoint / Agent / Session 关联"]
```

### 9.2 模型与路由

对应 FLOW-07a、FLOW-11。模型资产目录与路由配置关联，不重复造模型台账。

```mermaid
flowchart TB
  Catalog["AI BOM 模型/端点目录"] --> Route["应用路由配置"]
  Route --> Provider["批准供应商/端点与 Secret 引用"]
  Route --> Limits["模型授权 / 限额 / 失败策略"]
  Route --> Policy["请求与响应安全策略"]
  Provider --> Publish["校验与发布可追溯路由版本"]
  Limits --> Publish
  Policy --> Publish
  Publish --> Attempts["请求执行与路由尝试证据"]
  Attempts --> Failure["故障不自动切换未批准供应商或绕过检查"]
```

### 9.3 请求记录

对应 FLOW-11、DLP。逻辑请求与重试尝试分开。

```mermaid
flowchart LR
  Request["逻辑请求 ID · 应用/模型/时间"] --> In["请求检测与数据变换"]
  In --> Deny["策略拒绝 · 不发送上游"]
  In --> Allow["允许或变换后发送"]
  Allow --> Attempts["一个或多个路由/重试尝试"]
  Attempts --> Response["响应检查与数据变换"]
  Response --> Result["客户端结果与执行证据"]
  Request -. "明确 correlation ID" .-> Session["关联 Agent Session，可为空"]
  Deny --> Record["脱敏记录 / 策略 / 错误与时延"]
  Result --> Record
```

### 9.4 用量与健康

对应 COUNT、FLOW-11。缺少计量不填零，估算和实测分开。

```mermaid
flowchart TB
  Scope["应用/模型/路由/时间与授权范围"] --> Metrics["服务端计量与健康聚合"]
  Metrics --> Requests["逻辑请求数 / 尝试数"]
  Metrics --> Tokens["Token与成本 · 可信来源/估算标记"]
  Metrics --> Latency["延迟 / 错误 / Provider 可用性"]
  Metrics --> Security["拒绝 / 脱敏 / 未检查范围"]
  Requests --> Drill["带筛选查看请求或路由详情"]
  Tokens --> Drill
  Latency --> Drill
  Security --> Drill
  Metrics --> Missing["无数据/不完整与真实零值区分"]
```

## 10. 系统管理

### 10.1 用户与角色

对应 AUTH、FLOW-12。首阶段按现有五个内置角色，不能前端自行合成权限。

```mermaid
flowchart LR
  Admin["有用户管理权限"] --> List["用户与后端角色清单"]
  List --> Change["创建 / 角色变更 / 启停"]
  Change --> Check["组织授权、最后管理员等服务端约束"]
  Check --> Save["保存并按规则更新会话权限"]
  Save --> Audit["审计与敏感缓存失效"]
  List --> Read["只读用户按权限查看"]
  Denied["无写权限"] --> Disabled["界面说明，后端仍拒绝越权写入"]
```

### 10.2 系统配置

对应 FLOW-12/13。Probe 部署仍在终端入口，此处统一管理外部连接及订阅。

```mermaid
flowchart TB
  Kind["选择接入、检测引擎或集成类型"] --> Config["连接配置与 Secret 引用"]
  Config --> Engine["检测器/模型版本、可用性与内容外发策略"]
  Engine --> Jobs["Skill/MCP及防护页面按实际能力引用"]
  Config --> Fields["订阅事件、授权范围与外发字段"]
  Fields --> Verify["连接验证与启用"]
  Verify --> Delivery["脱敏后投递"]
  Delivery --> Success["成功回执与审计"]
  Delivery --> Failure["失败原因、退避与失败队列"]
  Failure --> Retry["沿原幂等标识重投"]
  Retry --> Delivery
```

### 10.3 数据与留存

对应 FLOW-04a、FLOW-12。包内容与元数据、日志与审计可有不同保留规则。

```mermaid
flowchart LR
  Data["按数据类型与组织选择范围"] --> Policy["配置采集、内容访问与保留期限"]
  Policy --> Preview["查看影响与到期对象"]
  Preview --> Apply["授权保存与审计"]
  Apply --> Expire["按规则到期处理"]
  Expire --> Content["原始内容/事件不可再读取"]
  Expire --> Metadata["按允许范围保留引用和摘要"]
  Metadata --> UI["显示已过期，不显示安全或加载失败"]
  Expire --> Backup["备份保留/物理清理按独立策略说明"]
```

### 10.4 审计日志

对应 FLOW-12、AUTH。审计访问权限不自动授予原始正文读取权限。

```mermaid
flowchart TB
  Source["登录、配置、内容访问、策略、处置等操作"] --> Audit["服务端审计记录"]
  Audit --> List["按操作者/对象/结果/时间/request_id 检索"]
  List --> Detail["原因、变更摘要、关联业务对象"]
  Detail --> Permission["跳转对象后重新校验对应权限"]
  List --> Export["授权导出 · 实现后可用"]
  Export --> Snapshot["固定筛选与权限范围、脱敏与有效期"]
  Snapshot --> Record["导出及下载自身也留审计"]
```

## 11. 通用图：前后端一次操作如何完成

对应 API-03、UI-01/02、QUERY-02。此图适用于所有可写页面。

```mermaid
sequenceDiagram
  actor User as 用户
  participant UI as 页面
  participant API as 后端 API
  participant Store as 状态与任务存储
  participant Worker as Worker / Endpoint / Gateway
  User->>UI: 选择明确目标并提交
  UI->>UI: 校验输入，保持一次意图的幂等键
  UI->>API: 提交目标、版本、原因和幂等键
  API->>API: 校验身份、组织、权限、版本与能力
  alt 校验失败或冲突
    API-->>UI: code / message / request_id
    UI-->>User: 保留输入，说明原因与恢复入口
  else 接受异步任务
    API->>Store: 保存任务与必要审计
    API-->>UI: task ID 与当前真实状态
    UI-->>User: 任务已创建，尚未执行完成
    Worker->>Store: 领取或接收任务
    Worker->>Store: 实际结果与证据回报
    UI->>API: 按 task ID 查询状态
    API->>Store: 查询授权范围内结果
    Store-->>API: 状态、原因与证据
    API-->>UI: 实际执行结果
    UI-->>User: 展示结果，更新关联页面缓存
  end
  Note over UI,API: 请求超时先查原任务，不自动换键重复执行
```

## 12. 补充图：资产变化与风险判定闭环

对应 FLOW-04b/04c、FLOW-05b、COUNT-01d。接受风险不抹去风险，确认恶意与是否批准独立。

```mermaid
flowchart TB
  Change["新资产/hash或检测配置变化"] --> Intent["创建或去重评估意图"]
  Intent --> Ready{"完整内容、权限与检测能力满足？"}
  Ready -->|否| Wait["等待条件 / 超时原因 / 有限重试"]
  Wait --> Ready
  Ready -->|是| Run["固定版本与配置运行评估"]
  Run --> Evidence["分来源结果与证据"]
  Evidence --> Verdict["疑似恶意候选"]
  Verdict --> Confirm["独立授权确认 / 排除 / 复核撤销"]
  Evidence --> Impact["按有效版本关系重算部署影响"]
  Confirm --> Impact
  Impact --> Risk["存在风险资产与终端"]
  Risk --> Pending["待处置"]
  Risk --> Accepted["已接受但仍存在 · 原因与有效期"]
  Accepted -->|到期重新审查| Pending
  Pending --> Fix["修复与复评，并核对旧版部署"]
  Fix --> Verified["有依据地解决对应范围"]
  Verified --> Views["更新终端/Agent/Skill/总览与处置记录"]
  Impact --> Views
```

## 13. 图解维护

各图跟随主规范的规则编号维护；新增菜单、对象身份、计数、状态、权限、API 或执行语义时同步修改对应图。图中“规划”节点不能替代契约与实现状态说明。本次仅编写文档，未运行代码测试或 Mermaid 渲染验收。
