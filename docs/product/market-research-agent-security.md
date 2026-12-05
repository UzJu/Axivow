# AI Agent 安全产品调研与 Axivow 差距分析

调研日期：2026-10-31
用途：为 Axivow 产品规划补足企业级 Agent 安全能力。下列内容是厂商公开产品/技术文档中的能力描述，属于厂商自述，不代表本次进行了产品实测或效果验证。

> 现状注记（2026-12-05）：审批中心（`ApprovalRequest`）与工具/数据授权（ToolGrant）已从产品移除。本文涉及 Axivow 自身“Require Approval/审批流程/例外审批”的差距分析与建议仅作 2026-10-31 调研记录，不再作为当前实现方向；竞品描述仍属外部产品事实。

## 1. 调研范围

重点查看了 Microsoft Defender for Endpoint AI Agent Runtime Protection、BeyondTrust AI Agent Security、Google Cloud Agent Gateway，以及 Amazon Bedrock AgentCore 的官方文档。它们覆盖端点发现/拦截、Agent Gateway/身份注册，以及沙箱、会话和评测等不同方向。

## 2. 竞品能力观察

| 产品 | 官方资料呈现的重点 | 对 Axivow 的启发 |
| --- | --- | --- |
| Microsoft Defender for Endpoint | 同时采用 Agent 原生事件检查和网络流量检查；按支持矩阵对 Agent 做审计/阻断；与本机 Agent/MCP 发现衔接。网络检查有证书固定、HTTP/3 等覆盖限制。 | 只依赖 Hooks 会产生覆盖缺口；需把 Agent 原生适配和端点/网络观察分层建模，并维护按 OS/Agent/版本的能力矩阵。 |
| BeyondTrust AI Agent Security | 端点发现 Agent、Skill、MCP 和 LLM Endpoint；展示 AI Session、文件、命令、MCP、网络出口和策略发现；策略有 Audit、Require Approval、Block 等状态，并支持发布前回放历史活动。官方部署资料提到 HTTPS 检查需端点信任根证书。 | 企业安全团队需要的不只是事件 JSON：还需要进程/网络上下文、按 Session 调查、策略有效性验证、审批/例外流程和端点部署状态。 |
| Google Cloud Agent Gateway | Agent Identity、Agent Registry、IAM least-privilege policies、网关流量执行点和 OpenTelemetry 可观测性共同构成治理体系；注册表涵盖 Agent、工具、MCP 和 Endpoint。 | 资产清单应升级为“观察到的资产 + 批准的注册表 + 身份/权限关系”，并将批准状态用于运行时访问决策。 |
| Amazon Bedrock AgentCore | 文档包含按 Session 隔离的 microVM、身份/策略会话传播，以及 Session → Trace → Span 的可观测层次和 Agent Evaluations。 | 沙箱隔离强度、多跳 Session 关联和结构化 Trace 是独立设计问题，不能仅靠 JSONL 事件列表解决。 |
| Beam（Coding Agent 安全产品） | 产品页主打 local-first 记录、MCP/Skill 扫描、Session evaluation、审计和 on-prem 部署。 | 本地数据控制、代码 Agent Session 评测和自托管对开发者安全产品有明确价值；其公开功能为厂商自述。 |

## 3. 对照当前 Axivow 规划

### 已覆盖得比较完整

- 端点 Agent 发现 Agent、Skill、MCP、Plugin、Prompt 和模型端点。
- Skill 完整内容上传，AI 语义分析与隔离 Agent Harness 沙箱评测。
- Claude Code Hook 生命周期采集、观察/拦截、平台下发策略。
- 多 Session 的实体建模、事件关联、时间线和关联可信度。
- Agent/Gateway 双接入、自托管 Docker、企业安全团队为主要用户。
- 模型端点配置声明与实际网络观测区分，以及 Hook 数据可见性边界。

### 需要增加或强化的能力

| 优先级 | 能力缺口 | 建议方向 |
| --- | --- | --- |
| P0 | **Hook 之外的强制控制与覆盖矩阵** | 规划端点进程识别、文件访问、进程执行和网络出口观察/控制的能力层；逐 OS 列出是否需系统扩展/管理员授权、是否支持审计/阻断。Hook 控制点作为高语义上下文来源，系统层控制作为兜底，不声称单一方式覆盖全部。 |
| P0 | **模型请求发送前 DLP 的接入边界** | Agent Hook 能对暴露字段做检查，但无法保证看到完整拼装上下文。完整请求检查、脱敏和阻断属于后续 Gateway；首阶段端点层对受支持 Hook/Mods 可见字段尽力检测并标注覆盖，不声称取得完整模型请求。 |
| P0 | **Agent 身份与人类身份分离** | 将设备用户、Agent 进程/实例和会话分开标识；关联签名/路径/进程树和 Agent 产品版本。逐步接入企业 IdP/凭证库，让高风险 Agent 可以使用受限身份或短期凭证，而非天然继承用户全部权限。 |
| P0 | **策略审批与发布验证（历史建议；审批中心已从产品移除）** | 策略支持 Draft、Audit/Observe、Require Approval、Block、Exception/TTL；Block 只能由平台授权角色发布，用户只能按配置申请例外。发布前可在历史事件上 dry-run/replay，显示将命中、近似命中和证据不足事件；发布后跟踪命中与实际阻断结果。 |
| P0 | **Session 调查的 Trace 结构** | 采用 Session → Trace/Turn → Span/Event 的父子结构，串联 Prompt、模型端点、MCP/工具调用、进程/文件/网络、风险、策略决策和结果；支持并发、恢复、子 Agent、多跳 Gateway、乱序及去重。 |
| P1 | **批准资产注册表与 AI BOM** | 除“发现了什么”外，记录资产 Owner、审批状态、来源/签名、版本/哈希、风险、用途、访问权限和生命周期；Agent、Skill、MCP 工具、模型端点和凭证身份构成关系图。对未批准端点或组件可告警/限制。 |
| P1 | **安全响应与 Kill Switch** | 告警不仅能工单处置，还应提供撤销策略、禁用/隔离某 Agent 或 Skill、阻断模型端点/目的主机、停止相关进程/Session、隔离端点等动作，并保留人工确认和恢复记录。实际可执行动作按 OS/接入方式声明。 |
| P1 | **企业平台运维和信任链** | 补充 SSO/OIDC、细粒度 RBAC、审计、内容/会话保留、备份恢复、离线更新、签名安装包和策略完整性校验；提供 Windows/macOS/Linux 支持与权限/兼容矩阵。 |
| P2 | **超出端点的企业 AI 覆盖** | 规划浏览器/SaaS 与托管云 Agent 的资产/活动接入；这是后续扩展，不影响先交付 Claude Code 端点闭环。 |

## 4. 建议的 Axivow 产品补充

### 4.1 把“资产台账”升级成治理注册表

每个资产同时记录 `Observed`（实际发现）和 `Approved`（组织批准）状态。将 Owner、审批人、来源、版本、完整 Skill 哈希/内容、使用端点、Agent 身份、MCP 工具权限、模型端点和最后活动串成可查询关系。未批准资产可进入审查队列；是否默认拒绝由组织策略明确配置。

### 4.2 增加策略生命周期和发布前回放

安全管理员创建策略草稿，在历史 Session/Event 上进行模拟，检查准确命中、近似命中和证据不足的样本，再选择 Observe、Require Approval 或 Block 并发布到设备组/标签/Agent 范围。平台显示部署确认、命中计数、例外有效期及阻断效果；回滚只影响后续事件，不能删除历史审计。

### 4.3 把多 Session 监控做成安全运营视图

Session 列表展示用户、设备、Agent、项目/仓库、开始时间、时长、事件数、命令数、MCP 数、网络目的地数、风险发现和阻断数。详情页提供摘要、事件时间线、模型/网络出口、MCP、文件读写/变更、命令/进程、策略发现；支持回到原始事件。Session 包含多轮/Trace，每个 Trace 再包含工具和模型调用 Span。正文/Transcript 的采集与保留需受权限和租户策略控制。

### 4.4 将 DLP 与网络出口治理关联

将敏感数据策略与发送目的地、Agent Identity、Session、应用和模型端点一起评估。决策动作可包括允许、记录、脱敏、要求管理员审批和阻断。HTTPS 解密检查会带来根证书信任、证书固定、HTTP/3、隐私和用户信任问题；Axivow 需要按接入路径说明可见性、部署要求和不支持场景，不能把目的主机观测说成请求正文检查。

### 4.5 沙箱从“运行容器”提升为隔离服务

沙箱必须与平台控制面隔离。Axivow 已选定专用 Linux runner 上的 Docker Engine + gVisor `runsc` 作为评测基线；高风险 Skill 评测使用一次性容器、默认无网络、合成数据、最低权限、严格资源限制和完整清理。API/Worker 不共享 Runner 主机或 Docker Socket。该基线仍需按 Linux 发行版和内核验证 workload 兼容性与逃逸防护；若威胁模型或验收不足，再评估 microVM。报告记录 Agent/Harness/模型/Skill 哈希、工具模拟边界和运行证据；部署约束见[自托管容器部署架构](../architecture/deployment.md)。

## 5. 建议调整产品顺序

**路线决策（已确认，优先于本节早期建议）：Gateway 不属于首阶段，作为后续独立阶段实现。**以下 Gateway MVP 建议保留为后续阶段的调研输入，不提前到首阶段或作为端点 DLP 的依赖：

1. Claude Code Agent 接入先覆盖可观察事件、端点身份、Session 关联、模型地址发现和 Hook 可见字段脱敏。
2. Gateway MVP 为指定应用提供请求转发、完整请求体敏感数据检查/脱敏、未批准模型端点路由治理和审计。
3. 两种接入模式共享身份、策略、模型端点资产、DLP 规则和 Session/Trace 关联；通过能力矩阵呈现覆盖差异。
4. 完成策略回放、管理员审批/例外和端点响应动作后，再扩展更多 Agent、OS 和云端运行时。

## 6. 官方/厂商资料

- Microsoft Learn: [AI agent runtime protection with Microsoft Defender for Endpoint](https://learn.microsoft.com/en-us/defender-endpoint/ai-agent-runtime-protection-overview)；[设置指南](https://learn.microsoft.com/en-us/defender-endpoint/configure-ai-agent-runtime-protection)
- BeyondTrust 官方文档: [AI Agent Security](https://docs.beyondtrust.com/bt-docs/docs/ai-agent-security)、[端点资产发现流程](https://docs.beyondtrust.com/bt-docs/docs/deploy-the-agent-and-build-your-inventory)、[Policies](https://docs.beyondtrust.com/bt-docs/docs/policies)、[AI Sessions](https://docs.beyondtrust.com/bt-docs/docs/ai-sessions)、[Session details](https://docs.beyondtrust.com/bt-docs/docs/ai-session-details)、[Agent Skill details](https://docs.beyondtrust.com/bt-docs/docs/agent-skills-details)
- Google Cloud: [Agent Gateway overview](https://docs.cloud.google.com/gemini-enterprise-agent-platform/govern/gateways/agent-gateway-overview)
- Amazon Web Services: [AgentCore Runtime security best practices](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-security-best-practices.html)、[Policy session and identity propagation](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/policy-session-based-temporal.html)、[Agent observability](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/observability-telemetry.html)、[AgentCore overview](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/)
- Beam: [AI Agent Security Platform](https://www.agentbeam.com/platform)
