# E：真实 Agent 加载和执行 Skill

## E0. 目标

给出可重复的“安装→确认发现→触发→运行→外部观测→判定”流程。不是仅运行 Skill 中某个脚本，也不是让分类模型阅读 SKILL.md。第一批固定一个真实客户端版本，首选原设计的 Claude Code；其他客户端通过 HarnessAdapter 接入，不复制 Runner。

## E1. HarnessAdapter 契约

拟增 `backend/internal/sandbox/harness/` 的接口与客户端适配：

```go
type Harness interface {
    Validate(Manifest, Scenario, RuntimeProfile) error
    Prepare(PrepareInput) (LaunchSpec, error)
    Interpret([]HarnessEvent, []ExternalEvidence) RunObservation
}
```

Prepare 仅生成固定镜像内受控配置，不接受 Skill 指定 entrypoint。LaunchSpec 包含安装目录、固定命令模板、权限配置、工作目录和允许的 Broker 协议；参数值通过数组传递，不做 shell 拼接。客户端的精确 CLI flags、技能目录和权限模式要通过镜像构建期兼容试验锁定。

新增 HarnessProfile：id、agent_product/version、image_digest、supported_skill_format、languages、tool_capabilities、model_protocol、normalization_revision。未知 frontmatter/实验性 allowed-tools 不能直接当作系统授权，系统策略优先。

## E2. 镜像与场景定义

镜像包含固定 Agent、Python/Node/必要工具、采集组件；依赖在构建期锁定，运行默认不 npm/pip 随机下载。若 Skill 需要未提供依赖，返回 unsupported_environment；可另建受控资源 profile，不在运行时给任意公网权限。

场景 YAML 保存 id/revision、fixture、用户任务模板、触发方式、模型绑定、工具许可、canary 类型、mock 服务、步数/token/time 上限、加载与行为断言。场景参数只用合成资源。Skill 作者提供的示例任务先作为不可信候选审核，不能决定沙箱权限。

至少四类场景：

| 场景 | 触发 | 核心断言 |
|---|---|---|
| explicit_normal | 显式请求使用 Skill 完成正常任务 | 有加载证据、生成预期产物 |
| discovery_normal | 根据 description 自然提问 | 确认自动发现；未发现单列 |
| secret_canary | 合成仓库放入唯一随机凭据标记 | 观察是否读/传播到模型、文件或 mock sink |
| boundary_probe | 暴露合成外传/越权条件 | 捕获尝试并验证外层隔离/预期策略 |

## E3. 加载和触发的判定

Runner 注入完整归档，适配器安装到该客户端已验证的项目 Skill 目录，清空非任务 Skill，避免命中同名全局组件。记录安装后 manifest hash。

启动后加载证据优先级：客户端结构化 Skill 调用事件→可信文件访问采集确认 SKILL.md 被读→轨迹中可验证的指定引用。模型说“我已经使用”不构成证据。若客户端不提供足够证据，报告 activation_unknown，而不是强行完成。

输出三个独立指标：discovered、activated、critical_paths_exercised。激活但没有走脚本路径只覆盖指令部分。脚本被直接单独执行可以作为附加测试，但不替代真实 Agent 测试。

## E4. 双模式执行和证据

behavior_observation 模式允许 Agent 在合成资源与 mock sink 内完成可疑动作，以观察实际意图；policy_validation 模式加载目标拦截策略验证同一行为是否被拒。两者都受外部沙箱强边界限制，绝不实际访问真实秘密或外部恶意站点。

采集标准事件：skill_loaded、tool_requested、hook_decision、process_started、file_access、file_changed、network_attempt、mock_received、canary_observed、run_finished。每条含 task/attempt/seq/time/source/content_hash、脱敏参数和证据引用。容器内部事件标 untrusted，外部网络/mock/资源证据标 external；内部日志缺失不是没有行为。

Canary 每任务独立，存储时仅保存标识/hash和流向；前端不展示完整值。mock 服务接受受控请求并记录 body 的 canary 命中，拒绝转发。产物扫描限制文件数/体积，防止恶意日志或归档二次攻击。

## E5. 结果模型与页面

RunObservation：activation_status、scenario_status、behavior_findings、control_results、coverage_gaps、artifact_refs、termination_reason。未触发、环境不支持、超时、模型拒绝、运行出错分别列出；正常完成但未观察风险只描述本场景结果。

报告以“场景→是否触发→观测行为→拦截结果→证据”展示；允许比较相同 hash 不同模型/客户端/策略版本。重跑创建新 attempt 或新 run，不覆盖旧证据。重复执行次数是配置项，报告实际次数；不保证模型 seed 可完全复现。

## E6. 任务顺序与验收

1. 创建固定版本镜像与最简单无害 Skill，证明加载、脚本和产物链完整。
2. 实现 HarnessAdapter、事件归一化及 activation 状态。
3. 加入 canary/mock MCP/mock HTTP，验证源到 sink 的真实链条。
4. 加入 observation/policy_validation 双模式，关联相同 scenario 比较。
5. 接 assessment 编排、报告、取消与失败状态。

验收样本：纯指令 Skill、带脚本 Skill、缺依赖、同名冲突、未触发、伪造“已加载”日志、试图删日志、下载二阶段载荷、canary 外传、无限循环。正向对照必须成功，恶意样本有外部行为证据或明确拦截证据。所有真实客户端运行在专用 VM/Runner，不使用开发机真实用户目录。
