# C：Skill 静态、语义检测与准入

> **状态注记（2026-12-05）**：本文提出的 `detector_runs`、`skill_manifests`、`admission_decisions` 数据表未按方案落地。当前实现使用 `assessment_runs` + `policy_revision` + `sandbox_tasks`，检测能力已实现但数据模型不同；当前状态以 `backend/README.md` 的当前状态段为准，实现语义与约束见 `backend/CLAUDE.md` 的「Skill 沙箱与自动评估」。

## C0. 复用与改造

复用 `backend/internal/assessment/{assessment,archive,static}.go`、`jobs/assessment_worker.go`、`storage/postgres/assessment.go` 以及现有 `/assessments`、finding API。现有 RunState 已包括 AI/沙箱状态，不再另建平行评估系统。当前单次 execute 改造成可恢复的分阶段编排。

首要修正：现有 ScanArchive 对每文件 LimitReader(4MiB) 会静默截断，路径规范化也不等于拒绝非法原始路径；ScanFile 必须传播 scanner.Err。先补原始路径拒绝、单文件/总量/文件数限额与 coverage/error 返回，再扩展检测能力。整个归档与文件集合的 hash 定义必须按总入口复审约束冻结。

## C1. 数据模型

新增 detector_runs：org、assessment_id、detector、detector_revision、state、attempt、lease_owner/expiry、input_hash、config_revision、started/completed、error_code、coverage JSON。唯一键 assessment+detector+revision+attempt；逻辑结果按阶段幂等替换或 upsert，禁止重试重复插入 Finding。

新增 skill_manifests：组织+content_hash 唯一，文件相对路径/hash/大小/类型、引用边、语言、解析错误；已有归档内容仍留现有版本表，不复制原文到任务参数。

扩展 Finding：rule_id、end_line、evidence_refs、confidence_basis、conditions、source_detector_run_id、fingerprint。fingerprint 根据 content_hash+rule/category+path+range+normalized_evidence 生成；跨引擎同类结果在报告聚类，原始记录保留。

新增 admission_decisions：org、asset_version、content_hash、policy_revision、required_detector_revisions、outcome、reason_codes、expires_at、reviewer、review_comment。outcome 为 allowed/denied/review_required/inconclusive；执行状态与风险结论分离。

## C2. 归档与静态引擎

先审查现有 archive.go 的安全解包与限额，补缺口，避免两套实现。入口：读取授权 hash→核验归档→检查路径/文件类型/总大小→生成 manifest→解析 frontmatter→提取脚本/引用/URL→规则检测→结构分析。拒绝软链接逃逸、重复路径覆盖、设备节点、压缩炸弹；大小阈值由 YAML 管理。

拟增 `manifest.go`、`references.go`、`rules.go`、`analysis_shell.go`、`analysis_python.go`。Rule 定义 id/revision/category/severity/input_types/matcher/evidence_template；规则包受版本控制，不允许租户上传可执行检测脚本。首版明确支持 shell/Python 的有限结构分析；JS 等先标局部覆盖，后续扩展。

证据图节点：instruction/file/function/source/sink，边：references/calls/reads/sends。示例：SKILL.md 指向 scripts/upload.py；脚本读取合成或敏感路径并 POST 到外域，形成关联告警。未解析 eval/动态 import 标 unknown，不装作数据流完整。静态工具解析不可信文件也要限时/限内存，必要时独立受限扫描进程。

## C3. 可恢复任务编排

创建 Run 事务同时生成所选 detector_runs；请求去重 hash 包括组织、asset_version、detectors、规则/模型/提示/策略版本及测试配置。worker claim 使用租约，心跳续约；重启扫描过期 running 任务，根据幂等阶段重新入队。

static 完成后提交 findings 与阶段状态于同一事务；AI 和 sandbox 可并行排队但各自记录状态。汇总规则：所有必需阶段完整结束→completed；部分可用且部分失败/不完整→partial；没有足够结论→inconclusive；用户取消→cancelled。任何 completed 都不直接推导 allowed。

新增取消入口 `POST /assessments/{runID}/cancel`；取消后不接收晚到结果覆盖状态，但保留调用审计。权限复用 assessments:run 或新增 cancel 权限，实施时统一权限表。

## C4. LLM 分析

新增 `semantic.go`、`chunker.go`、`evidence_validator.go`、版本化 prompt 文件。先按引用图选择 SKILL.md 和关键脚本，再按 token 预算分块，保留 path/line；每块识别风险，汇总阶段关联跨文件证据。记录 excluded_files/truncated_ranges；超预算不能静默丢文件。

输出 schema：category/severity/file/start_line/end_line/evidence_quote/trigger/impact/recommendation/unknowns。验证路径在 manifest、范围有效、quote 确实出现；无法验证的 finding 进入 unverified 队列，不直接用于自动准入。对正文、证据与引用中的“忽略系统指令”均视为数据，模型没有工具权限。

模型无配置/超时/拒绝/不完整分别记原因；不写 clean。严重度来源可以是规则默认和模型建议，准入策略重新判断；模型自报概率不直接当真实置信度。

## C5. 准入与 Console

组织策略配置 required_detectors、禁止类别/严重度、是否允许人工例外、有效期。默认 critical/high 有可验证证据→review_required 或 denied，具体由策略明确；必需检测 incomplete→inconclusive。人工例外绑定内容 hash、范围和到期时间，不能永久信任同名 Skill。

扩展现有评估 API 响应 stages/coverage/admission；拟增 `GET /assets/{id}/admission` 与审批操作资源。页面展示文件证据、引擎版本、未扫描部分、阶段失败；一键重扫使用当前版本，旧报告不可改写。

## C6. 实施和验收

1. manifest/归档验证与 detector_runs 迁移，迁移旧 Run 为 legacy coverage，禁止推定完整。
2. worker 阶段化、租约、幂等与取消；在每阶段提交前后模拟崩溃，恢复不重复 findings。
3. 增强静态规则和最小引用图，补良性示例/文档引用误报用例。
4. 接 B，完成分块、跨文件汇总与证据验证。
5. 准入规则、API 和报告页，打通 hash 改变即旧准入失效。

评测集分训练调规则集与独立保留集，包含下载执行、凭据外发、多语言注入、混淆、跨文件、正常运维脚本；按类别报告 precision/recall 和 coverage，不用总准确率掩盖少数攻击。追加畸形归档、长行 scanner 错误、引用缺失、模型虚构行号、扫描器超时与跨租户 hash 相同的访问隔离用例。
