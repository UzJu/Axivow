# 公众号文章草稿：Axivow 产品发布

> 用途：微信公众号首发/宣传。正文可直接粘贴到公众号编辑器，图片按文中顺序上传即可。
> 事实口径：全部取自仓库 README、`docs/product/axivow-product-guide.md` 与 `docs/product/screenshots/2026-12/`，未使用仓库外的数字、客户案例或认证信息。

---

## 标题候选（三选一）

1. **AI Agent 正在接管你的终端，安全边界准备好了吗？**
2. **给 Claude Code、Cursor、Codex 建一本"会说话"的资产台账**
3. **我们做了一个 AI Agent 的统一安全平台，现在开源了**

摘要（120 字内，发布时填）：Agent 能读文件、跑命令、连模型了，但组织里没人说得清哪台机器装了什么、读过什么、拦没拦住。Axivow 把资产、运行时、检测、防护和网关放进同一个 Control Plane。

---

## 正文

### 导语

过去一年，AI Agent 变化的不是"好用程度"，而是**权限结构**——它们从"回答问题"，变成了能读文件、跑命令、连内部系统的执行者。编程助手是最先普及的一类，桌面智能助手和 IDE 内置助手演变得同样快。

一个典型的周一上午：一位工程师把新的 MCP Server 加进了 Cursor，这个 Server 能读仓库、能读本地配置、能调内部 API；另一位同事给 Claude Code 装了一个社区 Skill，用来"自动整理日志"；还有人的 Codex 正在无人值守地跑一批重构任务；旁边一台机器上，桌面智能助手也连上了本地目录和两个 MCP Server。

这些操作都很正常，也都很高效。但它们有一个共同点：**没有留下任何可审计的记录**。

哪台机器装了什么 Agent、什么版本？这些 Agent 读过哪些文件、调过哪些工具、连过哪些模型地址？某个 Skill 里的危险命令和外联域名，装进去之前有人看过吗？

这就是 AI Agent 时代的安全"三无"：**无台账、无可见性、无边界**。

### 先看数据：Agent 在普及，治理在掉队

这不是危言耸听，四组已公开的调查数字把落差摆得很清楚：

| 调查（时间 · 样本） | 关键数字 | 意味着什么 |
| --- | --- | --- |
| Zapier（2026.09 · 513 位企业负责人） | 88% 在用或测试 Agent；生产环境比例 40% → 71% | 一年前使用率还只有 72% |
| SAP LeanIX（2026.03 · 228 位企业架构负责人） | 98% 已部署或计划部署；仅 17% 看得清实际表现 | 48% 连"谁负责 Agent"都不明确 |
| NeuralTrust（2026.06 · 160+ CISO） | 19.5% 发生过 Agent 安全事件；68% 涉及提示注入 | 仅 29% 有完整控制，25% 完全没有；71% 的控制缺失或不适配 |
| Salt Security（2026 H2 · 全球企业） | 49.8% 确认或怀疑 Agent 越权动作；12.5% 端到端可见 | 可见范围要覆盖到每一次 MCP 调用和 API 访问 |

一边是接近饱和的采用率，一边是两成左右的可见性和控制。**"能装上"和"能管住"之间的这条沟，就是 Axivow 要解决的问题。**

### 一、传统安全工具，够不到 Agent 这一层

EDR 看进程，DLP 看流量，代码扫描看仓库。但 AI Agent 的活动横跨终端、会话、工具调用和模型请求四个平面，而且每个产品的接入方式都不一样——Claude Code 用 Settings Hooks 加 Mods 插件，Codex 和 Cursor 用 hooks.json，Cline 用文件式 Hook 脚本，OpenClaw 走插件与版本能力协商。

桌面助手又是另一种接法：Claude Desktop 把 MCP 配置写在 `claude_desktop_config.json`，和 IDE 里的 Agent 完全不在一个平面。

每接一个产品就重写一套采集和策略，这是大多数团队在 Agent 安全上停步的地方。

### 二、Axivow：AI Agent 统一安全平台

Axivow 是面向 AI Agent 生态的统一安全平台，保护 Agent、Skill、MCP 集成与 Prompt。我们把**资产发现、运行时防护、安全检测、访问控制、AI 网关与审计治理**放进同一套 Control Plane，覆盖从开发、评估到部署运行的完整生命周期。

首批完整适配 Claude Code，同时支持 Codex、Cursor、Cline、Kilo Code、OpenClaw、Qoder、WorkBuddy、Hermes 与 DeepSeek Harness；桌面侧也不遗漏——Claude Desktop 的安装和 `claude_desktop_config.json` 里的 MCP 配置同样作为资产被发现，Claude Code 的 CLI、Desktop、VS Code 三个运行表面分别协商能力。

架构上分三层：

- **端点 Agent**：以原生服务运行在 macOS / Windows / Linux 上（LaunchDaemon / 服务 / systemd），负责采集运行时事件并执行策略；
- **Backend Control Plane**：Go 实现的 REST API、Agent gRPC、异步 Worker，可选的 AI Gateway 数据面，PostgreSQL 存储；
- **Web 控制台**：所有结论都可下钻到证据。

一个关键设计：产品专属的 Hook/插件逻辑全部收在各家 adapter 里，而资产、会话、事件、策略和审计使用同一套通用领域模型。新增一个 Agent 产品的接入，不应该意味着重写一遍平台。

### 三、五个能力，对应五类真问题

#### 1. AI BOM：先回答"我们到底有什么"

资产台账从六个视角展开：终端、Agent 发布、AI Agent、Skill、MCP 与 AI 模型。

终端视角回答"哪台电脑装了什么"；AI Agent 视角以产品为中心聚合全组织的实例与组件；Skill 和 MCP 支持反查使用方；模型视角从地址汇总访问情况。每一条资产都有归属、版本、来源、路径和观测证据。

![安全概览](../product/screenshots/2026-12/02-overview.jpg)

*安全概览：资产、风险、会话、评估任务一屏汇总*

![终端资产](../product/screenshots/2026-12/03-endpoints.jpg)

*终端资产：每台终端装了哪些 Agent、组件、覆盖范围与风险*

![AI Agent 资产](../product/screenshots/2026-12/04-assets.jpg)

*AI Agent 资产：按产品聚合全组织的实例、组件与覆盖缺口*

#### 2. 运行时安全：会话能回放，事件能对账

Agent 的每一次会话、Prompt、工具调用和策略判定都会被记录。告警不止告诉你"命中了一条规则"，而是给出完整的证据链：AI 研判结论、置信度、策略决策、**实际执行结果**、事件链和处置记录，并且可以一键跳回原始会话。

敏感数据事件按分类汇总，证据抽屉展示命中字段、脱敏片段、采集来源和策略动作；原文查看受权限、留存策略与审计约束。

![运行时会话回放](../product/screenshots/2026-12/08-runtime-sessions.jpg)

*Agent 会话：左侧列表、右侧回放，含执行链路与安全研判*

![告警详情](../product/screenshots/2026-12/09b-alert-detail.jpg)

*告警详情：AI 研判、策略决策与实际执行结果分开记录*

#### 3. 安全检测：Skill 与 MCP 在装进去之前先过一遍

Skill 检测对归档执行静态规则与 AI 语义分析，覆盖危险命令、凭据泄露、敏感路径和指令覆盖，报告精确到文件与行号。MCP 检测基于配置与清单做风险核对，按 Server 展示工具清单、使用规模和审批状态。

需要动态验证时，可以交给沙箱运行时：独立的 Manager / Worker 在专用 Linux 节点创建 runc 容器或 Kata 微虚拟机，出站流量默认拒绝，经 Egress Gateway 按白名单放行。

![Skill 检测任务](../product/screenshots/2026-12/13-detection-skills.jpg)

*Skill 检测：静态规则 + AI 语义分析的任务列表*

![检测报告详情](../product/screenshots/2026-12/13b-detection-task-detail.jpg)

*检测报告：风险精确到文件与行号，附模型与 token 用量*

#### 4. 安全防护：敏感信息、AI 研判、模型访问控制

内置三十余类敏感信息识别规则，覆盖云厂商凭据、代码托管令牌、数据库连接串等，支持自定义分类，可按"观察·仅记录"或"拦截·执行动作"两种模式发布。

运行时 AI 研判支持同步兜底研判（动作执行前调用模型）、异步告警研判（只给建议，不改变已发生的动作）、**影子模式**（照常出结论，但不影响真实动作）和灰度范围控制；还能按整个会话的累计风险分设置阻断阈值。

模型访问控制则把"这个终端能不能连这个模型地址"变成可下发、可回报的规则。

![运行时 AI 研判](../product/screenshots/2026-12/19-protection-runtime.jpg)

*运行时 AI 研判：影子模式、灰度范围与阻断阈值*

![模型访问控制](../product/screenshots/2026-12/20-protection-model-access.jpg)

*模型访问控制：规则下发与终端实际执行回报*

#### 5. AI Gateway：模型流量也要有账本

AI Gateway 是独立的模型流量数据面，支持虚拟 Key 接入和透传接入、按 Host/Path 配置路由、记录每个请求的安全决策（放行 / 告警 / 阻断 / 拒绝），并追踪调用链、输入输出 token、总延迟与 TTFT。

![网关请求详情](../product/screenshots/2026-12/23b-gateway-request-detail.jpg)

*Gateway 请求详情：安全决策、上游与延迟*

![用量与健康](../product/screenshots/2026-12/25-gateway-usage.jpg)

*用量与健康：Token、延迟与检测覆盖*

### 四、一条设计原则：不假装全知

在做的过程中，我们反复回到同一条原则，这也是 Axivow 和其他工具最不一样的地方：

**看不到的，标"未知"，不写"安全"。观察到的，不表述为"已阻断"。**

具体到界面里：

- 端点没上报的字段，控制器明确显示为未知/未检查，不据此判定安全；
- 策略下发、网关确认、端点实际执行分成三层记录，"已下发"不等于"已生效"；
- MCP 检测里"未命中规则"不会被包装成"安全"；
- 告警统计区分"待处理"和"执行结果待核查"，避免把未读的工具返回误报成已执行。

安全产品最容易犯的错，是把"没看见问题"包装成"没有问题"。我们选择把覆盖缺口摆在界面上——因为一份诚实的风险清单，比一个全绿的仪表盘有用得多。

### 五、自托管、可审计、可验证

Axivow 以自托管优先：

- Docker Compose 一键拉起 Control Plane，Debian/Ubuntu 上部署脚本会自动检查并安装缺失依赖；
- 服务配置全部是严格校验的 YAML，**不从环境变量读取或覆盖配置**，不用 dotenv；
- 密钥不存 YAML，只通过权限受控的 Secret 文件引用；
- API / Worker 以 distroless nonroot 运行，生产环境可叠加加固编排（no-new-privileges、cap_drop ALL、日志轮转）；
- MIT 开源，代码和部署方式都可自行审阅。

### 六、适合谁

- 已经把 AI 编程助手、桌面智能助手和 MCP 工具推进团队，但说不清"全公司装了多少、装了什么版本"的组织；
- 需要给 AI 资产建台账、给 Skill / MCP 建立准入流程的安全团队；
- 希望数据留在自己 VPC 内闭环，不接受 SaaS 托管的团队。

### 结语

AI Agent 会越来越强，权限会越来越大。安全边界不该靠"祈祷它不乱来"，而应该像对待任何有权限的软件一样：**先看得见，再管得住，最后才是拦得下。**

Axivow 现在开源发布。

- 官网：**axivow.io**
- 源码：**github.com/UzJu/Axivow**

```bash
git clone https://github.com/UzJu/Axivow.git axivow
cd axivow
bash scripts/deploy-local.sh
```

欢迎 Star、提 Issue，也欢迎告诉我们你最想接入的下一个 Agent 产品。

---

## 发布建议（不属于正文）

### 封面与配图

- 封面图建议 2.35:1（900×383），用官网主视觉或控制台概览截图加标题文字；次条封面 1:1。
- 正文共 11 张图，已用相对路径嵌在文中对应位置（指向 `docs/product/screenshots/2026-12/`，均为 1600×1000 JPEG）；发布时按顺序上传到公众号编辑器即可。若嫌多，可删掉每节的第二张，保留 6–7 张。
- 图注已用斜体写在每张图下面，公众号里比正文小一号、灰色即可。

### 排版

- 全文约 3300 字，正常阅读时长 8–10 分钟；碎片化时段发布可删掉 AI Gateway 小节，压到 2800 字以内。
- 正文有一张数据表：公众号编辑器对 Markdown 表格支持有限，建议用编辑器自带的表格组件重建，或把这张表截成图片上传（需要的话我可以生成一张数据卡片图）；其余内容保持纯文本，保证手机端可读。

### 事实核对清单

发布前请确认以下口径与最新代码一致（当前取自仓库文档）：

- 支持产品列表：Claude Code、Codex、Cursor、Cline、Kilo Code、OpenClaw、Qoder、WorkBuddy、Hermes、DeepSeek Harness；桌面侧 Claude Desktop 的安装与 MCP 配置纳入资产发现；
- 敏感信息内置规则"三十余类"（产品指南写 33 类，正文用模糊表述以免版本变化后失真）；
- 沙箱支持 runc 与 Kata，出站默认拒绝、白名单放行；
- 许可证 MIT；官网 axivow.io；仓库 github.com/UzJu/Axivow；
- 一键部署命令以 README「快速开始」为准，发布前再跑一遍确认。

### 数据来源（事实核对用，不随文发布）

- Zapier《AI Agents Survey 2026》（Centiment 执行，2026 年 9 月 16–21 日，n=513）：zapier.com/blog/ai-agents-survey/
- SAP LeanIX《Agentic AI Survey 2026》（2026 年 3 月，n=228）：leanix.net/en/ty/agentic-ai-survey-2026
- NeuralTrust《State of AI Agent Security 2026》（2026 年 6 月 25 日，n=160+ CISO）：neuraltrust.ai/blog/the-state-of-ai-agent-security-2026
- Salt Security《2H 2026 State of Agentic AI and API Security》，经 Security Today 2026-09-24 报道
