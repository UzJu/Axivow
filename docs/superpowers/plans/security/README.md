# 安全能力详细开发计划

本目录将[总体方案](../../../design/security/2026-11-01-security-roadmap.md)拆成可单独评审、开发和验收的工作包。所有接口、字段与文件为拟议设计；复用现有实现时以实际代码为准。数据库迁移号在实施时分配，不预占当前最大序号。本文不表示功能已实现。

| 顺序 | 详细方案 | 依赖 |
|---|---|---|
| A | [运行时同步检测与拦截可靠性](01-runtime-enforcement.md) | 现有 Hook、策略、DLP |
| B | [模型配置、调用与额度底座](02-model-platform.md) | 现有 YAML、RBAC、Worker |
| C | [Skill 静态、语义检测与准入](03-skill-assessment.md) | 语义阶段依赖 B |
| D | [隔离 Runner 与模型 Broker](04-sandbox-runner.md) | Broker 依赖 B |
| E | [真实 Agent 加载和执行 Skill](05-skill-harness.md) | C、D |
| F | [会话语义、处置和运营闭环](06-runtime-analysis.md) | A、B |
| G | [运行时防护能力：分级检测、同步拦截与无感体验](07-runtime-protection.md) | A、B、F；含威胁目录、上下文模型与精度治理 |
| H | [运行时 AI 语义全链路检测开发方案](18-runtime-detection-development-plan.md) | A–G；AI 语义全链路为主，规则仅迁移期基线；含事实/图/finding/评测门禁 |
| I | [运行时防护完整交付方案（一次执行版）](19-runtime-protection-completion-plan.md) | 18；阻断/授权/审批/Kill Switch/审计账本/灰度评测；不重新引入规则检测 |

建议首个里程碑完成 A1–A3、B1–B3、C1–C3；第二个完成模型检测与 Runner；第三个完成真实 Skill 运行和处置闭环。不得用“接口返回成功”替代实际控制效果验收。

共同约束：Agent/Backend 通过 api 协议通信，不互相导入 internal；配置权威为 YAML，凭据通过 secret 文件引用；所有查询按组织作用域；事件/API 做增量兼容；真实端点测试在专用 VM；普通 Worker 不执行 Skill 代码。

## 复审结论与开工门槛

2026-11-01 复审：目前是待验证设计，不是已证明正确的实施规格。以下约束优先于各子文档中较粗略的描述：

1. **队列权威**：沿用架构选定的 River + PostgreSQL，先核对实际依赖与接入状态。River 管入队/重试/调度，detector_runs 只存领域阶段和幂等结果；不得同时实现第二套完整调度器。Runner 的执行租约独立于队列 job lease，普通 Worker 派发后退出，不长期占住任务等待容器。具体接入需先做事务入队与崩溃恢复原型。（2026-12-05 核对：当前 Backend 使用 PostgreSQL 租约队列 `FOR UPDATE SKIP LOCKED`，未引入 River；以代码和 `backend/README.md` 的当前状态段为准。）
2. **内容 hash 契约**：先冻结现有 content_hash/source_hash/归档 hash 的含义；不能假设 tar.gz 字节 hash 等于规范化文件集合 hash。任务分别携带 archive_sha256 与 manifest_digest，核验传输字节和逻辑内容，旧版本通过显式映射兼容，禁止重算后静默替换资产身份。
3. **当前扫描完整性缺陷**：archive.go 将原始路径清洗后使用，不能据此声称拒绝了穿越；还会只读每文件前 4MiB 而没有不完整标记。static.go 的 scanner 错误也须显式返回。C 的首个交付必须修复“静默漏扫却 completed”，先于增加规则或模型。
4. **远程判定时机**：F 的异步分析不能阻止当前动作。凡需求要求在敏感外发发生前拦截，必须在同步 Hook/受控工具代理/强制出口处有确定性门禁；只能异步分析的客户端明确不满足此要求。
5. **证据与隔离原型**：gVisor 不是完整行为采集系统，宿主 eBPF 也不必然看见其内部每个应用系统调用。E 中 file_access/process_started 等事件只能在验证采集通道后列为已覆盖；容器内采集是辅助证据，外部 mock sink 与出口记录负责关键效果证明。
6. **Broker 通道限制**：任务可访问模型 Broker 即存在向已批准模型发送内容的通道。评估环境只注入合成秘密；若用于生产真实数据，必须另行实现模型出口 DLP 与数据授权，不能沿用评估环境的安全结论。
7. **超时后的副作用**：拒绝、取消或终止不是回滚。命令可能已写入文件、调用 API；恢复仅恢复策略/执行资格。报告必须标出取消前已发生和无法确认的副作用。
8. **范围与估算**：六项计划的语言结构分析、多客户端认证、跨平台受控执行不能全部视为首版承诺。首版限定一个客户端版本、一个 Linux Runner profile、shell/Python 有限规则和三个可验证场景；总体工期必须在原型后重新估算。

开工前完成三个限时原型并出证据报告：P1 在目标客户端 VM 验证同步拒绝、Hook 缺失与超时行为；P2 在目标 Linux 节点验证 runsc、出口隔离、Broker 协议兼容和任务回收；P3 用一个正常 Skill 和一个 canary 外传 Skill 验证真实加载、触发及外部证据。任一个失败，修正能力范围和方案后再扩展开发，不能仅以接口单测通过进入全面实施。
