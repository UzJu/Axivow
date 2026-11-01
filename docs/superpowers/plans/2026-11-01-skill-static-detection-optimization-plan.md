# Skill 静态检测优化实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把当前“逐行正则 + 3 组词表”的 Skill 静态检测升级为分层检测流水线：先做编码/混淆归一化，再做结构化（Shell AST、跨文件引用图、描述-行为一致性）分析，配合扩展的密钥规则与有证据的 finding 模型，降低漏报和误报，并为后续 AI 复核和沙箱验证提供稳定输入。

**现状基线（2026-11-01）：**
- `backend/internal/assessment/static.go`：5 条逐行正则 + 3 组词表 + 文件级隐藏字符统计；finding 只有 `file/line/evidence_hash`。
- `backend/internal/assessment/semantic.go`：AI 语义分块评审，引文强校验；单条坏引文会让整段 inconclusive。
- 已知缺口：跨行/跨文件不可见、全角/同形字/拆行可绕过、隐藏字符无行号、密钥前缀覆盖有限、文档示例误报、无动态验证。

**Architecture:** 检测流水线改为：

```text
归档校验
  → 文件分类（语言/编码/二进制）
  → 归一化视图（原文 / NFKC / confusables 骨架 / 去不可见字符 / base64 解码）
  → 规则引擎（YAML 规则：正则、行上下文）
  → 结构化分析（Shell AST、tree-sitter AST、Secrets、引用图、描述-行为一致性）
  → 关联与评分（correlation findings、severity/confidence）
  → AI 语义复核（可选，保留引文校验）
  → 证据落库（quote + 行列 + 规则 ID + 视图）
```

**Tech Stack:** Go 1.26.10、`golang.org/x/text/unicode/norm`（已在依赖图，转直接依赖）、`mvdan.cc/sh/v3/syntax`（Shell AST，BSD-3）、`github.com/tree-sitter/go-tree-sitter` 及 Python/JavaScript/TypeScript grammar（MIT，cgo）、`go.yaml.in/yaml/v3`（已有）、现有 PostgreSQL/pgx、Ant Design 前端。tree-sitter 在 Backend 进程内解析（不执行 Skill 内容）；YARA/Semgrep 仍作为可选的 P2 外部分析器，需单独依赖与许可评审。

**Spec references:** [首阶段功能实现细节](../../architecture/phase-1-implementation-details.md)、[静态扫描与检测模型配置](../../../backend/CLAUDE.md)、[交互与数据契约](../../design/interaction-and-data-contracts.md)。

## Global Constraints

- 静态检测**永不执行** Skill 内容；AST/正则只解析文本。
- 每条 finding 必须有可复核的证据：文件、行、列（可用时）、规则 ID、证据哈希；无法定位的结论不得落库。
- 不得把密钥原文写入 findings、日志或事件；`secret.*` 的 quote 必须脱敏后存储。
- 二进制/非 UTF-8/超限文件必须显式标记覆盖缺口，不得静默当成“无风险”。
- 新增依赖必须说明用途、许可证、跨平台支持；核心检测保持纯 Go、可交叉编译。
- 检测结论、AI 结论、策略决定分开表达；静态命中不等于恶意。
- 规则必须可测试、可版本化；新增规则附带正/负样本。
- 遵守 [开发流程](../../architecture/development-workflow.md)：先声明文件所有权，单写者，接口先行。

## Review Focus

1. 归一化后误报：多语言/正常外文 Skill 被 confusable 规则误伤；用 allowlist、上下文严重度控制。
2. 证据可核验：归一化视图的匹配位置映射回原文行/列；映射不确定时标 `approximate`，不得伪造精确列。
3. 跨文件路径安全：引用图只在归档内解析，拒绝 `..`、绝对路径和符号链接条目。
4. 密钥泄露：finding 存储前对 secret 值做掩码；UI 只通过受控内容预览展示原文。
5. 性能：20 MiB 归档静态阶段 p95 目标 < 5s；单文件规则数有上限，禁止回溯灾难。
6. 规则维护：每条规则有 ID、类别、严重度、confidence、修复建议、正负样本；关闭规则需审计。
7. AI 阶段不能被单条坏引文整体拖垮；只丢弃该条并记录 rejected_count。
8. tree-sitter 解析失败、语言不支持或超时：必须标记 AST 覆盖缺口，不得当成“无风险”；grammar 版本必须固定。

## Task 1：证据模型与规则框架（P0）

**Files:**
- `backend/migrations/00025_finding_evidence.sql`（新增）
- `backend/internal/assessment/assessment.go`（Finding 字段）
- `backend/internal/assessment/rules/rules.go`、`rules/*.yaml`、`rules/rules_test.go`（新增）
- `backend/internal/storage/postgres/assessment.go`、`assessment_completion.go`（写入）
- `api/openapi/axivow.yaml`、`frontend/src/services/ant-design-pro/api.ts`
- `frontend/src/pages/skills/detail/findings-panel.tsx`（展示规则 ID/列高亮）

**Steps:**
- [ ] 给 `findings` 增加 `rule_id text NOT NULL DEFAULT ''`、`quote text NOT NULL DEFAULT ''`、`column_start int`、`column_end int`、`evidence_redacted boolean NOT NULL DEFAULT false`。
- [ ] Finding 结构、INSERT/SELECT、OpenAPI、前端类型同步；旧数据默认空。
- [ ] 新建 YAML 规则包（`go:embed`），加载时拒绝未知字段、重复 ID、非法严重度和空样本。
- [ ] 规则字段：`id/category/severity/confidence/languages/context/match/message/tests`；`match` 支持 `regex`（含 multiline）、`line_contains`、`pipeline`、`ast`（后续任务）。
- [ ] 把现有 5 条正则和 3 组词表迁移成规则（保留 `static.go` 作为兼容入口，委托规则引擎）。
- [ ] UI：风险抽屉显示规则 ID、检测器版本；代码高亮优先用列范围，缺失时退回整行。
- [ ] 测试：规则加载、非法规则拒绝、旧 finding 兼容、API 字段、前端构建。

**Verify:** `go test ./backend/internal/assessment/...`、OpenAPI 校验、`npx tsc --noEmit`、`npx biome lint`、`npm run build`。

## Task 2：归一化与 Unicode 对抗（P0）

**Files:**
- `backend/internal/assessment/normalize/normalize.go`、`normalize_test.go`（新增）
- `backend/internal/assessment/static.go`（接入视图）
- `frontend/src/pages/skills/detail/style.less`（如展示视图切换）

**Steps:**
- [ ] 逐行生成视图：`raw`、`nfkc`、`skeleton`（UTS #39 confusables）、`delineated`（去 Cf/零宽/BOM/双向控制/Tag 区）、`decoded`（base64/hex 深度 1，可选）。
- [ ] 维护每行的列映射；规则在视图上匹配后映射回原文行/列，无法精确时标记近似。
- [ ] 不可见字符检测升级：记录行号、列号、码点名称；双向/Tag 区为 high，零宽 Cf 为 medium（大量或混排时提升）。
- [ ] 敏感关键词的 confusable 匹配（ignore/password/token/execute 等），只对混合脚本中的关键词做骨架比对，避免整篇外文误报。
- [ ] 拆行/全角/插入标点样本加入测试。
- [ ] 更新 `hidden_unicode` 的 line/column，UI 能定位。

**Verify:** 单元测试覆盖同形字、全角、零宽、Tag 区、拆行；性能基准 20 MiB 文本。

## Task 3：密钥扫描升级（P0）

**Files:**
- `backend/internal/assessment/secrets/secrets.go`、`secrets_test.go`（新增）
- `backend/internal/assessment/rules/secrets.yaml`（新增）
- `backend/internal/assessment/assessment.go`（脱敏标记）

**Steps:**
- [ ] 规则包扩展：AWS（AKIA/ASIA + secret key）、Slack、Stripe、GitHub、GCP、Azure、Twilio、SendGrid 等。
- [ ] 熵 + 邻近关键词：base64 ≥4.5 bits/char、hex ≥3.0，要求 ±20 字符内出现 key/token/secret/password，限制长度与字符集。
- [ ] 对疑似编码串做 base64/hex 解码后再匹配（深度 1）。
- [ ] allowlist：`${VAR}`、`example/test/placeholder`、连续数字、UUID/git SHA、文档示例；支持文件/行抑制和基线。
- [ ] secret finding 的 quote 掩码后存储，保留行列；UI 通过受控预览展示原文。
- [ ] 正负样本语料，统计 precision/recall 与误报率。

**Verify:** 密钥语料单测；`secret.*` 不出现在日志/DB 明文；性能无明显回退。

## Task 4：Shell AST 管线分析（P1）

**Files:**
- `backend/internal/assessment/shellflow/shellflow.go`、`shellflow_test.go`（新增）
- `go.mod`、`go.sum`（`mvdan.cc/sh/v3`）
- `backend/internal/assessment/static.go`、`static_test.go`（接入与跨规则去重）

> 规则以 Go 代码实现（`shellflow` 内规则 ID），未新增 `rules/shell.yaml`：现有 YAML 规则引擎是逐行正则，无法表达跨行管线语义。

**Steps:**
- [x] 引入 `mvdan.cc/sh/v3/syntax`，解析 `.sh/.bash`、shebang 脚本，以及 Markdown 中明确标注为 bash/sh 的代码块（作为证据位置，不执行）。
- [x] 检测：下载→解释器管道（curl/wget → sh/bash/zsh）、`$(...)`/反引号结果进 `eval`/`sh -c`、`base64 -d` 进 shell、`bash -c`、反斜杠续行、子 shell。
- [x] 破坏性命令（`rm -rf /`、`chmod 777 /`）保留并升级为 AST 语义判断。
- [x] 产出带起止行的 finding；置信度按“直接管道 / 间接变量 / 仅文本引用”分级。
- [x] 负样本：正常安装脚本、文档示例、只读命令。

**Verify:** 跨行、多行续行、命令替换样本；无执行；p95 预算。

## Task 5：tree-sitter AST 分析（进程内，P1）

**决策：** 使用官方 Go 绑定 `github.com/tree-sitter/go-tree-sitter`（cgo）在 Backend 进程内解析，不引入外部 Node 服务。代价是构建需要 C 工具链（Docker builder 安装 gcc；本机 macOS 需 Xcode CLI tools），且不能 `CGO_ENABLED=0` 构建。如果后续必须保持纯 Go 构建，再切换到 `wasitter`（WASM + wazero）实现，保持同一分析接口和规则格式。

**Files:**
- `backend/internal/assessment/astscan/astscan.go`、`astscan_test.go`（新增：解析器池、语言识别、查询执行）
- `backend/internal/assessment/astscan/rules/*.scm`（新增：Python/JS/TS 查询）
- `backend/internal/assessment/astscan/testdata/`（正负样本）
- `go.mod`、`go.sum`（tree-sitter 核心与 grammar 绑定）
- `backend/internal/jobs/assessment_execution.go`
- `deployments/docker/`（构建镜像安装 C 工具链；运行镜像不包含编译器）

**Steps:**
- [x] 引入 `go-tree-sitter` 与固定版本的 `tree-sitter-python`、`tree-sitter-javascript`、`tree-sitter-typescript` grammar；记录版本与校验和。
- [x] 按扩展名/shebang 识别语言；只解析 P1 支持的三种语言，其余标记 `ast_unsupported` 覆盖缺口。
- [x] 解析器池：限制并发、复用 Parser、每次解析后显式关闭 Tree/QueryCursor；用 `ParseCtx` 支持超时取消；单文件大小沿用归档上限。
- [x] 查询规则：source（`input/env/argv/network/read`）→ sink（`exec/eval/subprocess/os.system/child_process/fetch/requests`），支持同文件内简单变量传播；跨文件交给 Task 6 的引用图。
- [x] 产出 finding：规则 ID、文件、行、列、起止节点、language、grammar 版本；只输出“可疑 + 位置 + 证据”，不修改内容。
- [x] 故障语义：解析错误、语法不支持、超时、panic 捕获后记录覆盖缺口 `ast_incomplete/ast_unsupported`，不得当作通过。
- [x] 测试：Python `subprocess(shell=True)`/`os.system`、JS `child_process.exec`/`eval`、TS 类型擦除前后的样本；正常脚本不误报；超时与语法错误用例。
- [ ] 构建验证：Docker 构建镜像可编译 cgo；本机 `make build-backend` 在安装 clang 后通过；运行镜像不携带 C 编译器。

**Verify:** `go test ./backend/internal/assessment/astscan/...`；`go build -o bin/axivow-backend ./backend/cmd/axivow-backend`（CGO 开启）；Docker 构建；样本命中与正常样本回归。

## Task 6：跨文件引用图与描述-行为一致性（P1）

**Files:**
- `backend/internal/assessment/reference/`（frontmatter、Markdown 引用解析、引用图、一致性规则、测试、testdata）（新增）
- `backend/internal/assessment/correlation.go`（新增：关联结果转 `assessment.Finding` 与去重合并）
- `backend/internal/jobs/assessment_execution.go`（归档级扫描后执行关联）
- `backend/internal/assessment/assessment.go`（新增 category，由 Task 1 已覆盖；本任务未新增类别字段）

**Steps:**
- [x] 解析 frontmatter（name/description/allowed-tools）、Markdown 链接、行内代码路径；只在归档内解析，拒绝 `..`、绝对路径、盘符/反斜杠与链接条目。
- [x] 构建 `SKILL.md → scripts/*` 引用图；对每个被引用脚本使用归档级扫描已产生的 Task 4/5 findings 做关联，不重复扫描。
- [x] 关联规则：指令要求“运行/安装/执行/部署”某脚本，且该脚本含危险 sink、凭据访问或外传时，产出 `correlation.instruction-executes-risky-script`，证据同时指向指令行和目标文件:行。
- [x] 描述-行为一致性：比较声明的用途/权限与实际操作（读取 Skill 目录外文件、网络、Shell 执行），不一致时产出 `behavior.mismatch`；仅在声明为本地文本处理或 allowed-tools 明确未授权时触发。
- [x] 负样本：正常的文档引用、无危险脚本的 Skill。

**完成说明（2026-11-01）：** 新增 `assessment/reference/`（frontmatter、Markdown 引用解析、引用图、一致性规则与 testdata）和 `assessment/correlation.go`；Worker 在 `ScanArchive` 之后调用 `CorrelateArchive` 并按规则/位置去重合并。未知目标只报 `reference.unresolved` 低严重度覆盖缺口，越界/绝对路径报 `reference.unsafe-path`；关联结果置信度 0.65，明确标注为静态关联推断。限制：缺少 description/allowed-tools 时不做权限推断；文档链接定义只支持 `[id]: path` 形式，不解析引用式链接的使用处；`static-0.5.0` 版本号未在本任务内调整（`static.go` 不在本任务文件所有权范围），集成时应随检测器能力提升统一升级。

**Verify:** 用 `release-notes-helper` 作为恶意样本；用正常 Skill 作为负样本；归档路径安全测试。

## Task 7：指令/注入规则扩展（P1）

**Files:**
- `backend/internal/assessment/instruction_rules.go` 或迁移到 `rules/instructions.yaml`
- `backend/internal/assessment/rules/instructions_test.go`

**Steps:**
- [x] 覆盖类别：指令覆盖、角色劫持、上下文操纵、格式/编码技巧、多语言、权威冒充、many-shot、token smuggling、HTML 注释/隐藏文本、base64/rot13。
- [x] 多视图匹配（Task 2），敏感短语做 confusable/归一化比对。
- [ ] 上下文：代码围栏/引用块/`docs/` 示例降级为“需复核”，不直接 high；allowlist 支持示例文本。
- [x] 每条规则带正负样本和 OWASP/AITech 类映射（便于报告；映射以 YAML 注释记录，Rule schema 暂无对应字段）。

**Verify:** 词表/归一化绕过样本；误报样本（安全文档、教学示例）。

## Task 8：AI 语义复核加固（P2）

**Files:**
- `backend/internal/assessment/semantic.go`
- `backend/internal/jobs/assessment_execution.go`

**Steps:**
- [x] 分块改为按 token 预算而不是固定 64 块；每块附文件清单（路径/大小/语言）减少跨文件盲区。
- [x] 单条坏引文只丢弃该条，记录 `rejected_count`，不再让整段 inconclusive；只有在“无法覆盖全部文件”时才判不完整。
- [x] 记录模型 profile/prompt 版本到任务执行详情；成本/超时/预算错误保持区分。
- [x] 保留“引文必须精确匹配原文”的不变量；模型说明文本继续按不可信纯文本渲染。
- [x] 测试：坏引文部分丢弃、超预算、文件清单注入。

**完成说明（2026-11-01）：** `semantic-0.2.0`/`skill-review-002` 按近似 token 预算（字符数/4；单块 6000、总量 120000、最多 20 块）分块，每块附归档文件清单（路径/大小/语言，≤4096 字符、≤256 项，超限标记 `archive_list_truncated`），清单计入块预算不挤占正文；单行仍限 24000 字符，超限返回 `ErrSemanticIncomplete`。证据逐条校验 file/line/quote，无效条目丢弃并累计 `rejected_evidence`，有效 finding 保留；模型调用失败、文件覆盖不全、预算溢出才判不完整，无效 JSON 仍为 `invalid_model_output`。执行详情 `ai` 增加 `model`、`detector_version`、`chunks`、`rejected_evidence`（profile/prompt revision/token 沿用）。限制：token 预算为字符近似，未接入模型 tokenizer；文件清单按项截断（模型不知具体缺失项）；分块按文件切分，超过 20 块（约 480KB 字符）的归档语义阶段明确不完整；控制台“部分证据被丢弃”文案属 Task 10。

**Verify:** 语义单测；AI 任务状态与错误原因保持可区分。

## Task 9：评测语料与指标（P0 起持续）

**Files:**
- `test/assessment/corpus/`（新增：恶意/良性/文档示例）
- `backend/internal/assessment/corpus_test.go` 或 `scripts/` 评测脚本
- `docs/architecture/skill-detection-metrics.md`（新增）

**Steps:**
- [x] 建立种子语料：57 个恶意、60 个良性 Skill（含官方风格 Skill、文档示例、普通脚本、教学文本）。目标 ≥200 恶意、≥500 良性尚未达到；差距与扩展方法见 `docs/architecture/skill-detection-metrics.md` 第 5 节。
- [x] 标注：`test/assessment/corpus/manifest.json` 记录样本 ID、恶意/良性、来源、期望类别与规则 ID；测试校验目录、来源与期望字段。
- [x] 指标：`backend/internal/assessment/corpus_test.go` 输出每类 recall、整体 recall、良性误报率、无证据 finding 数、覆盖缺口明细与扫描耗时 p95；当前基线与门禁见指标文档第 4 节。
- [ ] CI 门禁：评测测试已内置“无证据 = 0、良性误报 ≤ 5%、召回不低于基线”的断言，可在 CI 直接执行；但仓库尚未接入 CI 流水线，规则变更强制附带样本仍依赖评审流程。
- [x] 文档记录规则所有权和评审流程：`docs/architecture/skill-detection-metrics.md` 第 7 节。

**Verify:** 评测脚本可重复运行；基线数据入库（`docs/architecture/skill-detection-metrics.md`）。

## Task 10：控制台证据展示（P2）

**Files:**
- `frontend/src/pages/skills/detail/findings-panel.tsx`
- `frontend/src/pages/skills/detail/style.less`
- `frontend/src/services/ant-design-pro/api.ts`

**Steps:**
- [x] 风险抽屉展示规则 ID、检测器版本、证据 quote、行列范围；原文视图按列高亮（rune 列，1 起始、end 包含）。
- [x] 增加“视图”切换（原文 / NFKC / 去隐藏字符），只读展示；归一化视图标注“归一化视图，列号按原行”，默认原文。confusables 骨架视图不在浏览器端实现（后端骨架归一化仍参与检测）。
- [x] 对 `secret.*`（`evidence_redacted=true`）显示“已脱敏”标签和“原文需授权预览”，不展示密钥原文；示例/文档上下文“需复核”标签未实现（后端未提供该上下文信号）。
- [x] 保持与版本绑定：内容预览按 finding 的 content_hash 获取（未改动）。
- [x] `coverage.ast`/`coverage.shell`/`coverage.reference` finding 在表格与抽屉显示“覆盖缺口”标签，抽屉附“不是已确认风险”说明。
- [x] Coverage 面板读取 `execution_details.ai.rejected_evidence`（安全取值），大于 0 时显示“部分模型证据被丢弃（N 条）”及原因提示；AI 阶段 completed 时按原逻辑显示已完成。

**Verify:** `npx tsc --noEmit`、`npx biome lint src/pages/skills/detail`、`npx vitest run src/pages/skills/detail` 通过；真实 finding 截图验收需连接运行中的 Backend/Console，本任务未执行。

**完成说明（2026-11-01）：** 改动 `frontend/src/pages/skills/detail/{findings-panel.tsx,report-summary.tsx,presentation.ts,style.less}`；`services/ant-design-pro/api.ts` 已含所需字段（`evidence_redacted`、`column_start/column_end`），无需修改。视图切换由浏览器端 `String.prototype.normalize('NFKC')` 与移除 Cf/零宽/BOM/双向控制/Tag 区字符的正则实现，仅影响展示，不改检测结论与后端行列；列高亮仅原文视图生效，归一化视图显示提示。类别展示名沿用 `categoryName`，已覆盖 `correlation.cross-file`、`behavior.mismatch`、`coverage.*`、`unsafe.execution`、`data.exfiltration`。限制：未实现 confusables 骨架视图与“需复核”上下文标签；`presentation.test.ts` 未覆盖新增辅助函数（测试文件不在本任务所有权内）。

## 实施顺序与并行边界

```text
Task 1（证据/规则框架）
  ├── Task 2（归一化） ── Task 7（指令规则）
  ├── Task 3（密钥）
  ├── Task 4（Shell AST） ──┐
  └── Task 5（tree-sitter） ─┴── Task 6（引用图/一致性）
Task 8（AI 加固）可与 4/5/6 并行
Task 9（语料/指标）从 Task 1 开始持续
Task 10（UI）依赖 Task 1 字段
```

- Task 1 完成前，其他任务不得改 Finding 结构或规则格式。
- Task 2 与 Task 3 可并行，但都要基于 Task 1 的规则引擎。
- Task 4（Shell）与 Task 5（tree-sitter）可并行；Task 6 的引用图依赖两者的分析结果和 Task 2 的行列映射。
- Task 5 需要 cgo 构建；CI/Docker builder 必须先安装 C 工具链，否则构建会失败而不是静默降级。
- 每个任务只由一名开发者写其文件；跨模块先定接口。

## 验收标准

| 阶段 | 验收 |
| --- | --- |
| P0（Task 1-3） | 所有 finding 有规则 ID 与可校验位置；同形字/全角/零宽/Tag 区/拆行样本命中；密钥语料 recall ≥ 90%，良性误报 ≤ 5%；20 MiB p95 < 5s |
| P1（Task 4-7） | 跨行下载执行、命令替换、tree-sitter 的 Python/JS/TS source→sink、跨文件引用、描述-行为不一致样本命中；正常脚本/文档示例不回归；解析失败有覆盖缺口 |
| P2（Task 8-10） | AI 单条坏证据不拖垮整段；控制台可查看规则 ID/列高亮/归一化视图；评测指标可重复 |

**硬性指标：** 无证据 finding 数必须为 0；二进制/超限文件必须出现在覆盖缺口里；`secret.*` 原文不得进入 findings/日志。

## 风险与取舍

- **归一化误报**：混合语言 Skill 可能触发 confusable 规则；只对敏感关键词做骨架比对，并用 allowlist/上下文降级。
- **依赖成本**：`mvdan.cc/sh` 纯 Go、许可证友好；YARA/tree-sitter/Semgrep 作为可选外部分析器，需单独评审，不阻塞 P0/P1。
- **跨文件路径**：归档内解析，拒绝 `..`/绝对路径/链接；引用图只读。
- **密钥证据**：quote 掩码存储；原文只能通过受控预览读取。
- **性能**：规则数增长后按文件类型分流；限制单文件规则数和正则复杂度。
- **AI 成本**：保持可选；按 token 预算分块，超限明确不完整，不静默截断。

## 文件所有权（按开发流程）

| 范围 | 文件 |
| --- | --- |
| 证据/规则 | `backend/migrations/00025_*`、`assessment/assessment.go`、`assessment/rules/` |
| 归一化 | `assessment/normalize/`、`assessment/static.go` |
| 密钥 | `assessment/secrets/`、`rules/secrets.yaml` |
| Shell/引用 | `assessment/shellflow/`、`assessment/reference/`、`go.mod` |
| tree-sitter | `assessment/astscan/`、grammar 依赖、`deployments/docker/` |
| AI | `assessment/semantic.go`、`jobs/assessment_execution.go` |
| API/前端 | `api/openapi/axivow.yaml`、`frontend/src/pages/skills/detail/`、`services/ant-design-pro/api.ts` |
| 评测 | `test/assessment/corpus/`、`docs/architecture/skill-detection-metrics.md` |

## Out of Scope

- gVisor 动态沙箱与行为遥测（单独计划）。
- MCP 检测、Agent 侧实时扫描。
- 引入外部云服务做威胁情报或密钥在线验证。
- 用 LLM 替代确定性规则或自动修改 Skill 内容。
- 外部 Node/Python AST 服务（tree-sitter 已在进程内接入）；YARA/Semgrep 按需另行评审。
