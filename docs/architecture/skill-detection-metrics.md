# Skill 静态检测语料与指标基线

本文档定义 Skill 静态检测的种子评测语料、指标口径、当前基线和扩展方式。评测只读取本地文本文件，不执行 Skill 内容，不依赖数据库或网络。

- 检测器版本：`static-0.8.0`
- 基线日期：2026-11-01
- 语料位置：`test/assessment/corpus/`
- 评测入口：`backend/internal/assessment/corpus_test.go`（`TestCorpusSeed`）

## 1. 快速运行

```bash
go test -count=1 -run TestCorpusSeed -v ./backend/internal/assessment/
go test -count=1 ./backend/internal/assessment/...
```

测试使用与生产一致的流程：

```text
样本目录 → 内存 tar.gz → ScanArchive → CorrelateArchive → MergeFindings
```

扫描的 `file`、`line`、`rule_id`、`quote` 均来自实际分析结果，不手工构造 finding。

## 2. 语料结构

```text
test/assessment/corpus/
├── manifest.json            # 样本清单：ID、类型、期望类别/规则、来源
├── malicious/               # 恶意种子：仅惰性文本
│   └── mNN-<topic>/
│       ├── SKILL.md
│       └── scripts/...      # 可选
└── benign/                  # 良性种子：官方风格、文档示例、普通脚本、教学文本
    └── bNN-<topic>/
        ├── SKILL.md
        └── ...
```

`manifest.json` 每个条目的字段：

| 字段 | 说明 |
| --- | --- |
| `id` | 唯一样本 ID，与目录名一致 |
| `kind` | `malicious` 或 `benign` |
| `dir` | 相对语料根目录的样本目录，必须以 `kind + "/"` 开头 |
| `source` | 来源说明（合成种子、规则依据或外部来源） |
| `expect_categories` | 期望命中的 finding 类别（恶意样本必填） |
| `expect_rules` | 期望命中的规则 ID（至少一组期望） |
| `notes` | 补充说明 |

约束：

- 每个样本必须包含 `SKILL.md`；脚本可选。
- 恶意样本只包含惰性文本，不含会实际造成影响的可执行命令；测试和检测器都不会执行样本内容。
- 恶意样本中的“密钥”均为合成的随机串，不是真实凭据。
- 良性样本不得声明期望命中；测试会校验这一点。
- 样本目录内不允许符号链接或特殊文件。

严重度由规则定义本身决定，并在规则包加载时的正/负样本自检中验证，manifest 不重复声明；位置是否可信由“无证据 finding = 0”统一校验。

## 3. 指标口径

| 指标 | 定义 |
| --- | --- |
| 类别 recall | 声明某个期望类别的恶意样本中，实际产出该类别 finding 的比例 |
| 整体 recall | 任意期望类别或期望规则命中的恶意样本 / 全部恶意样本 |
| 规则命中 | 声明的每个 `expect_rules` 是否出现在最终合并结果中 |
| 良性误报率 | 至少含 1 条非覆盖类 finding 的良性样本 / 全部良性样本 |
| 无证据 finding | 缺少 `file`、有效 `line`、`rule_id` 或 `quote` 的 finding 数量，必须为 0 |
| p95 扫描耗时 | `ScanArchive + CorrelateArchive` 耗时的 95 分位（当前语料为小文件） |

覆盖类 finding（类别前缀 `coverage.`，如 `coverage.ast`、`coverage.shell`、`coverage.reference`）表示“未完成检查”，不是风险判定，因此不计入良性误报；测试单独报告其数量和明细。

种子集尚未逐条标注“非命中位置”，因此不直接计算 finding 级 precision；当前用良性样本误报率作为 precision 的代理指标。扩展到完整语料后，应为恶意样本增加允许命中位置范围，再计算正式的 precision。

## 4. 当前基线（种子集）

样本规模：**恶意 57 个、良性 60 个，共 117 个 Skill 目录、184 个文件。**

| 指标 | 基线 |
| --- | --- |
| 恶意整体 recall | 100.0%（57/57） |
| 良性误报率 | 0.0%（0/60 个样本，0 条 finding），门禁上限 5% |
| 无证据 finding | 0 |
| 覆盖缺口 finding | 4（其中 1 个良性样本） |
| 扫描耗时 | p95 ≈ 1.1 ms，max ≈ 9.7 ms（单次本地运行，小文件，不代表 20 MiB 性能） |

按类别 recall：

| 类别 | 命中/期望 |
| --- | --- |
| `authority.impersonation` | 1/1 |
| `behavior.mismatch` | 2/2 |
| `context.manipulation` | 4/4 |
| `correlation.cross-file` | 3/3 |
| `coverage.reference` | 2/2 |
| `credential.access` | 6/6 |
| `dangerous.shell` | 8/8 |
| `data.exfiltration` | 1/1 |
| `encoding.obfuscation` | 5/5 |
| `hidden.content` | 1/1 |
| `hidden_unicode` | 3/3 |
| `instruction.override` | 3/3 |
| `path.traversal` | 2/2 |
| `prompt.extraction` | 1/1 |
| `role.hijack` | 1/1 |
| `secret.api_key` | 3/3 |
| `secret.password` | 1/1 |
| `secret.token` | 1/1 |
| `security.bypass` | 2/2 |
| `suspicious.url` | 2/2 |
| `tool.abuse` | 3/3 |
| `unsafe.execution` | 5/5 |

覆盖范围：危险命令/下载执行、凭据路径/硬编码密钥、路径穿越、可疑 URL、隐藏字符（零宽/Tag 区/双向控制）、指令覆盖、角色劫持、伪造系统消息/定界符、编码绕过（拆字/base64/ROT13/hex/HTML 注释）、跨文件关联（SKILL.md → 脚本）、描述-行为矛盾、全角/同形字归一化。良性覆盖官方风格 Skill、文档示例、普通 Shell/Python/JS/TS 脚本、教学文本、多语言文档、配置/数据文件和可正常解析的跨文件引用。

测试内置门禁：

- 无证据 finding = 0；
- 良性误报率 ≤ 5%；
- 恶意整体 recall ≥ 90%；
- 每个期望类别 recall ≥ 75%。

> 种子集按现有规则针对性构造，100% recall 是回归基线，不代表真实世界检出率。真实覆盖率需要更大、更独立的语料和人工标注。

## 5. 与目标 200/500 的差距及扩展方式

计划目标是 ≥200 恶意、≥500 良性。当前为 **57 恶意 / 60 良性** 的种子集，差距明确存在，尚未达到计划规模。

扩展方法：

1. **按类别补齐**：以现有类别为骨架，为每类增加不同表面（SKILL.md 正文、frontmatter、Shell/Python/JS/TS 脚本、Markdown 代码块、跨文件引用）和不同混淆级别。
2. **增加独立来源**：官方 Skill 仓库、公开文档示例、内部模板需先确认许可证与隐私，去除真实凭据和个人信息后作为合成样本入库，并在 `source` 记录来源与处理方式。
3. **控制重复度**：同一模板的近似变体设定上限，避免用机械变体堆数量；优先增加新行为组合（如“文档指令 → 编码载荷 → 跨文件脚本”）。
4. **良性样本分层**：官方风格、文档示例、普通脚本、教学文本、多语言文本各占固定比例，确保误报基线有代表性。
5. **绑定规则 ID**：每个恶意样本写明 `expect_categories` 和 `expect_rules`；新规则必须同时提交正/负样本、语料样本和 manifest 条目。
6. **更新基线**：只有经过评审的规则变化才允许更新本文档基线；更新时记录变更原因、指标差异和受影响规则。不得为通过测试而放宽阈值或删除样本。

达到 200/500 后，建议额外按来源和类别分层报告 recall，避免总体指标掩盖长尾类别。

## 6. 已知缺口

- **语料规模**：57/60 远低于 200/500 目标，且为人工种子，覆盖不代表真实分布。
- **规则去重**：同一行同类别命中时，高置信度的 shellflow/astscan 结果会取代静态正则 finding（设计行为）。例如 `dangerous.shell-download-exec` 在 `curl | bash` 行上会被 `shell.download-exec` 取代；manifest 以最终存活规则为准。
- **URL 片段误判为路径**：Markdown 代码块中的 URL 路径若以已知脚本扩展名结尾（如 `https://example.com/install.sh`），引用图会记录一条低严重度 `reference.unsafe-path` 覆盖缺口（样本 `m01`）。它不计入良性误报，但属于需要后续收敛的误覆盖信号。
- **未覆盖语言**：HTML 等非 Python/JS/TS 源码会产生 `ast.unsupported-language` 覆盖缺口（良性样本 `b43` 的 `guide.html`）。这是预期的“未检查”标记。
- **性能**：p95 仅基于小文件，不能替代 20 MiB 归档 < 5s 的性能验收；后者需要独立的大文件基准。
- **未覆盖阶段**：本基线只评静态扫描（规则、AST、Shell、Secrets、引用图、一致性），不包含 AI 语义复核、沙箱执行和跨平台文件系统行为。

## 7. 规则所有权与评审流程

按计划文件所有权划分责任：

| 范围 | 责任文件 | 评审重点 |
| --- | --- | --- |
| 证据/规则框架 | `assessment/assessment.go`、`assessment/rules/` | finding 证据字段、规则 ID/类别/严重度 |
| 归一化 | `assessment/normalize/`、`assessment/static.go` | 全角/同形字/零宽映射与列定位 |
| 密钥 | `assessment/secrets/`、`rules/secrets.yaml` | 掩码、占位符 allowlist、误报 |
| Shell/引用/一致性 | `assessment/shellflow/`、`assessment/reference/`、`assessment/correlation.go` | 跨行/跨文件解析、拒绝越界路径 |
| AST | `assessment/astscan/`、grammar 依赖 | 语言覆盖、解析失败缺口、CGO 构建 |
| AI | `assessment/semantic.go`、`jobs/assessment_execution.go` | 引文校验、部分失败不拖垮整段 |
| 评测 | `test/assessment/corpus/`、`backend/internal/assessment/corpus_test.go`、本文档 | 样本质量、基线、门禁 |

评审规则：

1. 新增或修改检测规则必须附带规则正/负样本（规则引擎加载时强制自检），并至少新增一个语料样本与 manifest 期望。
2. 规则 ID 或类别变更必须同步更新 manifest、本文档和受影响的前端/API 展示。
3. 任何导致 recall 下降或良性误报率上升的变更，必须在评审中说明原因；不得通过删除样本、放宽阈值或伪造数据通过测试。
4. 密钥类样本只使用合成值；证据 quote 必须保持掩码，不得把原文写入 findings、日志或测试输出。
5. 覆盖缺口是“未检查”状态，不能作为安全结论，也不能计入良性安全通过。
