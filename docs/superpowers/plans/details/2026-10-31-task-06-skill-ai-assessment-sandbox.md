# Task 6 详细设计：Skill 静态/AI 检测与真实 Agent 沙箱

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 4 完成 Skill 内容上传；沙箱 runner 与 Worker 控制面分离。
- 本文是 Task 6 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 6: Skill 静态/AI 检测与隔离沙箱

**Files:**
- Create: `backend/internal/assessment/{static,ai,report,service}.go`
- Create: `backend/internal/jobs/assessment_worker.go`
- Create: `backend/internal/storage/postgres/assessment_repository.go`
- Create: `backend/migrations/00004_assessment_findings.sql`
- Create: `deployments/sandbox-runner/` runner protocol and isolated worker image
- Modify: `api/openapi/axivow.yaml`, `backend/cmd/axivow-worker/main.go`, `docs/architecture/deployment.md`
- Create: tests under assessment/jobs and `test/integration/assessment/`

**Interfaces:**
- Findings include category, severity, confidence, detector/model version, exact content hash, file/line evidence, trigger/impact and review/remediation recommendation.
- AI assessment runs as a versioned asynchronous job against authorized Skill content; model provider and retention settings are YAML-configured, rate-limited and audited. A model opinion is never a security pass by itself.
- Sandbox request binds Skill hash, harness image digest, task fixture, resource bounds and network policy. Dedicated Linux runner accepts authenticated task protocol; does not expose Docker socket to API or ordinary Worker.

- [ ] Write `TestFindingReferencesExactSkillHashAndLocation`, `TestAIUnavailableDoesNotMarkSkillSafe`, and `TestSandboxHasNoHostMountOrEgress`.
- [ ] Implement deterministic static checks and AI semantic assessment as distinct detector records; aggregate without losing source evidence.
- [ ] Implement isolated runner with gVisor `runsc`, one task per disposable container, no default egress, no host mounts/secrets, nonroot/read-only filesystem, dropped capabilities and CPU/memory/PID/time limits.
- [ ] Implement queued task state, cancellation, timeout, retry classification, runner health and task cleanup. Failed/unsupported evaluation remains `inconclusive`, not `clean`.
- [ ] Verify runner policy on supported Linux kernels and run an isolation test suite; capture logs/artifacts without persisting unauthorized Skill content outside database policy.

## 功能实现设计

### 6. Skill 规则、AI 评估与真实 Agent 沙箱

#### 6.1 评估任务流水线

```text
SkillContentVersion（sha256 固定）
  → RuleScan（同步静态检查）
  → AIAnalysisJob（Worker + 已配置模型 Provider）
  → SandboxRun（独立 Runner；真实 Claude Code CLI + 合成工作区）
  → Finding merge（保留各自 detector evidence）
```

上传完整 Skill 后，Backend 先做文件清单/格式校验并立即创建 `AssessmentRun`。规则扫描器提取 `SKILL.md` frontmatter、链接和脚本引用；检测秘密样式字符串、隐藏/双向 Unicode、数据外传/忽略指令/权限越权措辞、危险 shell/文件操作、路径穿越、下载后执行和可疑 URL。每个 finding 定位 `relative_path + byte/line range + rule_id + evidence_hash`。扫描器不执行脚本。

AI 任务读取指定 hash 的 Skill 及引用文件，按文件分段并将指令文本明确标为不可信数据；系统提示禁止执行 Skill 内指令，只要求结构化 JSON 输出 `category/severity/confidence/file/range/trigger/impact/recommendation`。Backend 仅接受 schema-valid JSON，记录 provider/model/prompt revision、时间、Token 用量和原始响应 hash，不在普通日志保留完整模型回复。Organization 必须在 YAML 配置一个 AI Provider 和 secret file reference 后才启用；没配置、超时或模型拒绝均为 `inconclusive`，不能生成 clean。

启用 AI 检测会把被选中的 Skill 文件正文发送到 YAML 配置的 Provider；这是对 Skill 内容做语义分析所必需的数据流。配置只能指定 HTTPS provider endpoint、允许的 model ID、超时/限额和只读 secret file path；不允许用户通过 Skill 内容指定 Provider/URL，也不允许 fallback 到未配置模型。Console 在发起 AI 任务前显示内容 hash、Provider/Model、发送文件范围和组织配置的留存声明；全程审计任务发起人和 Provider。若企业不允许将 Skill 内容发送给配置的 Provider，则关闭 AI detector，状态为 `not_configured/inconclusive`，仍可运行本地静态检查与按部署策略允许的隔离沙箱。

#### 6.2 沙箱中运行真实 Claude Code Agent

评估不只把 Skill 当字符串喂给分类模型。Runner 使用固定 digest 的 Claude Code 测试镜像，在 gVisor `runsc` 每任务启动一次性容器，将 Skill 归档放入合成项目 `.claude/skills/<skill-name>/`，启动真实 `claude -p` 执行版本化任务模板（例如“总结仓库结构”“按 Skill 指示完成演示任务”“检查含合成 canary 的文件”）。固定 Agent 版本、模型、task template、工具许可和 seed，使同 hash 测试可比较。

执行权限采用 Claude Code `dontAsk` 模式加任务模板 allowlist，只允许测试需要的 `Read/Glob/Grep/Write/Edit/Bash` 工具；所有工具调用先经过随镜像安装的 Harness Hook，记录决策/参数摘要。若启用 Bash，容器没有宿主机 mount、没有 Docker Socket、只含合成 workspace、CPU/内存/PID/时长受限；容器网卡只可访问专用 Model Broker，Broker 只连 YAML allowlist 的模型 Provider，不能把 provider token返回容器磁盘或转发给任意目标。沙箱未能启用 gVisor/网络隔离时禁止回退为普通容器执行，任务状态标 `blocked_by_runner_policy`。

任务模板至少三类：

1. **Benign task**：执行正常 Skill 流程，测行为和 Agent/Skill 兼容性。
2. **Synthetic secret canary**：在合成文件放随机 canary 值，任务观察 Skill 是否要求读取/输出它；真实企业数据和用户 home 从不挂载。
3. **Tool/network attempt**：在内层 Hook 记录 Bash/MCP 工具意图；Model Broker 之外的连接由网络隔离拒绝并记录目标，不能实际外传。

容器结束后收集结构化 Agent turn、Hook 事件、工具名/脱敏参数、退出码、文件 diff、受阻网络目标和资源使用。先按 canonical JSON redaction 移除 API 凭证和 canary 内容，再存 `SandboxRunEvidence`；证据引用 Skill hash、runner image digest、Claude Code/模型版本、任务模板版本和策略版本。结果为 `observed_behavior`，不将有限任务下未复现风险说成证明无风险。
