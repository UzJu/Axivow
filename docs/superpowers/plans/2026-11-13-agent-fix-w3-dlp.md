# Agent DLP 脱敏检测性能修复实施计划（W3）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在不改变任何检测语义的前提下，把端点 DLP 的逐字段全量正则扫描降为“必然条件门 + 命中规则才跑正则”，加入确定性的扫描预算/截断覆盖声明与请求内扫描去重，使 100KB 典型输入单次 scrub ≤ 10ms、1MB ≤ 60ms、单事件全量扫描遍数 ≤ 2、内存放大 ≤ 5×。

**Architecture:** 在 `agent/internal/runtime` 内新增 `dlp_prefilter.go`（用 `regexp/syntax` 从同一份 pattern 提取“每次匹配都必然包含至少一个候选字面量”的组，外加最少 ASCII 数字个数门）与 `dlp_scan.go`（`ScanMemo` 跨调用复用相同字符串的扫描结果、`ScanStats`/字段截断）。`scrubString` 保持“按规则顺序、对已改写文本逐条扫描”的既有语义，只在调用 `FindAllStringIndex` 前增加门判断。调用点只做“同一请求/同一进程共享 memo”，并让截断/跳过显式进入 `Coverage`。

**Tech Stack:** Go 1.26.10（`toolchain go1.26.10`）、标准库 `regexp`、`regexp/syntax`、`unicode`（`unicode.SimpleFold`）、`strings`、`sort`、`encoding/json`。零新增第三方依赖。

**Spec:** 本计划「现状与测量基线」一节；检测语义与覆盖声明要求见 [`docs/architecture/phase-1-implementation-details.md`](../../architecture/phase-1-implementation-details.md) 与根 `CLAUDE.md` 安全约定。

## Global Constraints

- 检测语义不得降级：`agent/internal/runtime/dlp_corpus_test.go`、`dlp_test.go`、`reveal_capture_test.go` 全部原样通过；新增金样测试逐字比对脱敏输出。
- 预过滤只允许“跳过必然不匹配的规则”，绝不能改变某条规则的匹配结果、规则顺序或占位符语义。
- 无法扫描的内容必须显式声明：`Coverage` 用 `truncated`/`not_collected`，禁止把未检查内容当作“已检查且干净”。
- 语言基线 Go 1.26，根 `go.mod` 为 `go 1.26.0` + `toolchain go1.26.10`；只用标准库，不引入第三方依赖。
- Axivow 配置只用 YAML，禁止环境变量/dotenv/`${VAR}` 插值，禁止新增 `os.Getenv`；本计划不新增配置字段，上限常量按既有安全不变量（如 `maxHookInput`、`maxDetectorPatternBytes`）处理。
- 遵守 Go 代码规范：`gofmt`、`go vet`、单元测试与实现同包；单文件保持单一职责，已超长文件（`dlp.go` 652 行）只做最小接线，新逻辑放新文件。
- 禁止使用 git worktree / EnterWorktree：所有改动在当前工作目录完成。
- 不改 `backend/`、`api/`、`frontend/`；Agent 不得导入 `backend/internal/`。Backend 已有同类字面量预过滤（`backend/internal/gateway/inspect/prefilter.go`），本计划仅在 Agent 侧独立实现同等思路，不共享代码。
- 端点安装/运行类验证只在测试 VM（`10.211.55.9`）执行；纯单元测试、基准与 `go vet` 可在开发机运行。
- 与 W2 的文件边界见「与 W2 的接口契约」。`agent/internal/adapter/claudecode/hook.go` 的错误路径、退出码与 `helper/server.go` 的请求入口归 W2；W3 只改 DLP 调用行与 `recordHookEvents` 的 DLP 入参。

---

## 现状与测量基线

以下均为已实测结论（M3 Max，开发机 `go test -bench`）：

| 项 | 现状 |
| --- | --- |
| `scrubString`（`agent/internal/runtime/dlp.go:524`） | 对每个字符串字段按顺序跑 33 条内置正则（`detectors.go:52`），每条一次 `FindAllStringIndex`，无字面量预过滤、无长度上限 |
| 耗时 | 1KB 0.79ms；100KB 82ms；1MB 839ms（≈1.25MB/s） |
| CPU profile | 98.7% 在 `regexp.(*machine).match`；无命中的纯文本 100KB 仍 77.6ms |
| 内存 | 放大 21–31×（每条规则的 `[]int` 命中索引 + 逐规则 `strings.Builder`） |
| 同一 payload 扫描次数 | `claudecode/hook.go:186`（fields）+ `:219`（raw）；`helper/dlp_classify.go:99`（ToolGrant 分类）；`helper/server.go:352`（研判）。后两者在同一个 `handleHook` 请求内先后执行（`server.go:235` 与 `toolAuthorizeSync`） |
| Mods 路径 | `app/mods.go:44-45` 在 `modsbridge` 单 worker（`modsbridge/server.go:201`）里做 fields+raw 两次扫描；1MB 事件占 worker ≈0.8s，512 深队列迅速 503 |

现有行为契约（必须保持）：
- 规则顺序即脱敏优先级；后一条规则扫描的是前一条改写后的文本；已生成的 `[已脱敏:<category>]` 占位符不再被宽泛规则二次改写（`dlp.go:548`）。
- `isURLField(path)` 时 userinfo 按结构保留（`dlp.go:536-580`）。
- `captureOriginal` 为 true 时保存首个命中原文样本（≤512B，UTF-8 边界截断）。
- `DLPResult.Coverage` 只按产品已知字段集生成 observed/not_observed；`ScrubJSONWith` 解析失败返回 `ok=false`，调用方标 `not_collected`。

目标不变量：

| 指标 | 目标 |
| --- | --- |
| 100KB 典型工具输入单次 scrub | ≤ 10ms |
| 1MB 事件（按预算截断后） | ≤ 60ms |
| 单事件全量扫描遍数（同进程请求内） | ≤ 2 |
| 内存放大（`-benchmem` B/op ÷ 输入字节） | ≤ 5× |
| 命中/漏检 | 现有 corpus TP/FP/FN 不变，金样输出逐字一致 |

---

## 设计决策

### a) 预过滤策略：从正则 AST 提取“必然条件”，不做规则合并

**备选：**

1. **RE2 组合正则 + 捕获组归属**：把 33 条规则合并成 `(?P<r0>..)|(?P<r1>..)` 一条 alternation，一次 `FindAllStringSubmatchIndex`。
2. **Aho-Corasick 多字面量匹配器**：编译期建 trie，扫描期单遍匹配全部规则的必要字面量。
3. **逐规则 `regexp/syntax` 必然条件门 + `strings.Contains`**（推荐）：每条规则从编译后的语法树提取“任何一次匹配都必然包含至少一个候选字面量”的组（以及“至少 N 个 ASCII 数字”的结构门），扫描前对当前文本做一次/数次 `strings.Contains`（折叠规则用一次惰性生成的折叠副本）。

**推荐 3，理由：**

- 正确性可证：门是从 `regexp/syntax` 语法树推导的必要条件（匹配文本必然满足），因此“门为假 ⇒ 正则必不匹配”。门只减少 `re.FindAllStringIndex` 调用，不触碰正则本身、规则顺序或改写逻辑，`[已脱敏:` 占位符语义保持逐字不变。
- 方案 1 不可接受：Go 的 alternation 是 leftmost-first 而非跨分支最长匹配，合并后重叠命中（如 email 与 credential.password 命中同一段）只会保留一个分支，且“前者改写后文本再跑后者”的优先级语义无法用单遍表达；100 条 512B pattern 的合并程序体积还会放大最坏耗时。
- 方案 2 收益有限：33 条规则下逐条 `strings.Contains` 在 100KB 文本上约 10–20µs/条（`bytealg.IndexString` 走 SIMD memchr），30 条门合计 <1ms，已远低于 10ms 预算；AC 需自实现 trie 与折叠归一化，增加正确性风险。若 Task 10 验收显示门本身 >2ms/100KB，再在 `dlp_prefilter.go` 内以同接口替换为 AC（保留同一套门测试），不改变上层。

**33 条内置规则的提取结果（`requiredGroups` + `minDigits`，全部由语法树推导，不手写硬编码，避免与策略覆盖不同步）：**

| # | category | 必然条件门 | 类型 |
| --- | --- | --- | --- |
| 1 | secret.private_key | `-----BEGIN ` 且 `PRIVATE KEY-----`（取最长） | allOf literal |
| 2 | cloud.aws_access_key | anyOf `A3T`, `AKIA`, `ASIA`, `ABIA`, `ACCA` | literal（弱） |
| 3 | cloud.aws_secret_key | `aws_secret_access_key`（fold） | literal |
| 4 | cloud.gcp_api_key | `AIza` | literal |
| 5 | cloud.gcp_oauth_secret | `GOCSPX-` | literal |
| 6 | cloud.azure_storage_key | `accountkey`（fold） | literal |
| 7 | cloud.aliyun_access_key | `LTAI` | literal |
| 8 | cloud.tencent_secret_id | `AKID` | literal |
| 9 | cloud.volcengine_access_key | anyOf `AKLT`, `AKTP` | literal |
| 10 | cloud.github_token | anyOf `gh`, `github_pat_` | literal（弱） |
| 11 | cloud.gitlab_token | `glpat-` | literal |
| 12 | cloud.slack_token | `xox` | literal |
| 13 | cloud.stripe_key | `_live_` | literal |
| 14 | cloud.digitalocean_token | `dop_v1_` | literal |
| 15 | cloud.huggingface_token | `hf_` | literal |
| 16 | cloud.npm_token | `npm_` | literal |
| 17 | cloud.sendgrid_key | `SG.` | literal |
| 18 | cloud.shopify_token | `shpat_` | literal |
| 19 | secret.jwt | `eyJ` | literal |
| 20 | secret.connection_string | anyOf `postgres`/`mysql`/`mariadb`/`mongodb`/`redis`/`rediss`/`amqp`/`amqps`/`mssql`/`sqlserver`（fold）且 `://` | literal 两组 |
| 21 | secret.basic_auth | `authorization`（fold） | literal |
| 22 | secret.bearer_token | `authorization`（fold） | literal |
| 23 | secret.api_key | anyOf `sk-ant-`, `sk-`, `ghp_`, `AIza`, `xox` | literal |
| 24 | credential.password | anyOf `password`/`passwd`/`pwd`/`secret`/`token`/`apikey`/`access`/`client`/`auth`/`api`（fold，弱） | literal |
| 25 | finance.iban | anyOf `DE`, `FR`, `GB`, `NL`, `ES`, `IT`, `CH` | literal |
| 26 | finance.swift_bic | anyOf `swift`, `bic`（fold） | literal |
| 27 | finance.crypto_wallet | **无可提取字面量**（分支 2 仅由字符类组成） | 回退全量 |
| 28 | pii.cn_id | ≥17 个 ASCII 数字 | minDigits |
| 29 | pii.phone | ≥8 个 ASCII 数字 | minDigits |
| 30 | pii.credit_card | ≥13 个 ASCII 数字 | minDigits |
| 31 | pii.us_ssn | anyOf `ssn`, `social security`（fold） | literal |
| 32 | pii.passport | `passport`（fold） | literal |
| 33 | pii.email | `@` | literal（弱） |

覆盖：32/33 条获得必然条件门；`finance.crypto_wallet` 按设计回退（仍正确，只是该条不省时）。`pii.phone`/`pii.credit_card`/`pii.cn_id` 三条最贵规则由数字门覆盖。

**折叠规范化（必须比 `(?i)` 至少一样宽松）：** 用 `unicode.SimpleFold` 取每个 rune 折叠轨道的字典序最小值，编译期折叠字面量、扫描期折叠文本，再做字节 `Contains`。不要用 `strings.ToLower`：`ſ`(U+017F) 与 `K`(U+212A) 会被漏掉，形成绕过。折叠副本每个被扫描字符串最多构建一次（`scanScratch` 惰性缓存），`out` 被改写后必须失效重建（门在改写后的文本上求值，二者必须是同一版本）。

**预期收益：** 纯文本无命中 100KB 从 82ms 降到“30 条 `Contains` ≈ 0.6ms + 3–4 条回退正则 ≈ 3–8ms”（取决于数字门是否通过），典型工具输入 1–8ms；1KB 从 0.79ms 降到 ~5µs 级。

### b) 单遍多规则：不合并

保持“逐规则顺序扫描 + 门跳过”的现有结构。合并 alternation 会破坏 (1) 规则优先级与占位符二次改写语义、(2) 重叠命中的处理、(3) `isURLField` 的结构化 userinfo 改写（每规则独立处理），且最坏延迟不可控。具体地：Go 的 RE2 虽无回溯放大，但 alternation 采用 leftmost-first（而非跨分支最长）——同一段文本同时命中 `pii.email` 与 `credential.password` 时只会归属第一个分支，规则归属映射（靠捕获组下标）与现状的顺序改写结果不一致；捕获组还会让每条命中都付出子匹配跟踪成本，100 条规则合并后程序规模变大。门的收益已足够，不引入该风险。

### c) 扫描预算与截断：显式 `truncated`，绝不静默视为干净

上限常量（新增在 `dlp_scan.go`，属于安全不变量，不是可部署配置）：

```go
const (
    // 默认单字符串扫描上限。超出部分不扫描，也不进入事件。
    maxScrubStringBytes = 64 << 10
    // 大文本字段（工具结果/输出/内容/prompt）的单字符串上限。
    maxScrubLargeStringBytes = 128 << 10
    // 单个事件（一次 ScrubFieldsWith/ScrubJSONWith 调用）的总扫描预算。
    maxScrubTotalBytes = 512 << 10
    // 未扫描尾部的替换标记（与“[已脱敏:…”一样是显式信号，不会被后续规则命中）。
    truncatedTailMarker = "[已截断:超出DLP扫描上限]"
)
```

- 超限字符串：扫描前 `limit` 字节（UTF-8 边界），尾部整体替换为 `truncatedTailMarker`，同时向 `Coverage` 追加 `{Path: <字段路径>, State: truncated, Reason: "字段超过 DLP 单字段扫描上限，未扫描尾部已移除"}`，并在 `ScanStats.SkippedBytes` 累计。
- 总预算耗尽：后续字符串整体替换为 `[已截断:DLP预算耗尽]`，`Coverage` 用 `not_collected`，`Reason` 说明预算耗尽。
- **预算作用域**：当调用方共享同一个 `ScanMemo` 时（Task 6/7/8/9 的 Hook、helper、Mods 路径），512KiB 预算是该 `ScanMemo` 内全部字段与 raw 的合计扫描量（预算随 memo 保存在 `ScanMemo.budget` 中）；未共享 memo（如既有 `ScrubFields`、`ScrubJSON`）时每次调用独立计数。后者保持现有调用方行为不变；前者保证单事件总扫描 ≤512KiB，最坏耗时可控在 60ms 内。
- `DLPResult` 新增 `Scan ScanStats`（`ScannedBytes/SkippedBytes/MemoHits/TruncatedFields`），供诊断与 W2 的失败语义判断；不改事件上报 schema（不新增 normalized field）。
- 截断只影响写入 spool/上传的事件副本与 `ScrubJSONWith` 的 `Raw`；`claudecode` Go Hook 的 `writeDecision` 使用原始 `e`，不改写返回给 Claude Code 的 tool input。

### d) 去重扫描：请求内 `ScanMemo` + 调用顺序改造

- `ScanMemo` 按 `(原文字符串, isURLField)` 记忆一次扫描的 `{scrubbed string, counts map[category]int}`；命中时只重放计数（按 `path\0category` 累加），不重跑正则。键必须包含 `isURLField`，因为 URL 字段的 userinfo 结构化改写会改变输出。
- 被截断或预算耗尽的字符串不写入 memo（避免把“按上次预算扫描出的结果”重放到下一次调用）；`captureOriginal=true` 时整体绕过 memo。
- memo 只在 `captureOriginal=false` 时启用（原文样本与首次命中的上下文相关，聚合重放无法逐字等价）；`captureOriginal=true` 时绕过 memo，语义与现状逐字一致。
- memo 有界：`maxScanMemoEntries=8192`、`maxScanMemoBytes=4<<20`，超限直接 `Reset()`（只影响性能，不影响正确性）。
- `claudecode/hook.go`：`HandleHook` 创建 `memo := runtime.NewScanMemo()`，先 `ScrubFieldsWithMemo`（fields），把同一个 `memo` 和 `policy.Sensitive.DetectorSet()` 传给 `recordHookEvents`，由 `ScrubJSONWithMemo` 处理 raw。相同字符串叶子（tool_input/prompt 等）第二次只做 memo 查找；不同内容仍各自只扫一次。全量扫描遍数 ≤ 2。
- `helper/server.go` 的 `handleHook`：同一个请求内 `toolAuthorizeSync`（分类）与 `judgeSync`（研判）先后执行，创建请求级 `memo` 并透传：`toolAuthorizeSync(..., memo)` → `toolResourceJSON` → `classifyToolDataClasses(input, detectors, memo)`，`judgeSync(..., memo)` 在 `server.go:352` 改用 `ScrubFieldsWithMemo`。tool_input 叶子被分类先扫一次，研判命中 memo；其余字段（prompt/output 等）只被研判扫一次。每个进程请求路径 ≤ 2 次全量扫描，实际去重后通常 ≈1 次。
- 其余 adapter（codex/cursor/qoder/…）保持现有调用不变：自动获得预过滤与截断收益；`memo` 复用作为后续单独小改，不在 W3 范围。

### e) Mods worker：本轮不并行化

- 现状 `modsbridge` 单 worker 保证事件写入 spool 的顺序与到达顺序一致，简单可靠。并行化会引入跨会话乱序与 spool 写锁竞争，收益只有在单事件仍 >100ms 时才明显。
- 本计划先用预过滤 + 单字符串/总预算把 1MB 事件从 ≈0.8s 降到目标 ≤120ms（典型几十 ms），512 深队列可吸收约 60s 级突发；同时 `ingestModsEvent` 复用一份 `ScanMemo`（fields 与 raw 内容重叠），并记录 `ingest_mods_event` 的耗时 debug 日志（超过 100ms 时 warn），供后续决定是否扩容。
- 若 Task 9 基准仍 >120ms：升级路径为按 `native_session_id` 哈希分片的 N worker（N=2–4，固定常量），同一会话事件保持单 worker 顺序，跨会话顺序不影响语义（事件带 `ObservedAt`/`EventID`）。该升级不在本计划内实施。

### 迁移：策略自定义规则

- 平台策略的自定义/覆盖规则经 `Policy.Detectors` → `CompileDetectorSetWithCapture` 编译。预过滤在**编译期**对 `spec.Pattern` 运行 `regexp/syntax` 提取，因此自定义规则自动参与；`Enabled=false` 的规则不编译、不生成门。
- 无法提取字面量/结构门的自定义规则（如 `[\w-]{40,}`）→ 空门 → 永远执行正则。正确性不受影响，并在 `DetectorSet.PrefilterCoverage() (guarded, total int)` 中体现，供诊断与策略作者提示。
- 缓存失效：`detectors.go` 的 `detectorSetCache` 已按 `(normalized specs json, captureOriginal)` 指纹缓存编译结果，门随 `DetectorSet` 一起生成，策略热更新天然得到新门；不新增全局状态。`regexp/syntax` 与 `regexp.Compile` 使用同一 `syntax.Perl` 方言，编译成功即语义一致。

---

## 文件结构

| 文件 | 责任 | 动作 |
| --- | --- | --- |
| `agent/internal/runtime/dlp_prefilter.go` | `requiredLiteral`/`prefilter`/`requiredGroups`/`minDigits`/`foldNormalize`/`scanScratch` | 新建（约 220 行） |
| `agent/internal/runtime/dlp_scan.go` | `ScanStats`、`ScanMemo`、`scanBudget`、`scrubStringLimit`、截断与 coverage 追加 | 新建（约 200 行） |
| `agent/internal/runtime/dlp.go` | `detector.gate` 字段；`scrubString` 门判断与 memo/预算接线；`DLPResult.Scan` | 最小修改（不新增长逻辑） |
| `agent/internal/runtime/detectors.go` | 编译时生成 `gate`；`PrefilterCoverage()` | 小幅修改 |
| `agent/internal/adapter/claudecode/hook.go` | `HandleHook` 建 memo；`recordHookEvents` 接收 memo 与 set（不再自行获取） | 仅 DLP 调用处（W2 边界） |
| `agent/internal/helper/dlp_classify.go` | `classifyToolDataClasses(input, detectors, memo)` | 仅分类调用处 |
| `agent/internal/helper/tool_authorize.go` | `toolAuthorizeSync`/`toolResourceJSON` 透传 memo | 仅签名透传 |
| `agent/internal/helper/server.go` | `handleHook` 建 memo；`judgeSync` 用 memo（仅 `:352` 与透传） | 仅 DLP 调用处（W2 边界） |
| `agent/internal/app/mods.go` | `ingestModsEvent` 复用 memo；耗时日志 | 仅 DLP 两行与日志 |
| `agent/internal/runtime/dlp_prefilter_test.go` | 33 条规则必要性表测试、折叠绕过、锚定 | 新建 |
| `agent/internal/runtime/dlp_scan_test.go` | 截断/预算/memo/并发/差分/fuzz | 新建 |
| `agent/internal/runtime/dlp_golden_test.go` | 金样输出与检测结果逐字回归 | 新建 |
| `agent/internal/runtime/dlp_bench_test.go` | 三个必选基准 + 匹配密集基准 | 新建 |
| `agent/internal/helper/dlp_classify_test.go`（若已存在则追加） | 分类+研判共享 memo 的 `ScannedBytes` 断言 | 修改 |
| `agent/internal/app/mods_bench_test.go` | `BenchmarkIngestModsEvent1MB` | 新建 |

**明确不改：** `agent/internal/adapter/{codex,cursor,qoder,kilocode,openclaw,hermes,cline,workbuddy,deepseekharness}/`、`backend/`、`api/`、`frontend/`、`configs/`。

---

## 与 W2 的接口契约与文件边界

| 项 | W2（Hook 失败语义） | W3（本计划） |
| --- | --- | --- |
| 负责 | stdin 读取失败/超限/JSON 解析失败的输出与退出码；`handleHook` 请求入口、决策 merge、fail-open/closed；远端/本地错误呈现 | 检测了哪些、跳过了哪些；扫描性能与 memo；截断实现 |
| 独占文件 | `claudecode/hook.go` 的 `HandleHook` 错误分支、`helper/server.go` 入口段 | `runtime/dlp.go`、`runtime/detectors.go`、`runtime/dlp_prefilter.go`、`runtime/dlp_scan.go` 及全部 `runtime/dlp_*_test.go` |
| 共享文件 | `claudecode/hook.go`（仅 `:186`/`:219` 两处 DLP 行 + `recordHookEvents` 签名）、`helper/server.go`（仅 `handleHook` 内 memo 创建 + `:352`） | 同左，改动前先与 W2 对齐并 rebase；W2 合入优先 |

**返回语义契约（W3 保证）：**

```go
// 现有签名不变，调用方无需 error 分支。
func ScrubFieldsWith(set DetectorSet, fields map[string]any) DLPResult
func ScrubFieldsWithFor(set DetectorSet, product string, fields map[string]any) DLPResult
func ScrubJSONWith(set DetectorSet, raw []byte) ([]byte, map[string]*Detection, bool)

// 新增：请求内共享扫描缓存。
func NewScanMemo() *ScanMemo
func ScrubFieldsWithMemo(set DetectorSet, memo *ScanMemo, fields map[string]any) DLPResult
func ScrubJSONWithMemo(set DetectorSet, memo *ScanMemo, raw []byte) ([]byte, map[string]*Detection, bool)

type ScanStats struct {
    ScannedBytes    int `json:"scanned_bytes"`
    SkippedBytes    int `json:"skipped_bytes"`
    MemoHits        int `json:"memo_hits"`
    TruncatedFields int `json:"truncated_fields"`
}

type DLPResult struct {
    Fields     map[string]any
    Coverage   []FieldCoverage
    Detections []Detection
    Scan       ScanStats // W3 新增；零值表示未截断、未复用
}
```

**W2 必须遵守：** 当 `DLPResult.Scan.SkippedBytes > 0` 或 `Coverage` 含 `truncated`/`not_collected` 时，不得对外表述为“已检查干净”；是否 fail-closed、是否输出 `{}`、退出码选择由 W2 / 策略 `failure_mode` 决定。W3 保证：不 panic、不新增 error、`Coverage` 完整列出每个被截断字段路径。

调用顺序改造（两边共同遵守）：`HandleHook` → 建 memo → `ScrubFieldsWithMemo`（fields）→ 决策 → `recordHookEvents(..., set, memo)`（raw 用 `ScrubJSONWithMemo`）。`handleHook`（helper）→ 建 memo → `sessionRiskBlock`（不涉及 DLP）→ `toolAuthorizeSync(..., memo)` → `judgeSync(..., memo)`。

---

## 任务清单

### Task 1: 基线基准与行为金样

**Files:**
- Create: `agent/internal/runtime/dlp_bench_test.go`
- Create: `agent/internal/runtime/dlp_golden_test.go`

**Interfaces:**
- Consumes: 现有 `ScrubFieldsWith`、`ScrubJSONWith`、`DefaultDetectorSet`。
- Produces: `gatedBenchText100KB()` / `gatedBenchText1MB()` 供后续任务复用；金样测试成为 Task 4/5/6 的语义回归门。

- [ ] **Step 1: 写基准（先量现状）**

```go
package runtime

import (
	"strings"
	"testing"
)

// benchText 生成典型的工具输入文本：单词语句 + 少量数字/路径/JSON 片段，
// 不含任何内置规则命中，也不构造对抗性数字密集文本。
func benchText(n int) string {
	const unit = `The quick brown fox jumps over the lazy dog. ` +
		`{"path":"/tmp/build.log","retry":3,"elapsed_ms":120}. `
	out := strings.Builder{}
	out.Grow(n)
	for out.Len() < n {
		out.WriteString(unit)
	}
	return out.String()[:n]
}

func BenchmarkScrub100KB(b *testing.B) {
	set := DefaultDetectorSet()
	text := benchText(100 << 10)
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

func BenchmarkScrub1MB(b *testing.B) {
	set := DefaultDetectorSet()
	text := benchText(1 << 20)
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

// BenchmarkScrubPrefilterNoMatch：单字段 1KB、无任何命中，衡量门本身的开销。
func BenchmarkScrubPrefilterNoMatch(b *testing.B) {
	set := DefaultDetectorSet()
	fields := map[string]any{"prompt": "plain text without any sensitive value at all"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

// BenchmarkScrubMatchDense：每 200 字节一个 email/键值赋值，衡量命中路径不回归。
func BenchmarkScrubMatchDense(b *testing.B) {
	set := DefaultDetectorSet()
	unit := "contact alice@example.com password = \"hunter2hunter2\" "
	text := strings.Repeat(unit, (100<<10)/len(unit))
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}
```

- [ ] **Step 2: 写金样测试（记录当前输出）**

```go
package runtime

import (
	"reflect"
	"testing"
)

// TestDLPGoldenOutputs 固定当前脱敏输出与检测集合。任何预过滤/截断/去重改动
// 都必须保持这些逐字一致；新增规则时追加用例。
func TestDLPGoldenOutputs(t *testing.T) {
	type want struct {
		scrubbed string
		cats     []string
	}
	cases := []struct {
		name string
		in   string
		want want
	}{
		{"api_key", "key sk-ant-abcdefgh12345678 end", want{"key [已脱敏:secret.api_key] end", []string{"secret.api_key"}}},
		{"email", "mail alice@example.com now", want{"mail [已脱敏:pii.email] now", []string{"pii.email"}}},
		{"card_luhn", "card 4111 1111 1111 1111", want{"card [已脱敏:pii.credit_card]", []string{"pii.credit_card"}}},
		{"card_invalid", "number 1234 5678 9012 3456", want{"number 1234 5678 9012 3456", nil}},
		{"date_not_phone", "released 2026-11-01", want{"released 2026-11-01", nil}},
		{"placeholder_stable", "sk-abcdefghijklmnopqrstuvwx", want{"[已脱敏:secret.api_key]", []string{"secret.api_key"}}},
		{"env_ref", "secret = process.env.SECRET", want{"secret = process.env.SECRET", nil}},
	}
	set := DefaultDetectorSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ScrubFieldsWith(set, map[string]any{"text": tc.in})
			got := res.Fields["text"].(string)
			if got != tc.want.scrubbed {
				t.Fatalf("scrubbed mismatch\n got: %q\nwant: %q", got, tc.want.scrubbed)
			}
			var cats []string
			for _, d := range res.Detections {
				cats = append(cats, d.Category)
			}
			if !reflect.DeepEqual(cats, tc.want.cats) {
				t.Fatalf("categories mismatch: got %v want %v", cats, tc.want.cats)
			}
		})
	}
}
```

- [ ] **Step 3: 运行并记录基线**

Run: `go test ./agent/internal/runtime -run TestDLPGoldenOutputs -v && go test ./agent/internal/runtime -run '^$' -bench 'BenchmarkScrub' -benchmem -count 3`
Expected: 金样通过；基准输出记录到本计划「验收门槛」的执行记录（100KB ≈80ms、1MB ≈840ms/op）。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/runtime/dlp_bench_test.go agent/internal/runtime/dlp_golden_test.go
git commit -m "test(agent/runtime): add DLP baseline benchmarks and golden outputs"
```

### Task 2: 字面量必然条件门（`dlp_prefilter.go`）

**Files:**
- Create: `agent/internal/runtime/dlp_prefilter.go`
- Create: `agent/internal/runtime/dlp_prefilter_test.go`

**Interfaces:**
- Produces:
  - `type requiredLiteral struct { lit string; fold bool }`（`lit` 已在编译期折叠规范化）
  - `type prefilter struct { groups [][]requiredLiteral; minDigits int }`
  - `func compilePrefilter(pattern string) prefilter`
  - `func (p prefilter) empty() bool`
  - `func (p prefilter) mayMatch(s string, sc *scanScratch) bool`
  - `func foldNormalize(s string) string`
  - `type scanScratch struct`（含 `reset()`、`digits(s)`、`contains(s, lit)`）

- [ ] **Step 1: 为 33 条规则写必要性表测试（先失败）**

```go
package runtime

import (
	"testing"
)

// prefilterSamples 为每条内置规则提供“命中样本”。预过滤是必要条件门：
// 任何匹配出现的文本都必须通过门；否则就是漏检缺陷。
var prefilterSamples = map[string][]string{
	"secret.private_key":           {"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----"},
	"cloud.aws_access_key":         {"AKIAABCDEFGHIJKLMNOP", "ASIAABCDEFGHIJKLMNOP"},
	"cloud.aws_secret_key":         {"AWS_SECRET_ACCESS_KEY = abcdefghijklmnopqrstuvwxyz0123456789ABCD"},
	"cloud.gcp_api_key":            {"AIzaabcdefghijklmnopqrstuvwxyz012345678"},
	"cloud.gcp_oauth_secret":       {"GOCSPX-abcdefghijklmnopqrstuvwxyz01"}, // 前缀后恰好 28 位
	"cloud.azure_storage_key":      {"AccountKey=abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/abcdefghijklmnopqrstuv=="},
	"cloud.aliyun_access_key":      {"LTAI5tAbcdefghijklmn"},
	"cloud.tencent_secret_id":      {"AKIDabcdefghijklmnopqrstuvwx"},
	"cloud.volcengine_access_key":  {"AKLTabcdefghijklmnopqrstuvwxyz0123456789ABCDEFGH"},
	// github_pat_ 后必须恰好 82 位：[A-Za-z0-9_] 共 82 个字符（26+10+26+10+10）。
	"cloud.github_token":           {"ghp_abcdefghijklmnopqrstuvwxyz0123456789", "github_pat_abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghij"},
	"cloud.gitlab_token":           {"glpat-abcdefghijklmnopqrst"},
	"cloud.slack_token":            {"xoxb-1234567890-abcdef"},
	"cloud.stripe_key":             {"sk_live_1234567890abcdefghijklmnop"},
	"cloud.digitalocean_token":     {"dop_v1_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
	"cloud.huggingface_token":      {"hf_abcdefghijklmnopqrstuvwxyz01234567"}, // 前缀后恰好 34 位
	"cloud.npm_token":              {"npm_abcdefghijklmnopqrstuvwxyz0123456789"},
	"cloud.sendgrid_key":           {"SG.abcdefghijklmnopqrstuv.abcdefghijklmnopqrstuvwxyz0123456789abcdefg"}, // 22 + 43 位
	"cloud.shopify_token":          {"shpat_0123456789abcdef0123456789abcdef"},
	"secret.jwt":                   {"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"},
	"secret.connection_string":     {"postgres://app:hunter2hunter2@db.internal:5432/app", "redis://:secretpass@cache:6379/0"},
	"secret.basic_auth":            {"Authorization: Basic dXNlcjpwYXNzd29yZA=="},
	"secret.bearer_token":          {"Authorization: Bearer abcdefghijklmnop1234"},
	"secret.api_key":               {"sk-ant-abcdefgh12345678", "xoxb-1234567890-abcdef"},
	"credential.password":          {`password = "hunter2hunter2"`, `token: "abcdefgh1234"`, `client_secret=abcdefgh1234`},
	"finance.iban":                 {"DE89370400440532013000", "GB82WEST12345698765432"},
	"finance.swift_bic":            {"swift code: DEUTDEFF500"},
	"finance.crypto_wallet":        {"0x52908400098527886E0F7030069857D2E4169EE7", "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"},
	"pii.cn_id":                    {"110101199003071234"},
	"pii.phone":                    {"call +8613812345678 now", "13812345678", "(415) 555-2671"},
	"pii.credit_card":              {"card 4111 1111 1111 1111"},
	"pii.us_ssn":                   {"ssn: 123-45-6789"},
	"pii.passport":                 {"passport no: E12345678"},
	"pii.email":                    {"contact alice@example.com for details"},
}

// prefilterCounterExamples 是每条规则“看起来像但不该命中”的文本；用于确认
// 门不会误开（允许开，只要求不误关）以及回归 corpus 语义。
var prefilterCounterExamples = map[string][]string{
	"pii.phone":       {"released 2026-11-01", "id 550e8400-e29b-41d4-a716-446655440000"},
	"pii.credit_card": {"number 1234 5678 9012 3456", "commit 9fceb02d0ae598e95dc970b74767f19372d61af8"},
	"pii.cn_id":       {"version v1.2.3", "2026-11-01T12:34:56Z"},
	"pii.email":       {"http://127.0.0.1:8080/healthz"},
}

func TestPrefilterNecessityAllRules(t *testing.T) {
	set := DefaultDetectorSet()
	if got, want := len(set.detectors), 33; got != want {
		t.Fatalf("内置启用规则数=%d，期望 %d；新增/删除规则时必须同步样本表", got, want)
	}
	for _, d := range set.detectors {
		samples, ok := prefilterSamples[d.category]
		if !ok {
			t.Fatalf("%s 缺少命中样本", d.category)
		}
		var sc scanScratch
		for _, s := range samples {
			sc.reset()
			matches := d.re.FindAllStringIndex(s, -1)
			if len(matches) == 0 {
				t.Fatalf("%s 的样本 %q 未被规则命中，样本表失效", d.category, s)
			}
			if !d.gate.empty() && !d.gate.mayMatch(s, &sc) {
				t.Fatalf("%s 的必然条件门拒绝了已知命中文本 %q（漏检缺陷）", d.category, s)
			}
			// 更强的结构断言：每个 group 都必须在该匹配文本内部成立。
			for i, loc := range matches {
				match := s[loc[0]:loc[1]]
				for _, group := range d.gate.groups {
					hit := false
					var gsc scanScratch
					for _, lit := range group {
						if gsc.contains(match, lit) {
							hit = true
							break
						}
					}
					if !hit {
						t.Fatalf("%s 第 %d 个匹配 %q 不满足 group %v", d.category, i, match, group)
					}
				}
			}
		}
		for _, s := range prefilterCounterExamples[d.category] {
			sc.reset()
			for _, loc := range d.re.FindAllStringIndex(s, -1) {
				if !d.gate.empty() && !d.gate.mayMatch(s, &sc) {
					t.Fatalf("%s 门拒绝了真实匹配 %q", d.category, s[loc[0]:loc[1]])
				}
			}
		}
	}
}

// TestPrefilterCoverageAtLeast 固化“至少 32/33 条规则有门”的回归门槛。
func TestPrefilterCoverageAtLeast(t *testing.T) {
	guarded, total := DefaultDetectorSet().PrefilterCoverage()
	t.Logf("prefilter coverage %d/%d", guarded, total)
	if total != 33 || guarded < 32 {
		t.Fatalf("门覆盖率 %d/%d 低于预期（仅 finance.crypto_wallet 允许回退）", guarded, total)
	}
}

// TestPrefilterFollowsPolicyOverride 确认平台策略覆盖 pattern 后，门从新
// pattern 重新推导，不复用内置规则的字面量。
func TestPrefilterFollowsPolicyOverride(t *testing.T) {
	custom := []DetectorSpec{{Category: "pii.email", Pattern: `\bzzz-[a-z]{4}\b`}}
	set, err := CompileDetectorSet(custom)
	if err != nil {
		t.Fatal(err)
	}
	var email *detector
	for i := range set.detectors {
		if set.detectors[i].category == "pii.email" {
			email = &set.detectors[i]
		}
	}
	if email == nil {
		t.Fatal("策略覆盖后缺少 pii.email 规则")
	}
	// 门必须来自覆盖后的 pattern。
	if len(email.gate.groups) == 0 || email.gate.groups[0][0].lit != "zzz-" {
		t.Fatalf("门未跟随策略覆盖: %+v", email.gate.groups)
	}
	var sc scanScratch
	if email.gate.mayMatch("contact alice@example.com", &sc) {
		t.Fatal("旧 email 字面量仍在门里（缓存未失效）")
	}
	sc.reset()
	if !email.gate.mayMatch("id zzz-abcd", &sc) {
		t.Fatal("覆盖后的门拒绝了命中文本")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/runtime -run 'TestPrefilter' -v`
Expected: FAIL/编译失败（`d.gate`、`compilePrefilter`、`PrefilterCoverage` 未定义）。

- [ ] **Step 3: 实现 `dlp_prefilter.go`**

```go
package runtime

import (
	"regexp/syntax"
	"strings"
	"unicode"
)

// requiredLiteral 是一条正则在任何一次匹配中都必然包含的字面量。
// fold=true 时 lit 已在编译期折叠规范化，扫描时与 foldNormalize(text) 比较。
type requiredLiteral struct {
	lit  string
	fold bool
}

// prefilter 是规则匹配的“必然条件”：只有 minDigits 满足、且每个 group
// 至少命中一个字面量时，正则才可能匹配。groups 为空且 minDigits=0 表示
// 无门（总是执行正则）。
type prefilter struct {
	groups    [][]requiredLiteral
	minDigits int
}

func (p prefilter) empty() bool { return len(p.groups) == 0 && p.minDigits == 0 }

// compilePrefilter 从与 regexp.Compile 完全相同的 pattern 推导必要条件。
// 解析失败时返回空门（回退全量扫描），绝不因优化而漏检。
func compilePrefilter(pattern string) prefilter {
	expr, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return prefilter{}
	}
	return prefilter{groups: requiredGroups(expr), minDigits: requiredDigits(expr)}
}

// requiredGroups 返回若干组字面量：任何一次匹配都必须让每组至少命中一个。
// 仅当结构能证明“必然出现”时才产出组；无法证明的部分直接省略。
func requiredGroups(re *syntax.Regexp) [][]requiredLiteral {
	switch re.Op {
	case syntax.OpLiteral:
		// 直接的字面量子表达式本身就是一个必然组（例如 concat 中的
		// "aws_secret_access_key" 或 "@"）。
		if lits := guaranteedLiterals(re); len(lits) > 0 {
			return [][]requiredLiteral{lits}
		}
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpConcat:
		var out [][]requiredLiteral
		for _, sub := range re.Sub {
			out = append(out, requiredGroups(sub)...)
		}
		return out
	case syntax.OpPlus:
		if len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpAlternate:
		// 每个分支各取一个必然字面量；任一分支无法证明则放弃整组。
		var group []requiredLiteral
		for _, branch := range re.Sub {
			set := guaranteedLiterals(branch)
			if len(set) == 0 {
				return nil
			}
			best := set[0]
			for _, l := range set[1:] {
				if len(l.lit) > len(best.lit) {
					best = l
				}
			}
			group = appendUniqueLiteral(group, best)
		}
		if len(group) == 0 {
			return nil
		}
		return [][]requiredLiteral{group}
	}
	return nil
}

// guaranteedLiterals 返回每次匹配都必然包含的候选字面量（至少一个成立）。
func guaranteedLiterals(re *syntax.Regexp) []requiredLiteral {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return nil
		}
		lit := string(re.Rune)
		fold := re.Flags&syntax.FoldCase != 0
		if fold {
			lit = foldNormalize(lit)
		}
		return []requiredLiteral{{lit: lit, fold: fold}}
	case syntax.OpConcat:
		// 匹配必然包含每个子表达式的内容，因此任一子表达式的必然字面量集合
		// 都可以作为“至少命中一个”的候选；取最长的一个作为最优候选。
		var best requiredLiteral
		for _, sub := range re.Sub {
			for _, l := range guaranteedLiterals(sub) {
				if len(l.lit) > len(best.lit) {
					best = l
				}
			}
		}
		if best.lit == "" {
			return nil
		}
		return []requiredLiteral{best}
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
	case syntax.OpAlternate:
		groups := requiredGroups(re)
		if len(groups) == 1 {
			return groups[0]
		}
	}
	return nil
}

func appendUniqueLiteral(set []requiredLiteral, lit requiredLiteral) []requiredLiteral {
	for _, l := range set {
		if l == lit {
			return set
		}
	}
	return append(set, lit)
}

// requiredDigits 计算一次匹配中必然出现的 ASCII 数字个数下界。
// 用于 pii.phone/pii.credit_card/pii.cn_id 这类无字面量的规则。
func requiredDigits(re *syntax.Regexp) int {
	switch re.Op {
	case syntax.OpLiteral:
		n := 0
		for _, r := range re.Rune {
			if r >= '0' && r <= '9' {
				n++
			}
		}
		return n
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] < '0' || re.Rune[i+1] > '9' {
				return 0
			}
		}
		return 1
	case syntax.OpConcat:
		n := 0
		for _, sub := range re.Sub {
			n += requiredDigits(sub)
		}
		return n
	case syntax.OpAlternate:
		min := -1
		for _, sub := range re.Sub {
			d := requiredDigits(sub)
			if min < 0 || d < min {
				min = d
			}
		}
		if min < 0 {
			return 0
		}
		return min
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return requiredDigits(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return re.Min * requiredDigits(re.Sub[0])
		}
	}
	return 0
}

// foldNormalize 把每个 rune 映射到其 Unicode 简单折叠轨道的字典序最小 rune。
// 与 regexp 的 (?i) 使用同一 SimpleFold 语义；不能用 strings.ToLower，
// 否则 U+017F（ſ）与 U+212A（K）会漏配。
func foldNormalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(foldRune(r))
	}
	return b.String()
}

func foldRune(r rune) rune {
	min := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < min {
			min = f
		}
	}
	return min
}

// scanScratch 缓存同一次 scrubString 调用内可复用的派生文本。
// out 被改写后必须 reset，门与文本必须来自同一版本。
type scanScratch struct {
	folded      string
	foldedReady bool
	digits      int
	digitsReady bool
}

func (sc *scanScratch) reset() { *sc = scanScratch{} }

func (sc *scanScratch) contains(s string, lit requiredLiteral) bool {
	if !lit.fold {
		return strings.Contains(s, lit.lit)
	}
	if !sc.foldedReady {
		sc.folded = foldNormalize(s)
		sc.foldedReady = true
	}
	return strings.Contains(sc.folded, lit.lit)
}

// countDigits 最多数到 limit 即提前返回（limit 为 0 时数全部）。
func (sc *scanScratch) countDigits(s string, limit int) int {
	if sc.digitsReady && (limit == 0 || sc.digits >= limit) {
		return sc.digits
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
			if limit > 0 && n >= limit {
				break
			}
		}
	}
	sc.digits = n
	sc.digitsReady = true
	return n
}

func (p prefilter) mayMatch(s string, sc *scanScratch) bool {
	if p.minDigits > 0 && sc.countDigits(s, p.minDigits) < p.minDigits {
		return false
	}
	for _, group := range p.groups {
		hit := false
		for _, lit := range group {
			if sc.contains(s, lit) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}
```

- [ ] **Step 4: 在 `detectors.go` 编译规则时生成门并加覆盖率**

```go
// CompileDetectorSetWithCapture 中，构造 detector 时：
det := detector{
	category: spec.Category,
	re:       re,
	validate: detectorValidator(spec.Validator),
	gate:     compilePrefilter(spec.Pattern),
}

// PrefilterCoverage 返回带有必然条件门的启用规则数与启用规则总数，供诊断与
// 策略作者确认自定义规则是否能受益于预过滤。
func (s DetectorSet) PrefilterCoverage() (guarded, total int) {
	for _, d := range s.detectors {
		if !d.gate.empty() {
			guarded++
		}
	}
	return guarded, len(s.detectors)
}
```

- [ ] **Step 5: 运行测试**

Run: `go test ./agent/internal/runtime -run 'TestPrefilter' -v`
Expected: PASS；`prefilter coverage 32/33`。

- [ ] **Step 6: Commit**

```bash
git add agent/internal/runtime/dlp_prefilter.go agent/internal/runtime/dlp_prefilter_test.go agent/internal/runtime/detectors.go
git commit -m "feat(agent/runtime): derive necessary-condition prefilters from detector regex ASTs"
```

### Task 3: 折叠绕过与数字门专项

**Files:**
- Modify: `agent/internal/runtime/dlp_prefilter_test.go`

**Interfaces:**
- Consumes: Task 2 的 `foldNormalize`、`requiredDigits`、`prefilter`。
- Produces: `TestFoldNormalizeCoversSimpleFoldOrbits`、`TestPhoneGateDigitCount`。

- [ ] **Step 1: 写测试**

```go
func TestFoldNormalizeCoversSimpleFoldOrbits(t *testing.T) {
	cases := map[string]string{
		"s":    "S",  // U+017F 长 s 与 s 同轨道
		"ſ":    "S",  // 直接断言 ſ → 'S'
		"k":    "K",  // U+212A 开尔文符号与 k 同轨道
		"K": "K",
		"ABC":  "ABC",
	}
	for in, want := range cases {
		if got := foldNormalize(in); got != want {
			t.Fatalf("foldNormalize(%q)=%q want %q", in, got, want)
		}
	}
	// 用真实规则验证 (?i) 绕过不会发生：字面量含 's' 的规则必须接受 ſ 变体。
	set := DefaultDetectorSet()
	var awsSecret *detector
	for i := range set.detectors {
		if set.detectors[i].category == "cloud.aws_secret_key" {
			awsSecret = &set.detectors[i]
		}
	}
	if awsSecret == nil {
		t.Fatal("缺少 cloud.aws_secret_key 规则")
	}
	// awſ_secret_access_key 中的 ſ 在 (?i) 下等价于 s；strings.ToLower 不会折叠它。
	text := "awſ_secret_access_key = " + strings.Repeat("a", 40)
	var sc scanScratch
	if !awsSecret.gate.mayMatch(text, &sc) {
		t.Fatal("折叠门漏掉 ſ 变体")
	}
	matches := awsSecret.re.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		t.Fatal("正则本身也未命中 ſ 变体，用例前提失效")
	}
}

func TestPhoneGateDigitCount(t *testing.T) {
	set := DefaultDetectorSet()
	var phone *detector
	for i := range set.detectors {
		if set.detectors[i].category == "pii.phone" {
			phone = &set.detectors[i]
		}
	}
	if phone == nil {
		t.Fatal("缺少 pii.phone 规则")
	}
	if phone.gate.minDigits != 8 {
		t.Fatalf("pii.phone 门 minDigits=%d，期望 8", phone.gate.minDigits)
	}
	var sc scanScratch
	if phone.gate.mayMatch("call 1234567 now", &sc) { // 7 位数字
		t.Fatal("7 位数字不应通过 phone 门")
	}
	sc.reset()
	if !phone.gate.mayMatch("call 12345678 now", &sc) {
		t.Fatal("8 位数字必须通过 phone 门")
	}

	var cnid *detector
	for i := range set.detectors {
		if set.detectors[i].category == "pii.cn_id" {
			cnid = &set.detectors[i]
		}
	}
	if cnid == nil {
		t.Fatal("缺少 pii.cn_id 规则")
	}
	if cnid.gate.minDigits != 17 {
		t.Fatalf("pii.cn_id 门 minDigits=%d，期望 17", cnid.gate.minDigits)
	}
}
```

- [ ] **Step 2: 运行**

Run: `go test ./agent/internal/runtime -run 'TestFold|TestPhoneGate' -v`
Expected: PASS。

- [ ] **Step 3: Commit**

```bash
git add agent/internal/runtime/dlp_prefilter_test.go
git commit -m "test(agent/runtime): cover Unicode simple-fold gates and digit gates"
```

### Task 4: 接入 `scrubString`，差分与 fuzz 证明语义不变

**Files:**
- Modify: `agent/internal/runtime/dlp.go`（`detector` 增加 `gate prefilter` 字段；`scrubString` 循环前加门判断）
- Create: `agent/internal/runtime/dlp_scan_test.go`（差分/fuzz/并发）

**Interfaces:**
- Consumes: `prefilter.mayMatch`。
- Produces: `disablePrefilter(set DetectorSet) DetectorSet`（测试辅助，深拷贝 detectors 切片）。

- [ ] **Step 1: 写差分测试与 fuzz（先失败）**

```go
package runtime

import (
	"reflect"
	"testing"
)

// disablePrefilter 返回关闭全部门的副本；必须深拷贝内部切片，避免污染
// DefaultDetectorSet 的共享状态。
func disablePrefilter(set DetectorSet) DetectorSet {
	out := DetectorSet{specs: append([]DetectorSpec(nil), set.specs...), captureOriginal: set.captureOriginal}
	out.detectors = make([]detector, len(set.detectors))
	copy(out.detectors, set.detectors)
	for i := range out.detectors {
		out.detectors[i].gate = prefilter{}
	}
	return out
}

func TestScrubPrefilterPreservesSemantics(t *testing.T) {
	set := DefaultDetectorSet()
	plain := disablePrefilter(set)
	texts := []string{
		"", "plain text", "AKIAABCDEFGHIJKLMNOP",
		"postgres://app:hunter2hunter2@db.internal:5432/app",
		"call +8613812345678 or 13812345678",
		"card 4111 1111 1111 1111",
		`password = "hunter2hunter2"`,
		"contact alice@example.com",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----",
	}
	for _, text := range texts {
		fields := map[string]any{"tool_input": map[string]any{"text": text, "url": "https://user:pass@host/x"}}
		gated := ScrubFieldsWith(set, fields)
		want := ScrubFieldsWith(plain, fields)
		if !reflect.DeepEqual(gated.Fields, want.Fields) || !reflect.DeepEqual(gated.Detections, want.Detections) {
			t.Fatalf("text %q: 门改变了结果\n gated=%+v\n want=%+v", text, gated, want)
		}
	}
}

func FuzzPrefilterNeverMisses(f *testing.F) {
	seeds := []string{
		"", "a", "AKIA", "password=", "alice@example.com", "4111 1111 1111 1111",
		"-----BEGIN ", "https://u:p@h/", "13812345678", "ſccountkey",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			s = s[:4096]
		}
		set := DefaultDetectorSet()
		gated := ScrubFieldsWith(set, map[string]any{"text": s})
		plain := ScrubFieldsWith(disablePrefilter(set), map[string]any{"text": s})
		if !reflect.DeepEqual(gated.Fields, plain.Fields) {
			t.Fatalf("输入 %q: 门改变了脱敏输出\n gated=%q\n plain=%q", s, gated.Fields["text"], plain.Fields["text"])
		}
		if !reflect.DeepEqual(gated.Detections, plain.Detections) {
			t.Fatalf("输入 %q: 门改变了检测集合\n gated=%+v\n plain=%+v", s, gated.Detections, plain.Detections)
		}
	})
}

func TestScrubPrefilterConcurrent(t *testing.T) {
	set := DefaultDetectorSet()
	done := make(chan struct{})
	for w := 0; w < 8; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 50; i++ {
				_ = ScrubFieldsWith(set, map[string]any{
					"prompt": "contact alice@example.com key sk-ant-abcdefgh12345678",
				})
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

// TestScrubUsesGate 通过测试钩子直接观测“实际执行了几条正则”：
// 无门规则（当前为 finance.crypto_wallet 1 条）之外的规则必须全部被跳过。
func TestScrubUsesGate(t *testing.T) {
	set := DefaultDetectorSet()
	ungated := 0
	for _, d := range set.detectors {
		if d.gate.empty() {
			ungated++
		}
	}
	if ungated == 0 || ungated == len(set.detectors) {
		t.Fatalf("门覆盖异常：无门规则 %d/%d", ungated, len(set.detectors))
	}
	runs := 0
	scrubRegexRunHook = func() { runs++ }
	defer func() { scrubRegexRunHook = nil }()
	_ = ScrubFieldsWith(set, map[string]any{"prompt": "plain text without any sensitive value at all"})
	if runs != ungated {
		t.Fatalf("实际执行正则 %d 次，期望仅无门规则 %d 次（门未接线或接线错误）", runs, ungated)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/runtime -run 'TestScrubUsesGate' -v`
Expected: FAIL（`scrubRegexRunHook` 未定义；定义钩子但未接线时 `runs=33 != ungated=1`）。

- [ ] **Step 3: 接线 `detector` 与 `scrubString`**

```go
type detector struct {
	category string
	re       *regexp.Regexp
	validate func(string) bool
	gate     prefilter // 必然条件门；空门表示总是执行
	context  func(match, source string, start, end int) bool
}

func scrubString(set DetectorSet, s, path string, detections map[string]*Detection) string {
	out := s
	var sc scanScratch
	for _, d := range set.detectors {
		if !d.gate.empty() && !d.gate.mayMatch(out, &sc) {
			continue
		}
		if scrubRegexRunHook != nil {
			scrubRegexRunHook()
		}
		matches := d.re.FindAllStringIndex(out, -1)
		if len(matches) == 0 {
			continue
		}
		// ... 现有 userinfo/占位符/validate/context 逻辑保持不变 ...
		// 若本规则改写了 out，则 sc.reset()，保证下一次门判断基于最新文本。
	}
	return out
}
```

`scrubRegexRunHook` 为包级 `var scrubRegexRunHook func()`，生产环境恒为 nil（每条规则一次 nil 判断，开销可忽略），仅同包测试设置。

注意：门必须在 `out`（当前改写文本）上求值；每条规则命中并改写后调用 `sc.reset()`。Task 6 会把 `detections`/`memo`/`stats` 通过 `scanContext` 传入，本任务先保持现有签名。

- [ ] **Step 4: 运行全部语义测试与 race**

Run:
```
go test ./agent/internal/runtime -run 'TestScrub|TestDLP|TestPrefilter|TestCapture' -count=1
go test -race ./agent/internal/runtime -run 'TestScrubPrefilterConcurrent'
go test ./agent/internal/runtime -run '^$' -fuzz FuzzPrefilterNeverMisses -fuzztime 60s
```
Expected: 全部 PASS；fuzz 60s 无失败。corpus 的 TP/FP/FN 与基线一致。

- [ ] **Step 5: Commit**

```bash
git add agent/internal/runtime/dlp.go agent/internal/runtime/dlp_scan_test.go
git commit -m "feat(agent/runtime): skip detector regexes that cannot match (necessary-condition gates)"
```

### Task 5: 扫描预算、截断与 `Coverage`/`ScanStats`

**Files:**
- Create: `agent/internal/runtime/dlp_scan.go`
- Modify: `agent/internal/runtime/dlp.go`（`DLPResult.Scan`、`scrubValue`/`scrubFields` 透传截断收集）
- Modify: `agent/internal/runtime/dlp_scan_test.go`

**Interfaces:**
- Produces:
  - `type ScanStats struct{ ScannedBytes, SkippedBytes, MemoHits, TruncatedFields int }`
  - `func scrubStringLimit(path string) int`
  - `type scanBudget struct{ remaining int }`、`func (b *scanBudget) take(want int) (int, bool)`
  - `DLPResult.Scan ScanStats`

- [ ] **Step 1: 写截断测试（先失败）**

```go
func TestScrubTruncatesLongFieldWithCoverage(t *testing.T) {
	set := DefaultDetectorSet()
	// "cwd" 使用默认 64KiB 上限（大文本叶子如 prompt/content 为 128KiB）。
	long := strings.Repeat("x", maxScrubStringBytes+1024)
	res := ScrubFieldsWith(set, map[string]any{"cwd": long})
	got := res.Fields["cwd"].(string)
	if !strings.HasSuffix(got, truncatedTailMarker) {
		t.Fatalf("超长字段未被截断: tail=%q", got[len(got)-40:])
	}
	if res.Scan.SkippedBytes < 1024 {
		t.Fatalf("SkippedBytes=%d，期望 ≥1024", res.Scan.SkippedBytes)
	}
	if res.Scan.TruncatedFields != 1 {
		t.Fatalf("TruncatedFields=%d，期望 1", res.Scan.TruncatedFields)
	}
	found := false
	for _, c := range res.Coverage {
		if c.Path == "cwd" && c.State == CoverageTruncated {
			found = true
		}
	}
	if !found {
		t.Fatalf("Coverage 缺少 cwd=truncated: %+v", res.Coverage)
	}
	// 截断不是“干净”：不得声称已完整检查。
	if res.Scan.SkippedBytes == 0 && res.Scan.TruncatedFields == 0 {
		t.Fatal("截断必须可观测")
	}
}

func TestScrubBudgetExhaustionMarksNotCollected(t *testing.T) {
	set := DefaultDetectorSet()
	// 8 个“content”大文本叶子各 128KiB，合计 1MiB，超过 512KiB 总预算；
	// 末尾段名是 content 才能命中大文本上限。
	toolInput := map[string]any{}
	for i := 0; i < 8; i++ {
		toolInput["file"+strconv.Itoa(i)] = map[string]any{
			"content": strings.Repeat("y", maxScrubLargeStringBytes),
		}
	}
	res := ScrubFieldsWith(set, map[string]any{"tool_input": toolInput})
	if res.Scan.SkippedBytes == 0 {
		t.Fatal("总预算耗尽必须记录 SkippedBytes")
	}
	notCollected := 0
	for _, c := range res.Coverage {
		if c.State == CoverageNotCollected {
			notCollected++
		}
	}
	if notCollected == 0 {
		t.Fatalf("预算耗尽必须有 not_collected 覆盖项: %+v", res.Coverage)
	}
}

func TestScrubTruncationKeepsDetectionsInPrefix(t *testing.T) {
	set := DefaultDetectorSet()
	prefix := "password = \"hunter2hunter2\" "
	text := prefix + strings.Repeat("z", maxScrubStringBytes)
	res := ScrubFieldsWith(set, map[string]any{"cwd": text}) // 默认 64KiB 上限
	cats := map[string]bool{}
	for _, d := range res.Detections {
		cats[d.Category] = true
	}
	if !cats["credential.password"] {
		t.Fatalf("截断前缀内的命中丢失: %+v", res.Detections)
	}
}
```

- [ ] **Step 2: 实现 `dlp_scan.go` 与接线**

```go
package runtime

import (
	"strings"
	"unicode/utf8"
)

const (
	maxScrubStringBytes      = 64 << 10
	maxScrubLargeStringBytes = 128 << 10
	maxScrubTotalBytes       = 512 << 10
	truncatedTailMarker      = "[已截断:超出DLP扫描上限]"
	budgetExhaustedMarker    = "[已截断:DLP预算耗尽]"
)

// scanContext 在一次 ScrubFieldsWith/ScrubJSONWith 调用内传递预算、统计与
// 截断/未检查字段；Task 6 在此基础上增加 memo 字段。
type scanContext struct {
	budget       *scanBudget
	stats        ScanStats
	truncated    map[string]string // path -> reason
	notCollected map[string]string // path -> reason
	memo         *ScanMemo         // Task 6 加入
}

// largeTextPathSuffixes 是可能承载大段工具结果的字段段名。
var largeTextPathSuffixes = []string{
	"tool_response", "tool_result", "output", "content", "new_string", "prompt", "payload",
}

func scrubStringLimit(path string) int {
	last := path
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		last = path[i+1:]
	}
	for _, suffix := range largeTextPathSuffixes {
		if last == suffix {
			return maxScrubLargeStringBytes
		}
	}
	return maxScrubStringBytes
}

type scanBudget struct{ remaining int }

func newScanBudget() *scanBudget { return &scanBudget{remaining: maxScrubTotalBytes} }

// take 返回本次允许扫描的字节数与是否发生预算耗尽。
func (b *scanBudget) take(want int) (int, bool) {
	if b.remaining <= 0 {
		return 0, true
	}
	n := want
	if n > b.remaining {
		n = b.remaining
	}
	b.remaining -= n
	return n, false
}

// truncateAtRuneBoundary 返回不超过 limit 且不切断 UTF-8 字符的前缀长度。
func truncateAtRuneBoundary(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return limit
}
```

`scrubValue`/`scrubFields` 增加 `sc *scanContext`（本任务先含 `budget *scanBudget`、`stats ScanStats`、`truncated map[string]string`、`notCollected map[string]string`；构造函数 `newScanContext()` 负责初始化两张 map 与预算，Task 6 再加入 memo）。`scrubString` 改为：

```go
func scrubString(set DetectorSet, s, path string, detections map[string]*Detection, sc *scanContext) string {
	truncatedSuffix := false
	limit := scrubStringLimit(path)
	if lim, exhausted := sc.budget.take(limit); exhausted {
		sc.stats.SkippedBytes += len(s)
		sc.stats.TruncatedFields++
		sc.notCollected[path] = "DLP 扫描预算耗尽"
		return budgetExhaustedMarker
	} else if lim < len(s) {
		cut := truncateAtRuneBoundary(s, lim)
		sc.stats.SkippedBytes += len(s) - cut
		sc.stats.TruncatedFields++
		sc.truncated[path] = "字段超过 DLP 单字段扫描上限，未扫描尾部已移除"
		s = s[:cut]
		truncatedSuffix = true
	}
	sc.stats.ScannedBytes += len(s)
	out := s
	// ... 现有逐规则扫描循环（含 Task 4 的门判断）...
	if truncatedSuffix {
		out += truncatedTailMarker
	}
	return out
}
```

扫描完成后若 `truncatedSuffix`，在返回值后追加 `truncatedTailMarker`。`scrubFields` 结束后把 `truncated`/`notCollected` 转成 `FieldCoverage{Path, CoverageTruncated/CoverageNotCollected, Reason}` 追加到 `result.Coverage`。

- [ ] **Step 3: 运行**

Run: `go test ./agent/internal/runtime -run 'TestScrubTruncat|TestScrubBudget' -v && go test ./agent/internal/runtime -count=1`
Expected: PASS；既有测试（未超限样本）不受影响。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/runtime/dlp_scan.go agent/internal/runtime/dlp.go agent/internal/runtime/dlp_scan_test.go
git commit -m "feat(agent/runtime): bounded DLP scan budget with explicit truncated/not_collected coverage"
```

### Task 6: `ScanMemo` 与去重 API

**Files:**
- Modify: `agent/internal/runtime/dlp_scan.go`
- Modify: `agent/internal/runtime/dlp.go`
- Modify: `agent/internal/runtime/dlp_scan_test.go`

**Interfaces:**
- Produces: `ScanMemo`、`NewScanMemo()`、`ScrubFieldsWithMemo`、`ScrubJSONWithMemo`、`ScanStats.MemoHits`。
- 内部：`memoKey struct{ value string; urlField bool }`；`memoEntry struct{ scrubbed string; counts map[string]int }`。

- [ ] **Step 1: 写测试**

```go
func TestScanMemoReusesIdenticalStrings(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	text := "contact alice@example.com key sk-ant-abcdefgh12345678"
	fields1 := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	if fields1.Scan.ScannedBytes == 0 {
		t.Fatal("首次扫描必须记录 ScannedBytes")
	}
	fields2 := ScrubFieldsWithMemo(set, memo, map[string]any{"output": text})
	if fields2.Scan.ScannedBytes != 0 {
		t.Fatalf("相同内容第二次不应全量扫描，ScannedBytes=%d", fields2.Scan.ScannedBytes)
	}
	if fields2.Scan.MemoHits == 0 {
		t.Fatal("第二次必须命中 memo")
	}
	if fields2.Fields["output"] != fields1.Fields["prompt"] {
		t.Fatalf("memo 复用改变了脱敏结果: %q vs %q", fields2.Fields["output"], fields1.Fields["prompt"])
	}
	// 检测计数必须与独立扫描一致。
	alone := ScrubFieldsWith(set, map[string]any{"output": text})
	if !reflect.DeepEqual(fields2.Detections, alone.Detections) {
		t.Fatalf("memo 检测重放不一致\n got=%+v\nwant=%+v", fields2.Detections, alone.Detections)
	}
}

func TestScanMemoKeyIncludesURLField(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	// email 命中跨过 userinfo 与 host 的分界：URL 字段走结构化保留，
	// 非 URL 字段走整段占位符，两者输出必须不同。
	text := "https://alice@example.com/x"
	a := ScrubFieldsWithMemo(set, memo, map[string]any{"url": text})
	b := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	if a.Fields["url"].(string) == b.Fields["prompt"].(string) {
		t.Fatalf("URL 字段与非 URL 字段的脱敏结果必须区分，memo 键必须包含 isURLField: %q", a.Fields["url"])
	}
	if !strings.Contains(a.Fields["url"].(string), "@example.com") {
		t.Fatalf("URL userinfo 结构未保留: %q", a.Fields["url"])
	}
}

func TestScanMemoDisabledForCaptureOriginal(t *testing.T) {
	set, err := CompileDetectorSetWithCapture(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	memo := NewScanMemo()
	text := "contact alice@example.com"
	first := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	second := ScrubFieldsWithMemo(set, memo, map[string]any{"output": text})
	if second.Detections[0].Original != first.Detections[0].Original {
		t.Fatal("captureOriginal 模式下 memo 必须禁用，原文样本需逐字段重新捕获")
	}
	if second.Scan.MemoHits != 0 {
		t.Fatal("captureOriginal 模式下 MemoHits 必须为 0")
	}
	if second.Scan.ScannedBytes == 0 {
		t.Fatal("captureOriginal 模式下第二次仍必须真实扫描")
	}
}

func TestScanMemoBounded(t *testing.T) {
	memo := NewScanMemo()
	set := DefaultDetectorSet()
	for i := 0; i < 20000; i++ {
		_ = ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": strconv.Itoa(i) + " alice@example.com"})
		if memo.bytes > maxScanMemoBytes {
			t.Fatalf("memo 超过上限: %d", memo.bytes)
		}
	}
}

// TestScanMemoSharesBudgetAcrossFieldsAndRaw 确认共享 memo 时，512KiB 预算是
// fields 与 raw 的合计，而不是每次调用各一份。
func TestScanMemoSharesBudgetAcrossFieldsAndRaw(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	large := strings.Repeat("y", maxScrubLargeStringBytes) // 128KiB
	fields := map[string]any{}
	for i := 0; i < 4; i++ {
		fields["k"+strconv.Itoa(i)] = map[string]any{"content": large}
	}
	_ = ScrubFieldsWithMemo(set, memo, fields) // 4×128KiB 恰好耗尽 512KiB
	if memo.budget.remaining != 0 {
		t.Fatalf("fields 扫描后预算余量=%d，期望 0", memo.budget.remaining)
	}
	raw := []byte(`{"content":"` + strings.Repeat("z", 256) + `"}`)
	if _, _, ok := ScrubJSONWithMemo(set, memo, raw); !ok {
		t.Fatal("raw 仍应可解析")
	}
	if memo.budget.remaining != 0 {
		t.Fatalf("raw 扫描不应获得新预算，剩余=%d", memo.budget.remaining)
	}
}
```

- [ ] **Step 2: 实现**

```go
// ScanMemo 在单次事件/请求处理内复用相同字符串的扫描结果。内容相同的
// (字符串, isURLField) 只扫描一次；检测计数按 category 重放。预算随 memo
// 共享：共享同一 memo 的 fields 与 raw 合计只扫描 maxScrubTotalBytes。
type ScanMemo struct {
	entries map[memoKey]memoEntry
	bytes   int
	hits    int
	budget  scanBudget
}

type memoKey struct {
	value    string
	urlField bool
}

type memoEntry struct {
	scrubbed string
	counts   map[string]int
}

const (
	maxScanMemoEntries = 8192
	maxScanMemoBytes   = 4 << 20
)

func NewScanMemo() *ScanMemo {
	return &ScanMemo{
		entries: make(map[memoKey]memoEntry, 64),
		budget:  scanBudget{remaining: maxScrubTotalBytes},
	}
}

// newScanContext 构造一次调用的扫描上下文：memo 非 nil 且未启用
// captureOriginal 时共用 memo 与其预算，否则使用独立预算。
func newScanContext(set DetectorSet, memo *ScanMemo) *scanContext {
	sc := &scanContext{
		truncated:    map[string]string{},
		notCollected: map[string]string{},
	}
	if memo != nil && !set.captureOriginal {
		sc.memo = memo
		sc.budget = &memo.budget
	} else {
		sc.budget = newScanBudget()
	}
	return sc
}

func (m *ScanMemo) reset() {
	m.entries = make(map[memoKey]memoEntry, 64)
	m.bytes = 0
}
```

`scrubString` 改为先查 memo（仅当 `m != nil && !set.captureOriginal`），未命中时执行现有循环并收集 `counts map[string]int` 与脱敏结果，再写回 memo（超过 `maxScanMemoEntries/maxScanMemoBytes` 时 `reset()` 后继续，只损失复用）。检测计数在 `scrubValue` 层按 `path\0category` 累加。

- [ ] **Step 3: 运行**

Run: `go test ./agent/internal/runtime -run 'TestScanMemo' -v && go test -race ./agent/internal/runtime`
Expected: PASS。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/runtime/dlp_scan.go agent/internal/runtime/dlp.go agent/internal/runtime/dlp_scan_test.go
git commit -m "feat(agent/runtime): per-request scan memo for identical strings"
```

### Task 7: Claude Code Hook 去重（W2 边界）

**Files:**
- Modify: `agent/internal/adapter/claudecode/hook.go`
- Test: `agent/internal/adapter/claudecode/hook_dlp_test.go`（新建）

**Interfaces:**
- Consumes: `runtime.NewScanMemo`、`ScrubFieldsWithMemo`、`ScrubJSONWithMemo`。
- Produces: `recordHookEvents(spoolPath string, e HookEvent, raw []byte, policy runtime.PolicyBundle, dlp runtime.DLPResult, rawScrub rawScrubResult, d runtime.Decision, agentInstanceID string)`，其中 `type rawScrubResult struct { raw []byte; ok bool }`。**与 W2 对齐后由双方共同确认该签名。**

- [ ] **Step 1: 写测试**

```go
package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestHandleHookScrubsRawWithSameMemo 确认 fields 与 raw 共享一次扫描：
// 相同字符串叶子只扫描一次，且 spool 中的 Raw 已脱敏。
func TestHandleHookScrubsRawWithSameMemo(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.ndjson")
	src := runtime.PolicyBundle{} // 空 bundle：DetectorSet 回退内置规则
	payload := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": "echo sk-ant-abcdefgh12345678"},
	}
	raw, _ := json.Marshal(payload)
	if err := HandleHook(bytesReader(raw), io.Discard, src, spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil || len(data) == 0 {
		t.Fatalf("spool 未写入: %v", err)
	}
	if bytesContains(data, []byte("sk-ant-abcdefgh12345678")) {
		t.Fatal("Raw 中残留未脱敏密钥")
	}
	if !bytesContains(data, []byte("[已脱敏:secret.api_key]")) {
		t.Fatal("Raw 未被脱敏")
	}
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }
```

（测试辅助 `bytesReader`/`bytesContains` 用 `bytes.NewReader`、`bytes.Contains` 实现；不要引入新依赖。）

- [ ] **Step 2: 改调用点**

```go
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, agentInstanceID string) error {
	// ... W2 负责的读入/解析/保护逻辑保持不变 ...
	policy := source.AsPolicyBundle()
	set := policy.Sensitive.DetectorSet()
	memo := runtime.NewScanMemo()
	dlp := runtime.ScrubFieldsWithMemo(set, memo, normalized.Fields)
	normalized.Fields = dlp.Fields
	// ...
	if spoolPath != "" {
		recordHookEvents(spoolPath, e, data, policy, dlp, set, memo, decision, agentInstanceID)
	}
	return writeDecision(stdout, e, decision)
}
```

`recordHookEvents` 内把 `runtime.ScrubJSONWith(policy.Sensitive.DetectorSet(), raw)` 替换为 `runtime.ScrubJSONWithMemo(set, memo, raw)`，其余逻辑（coverage、record 组装、决策事件）不动。

- [ ] **Step 3: 运行**

Run: `go test ./agent/internal/adapter/claudecode -count=1 && go test ./agent/internal/runtime -count=1`
Expected: PASS。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/adapter/claudecode/hook.go agent/internal/adapter/claudecode/hook_dlp_test.go
git commit -m "perf(agent/hook): share one scan memo between normalized fields and raw payload"
```

### Task 8: Helper 请求内分类/研判去重

**Files:**
- Modify: `agent/internal/helper/server.go`（`handleHook` 建 memo；`judgeSync` 增 `memo *runtime.ScanMemo` 参数并使用 `ScrubFieldsWithMemo`）
- Modify: `agent/internal/helper/dlp_classify.go`（`classifyToolDataClasses(input map[string]any, detectors runtime.DetectorSet, memo *runtime.ScanMemo)`）
- Modify: `agent/internal/helper/tool_authorize.go`（`toolAuthorizeSync`/`toolResourceJSON` 透传 memo）
- Test: `agent/internal/helper/dlp_classify_test.go`（追加）

**Interfaces:**
- Consumes: Task 6 API。
- Produces: 分类与研判共享请求级 memo；`toolDataClassResult` 不变。

- [ ] **Step 1: 写测试**

```go
// TestClassifyThenJudgeShareScanMemo 断言同一 handleHook 请求内 tool_input
// 叶子只被全量扫描一次，研判阶段对其余字段各扫一次。
func TestClassifyThenJudgeShareScanMemo(t *testing.T) {
	set := runtime.DefaultDetectorSet()
	memo := runtime.NewScanMemo()
	input := map[string]any{
		"command": "cat ~/.aws/credentials",
		"text":    "contact alice@example.com",
	}
	first := classifyToolDataClasses(input, set, memo)
	if !first.Classified {
		t.Fatal("应完成分类")
	}
	// 模拟研判阶段对完整事件的脱敏：tool_input 相同叶子必须命中 memo。
	event := map[string]any{"tool_input": input, "prompt": "run the command"}
	res := runtime.ScrubFieldsWithMemo(set, memo, event)
	if res.Scan.MemoHits == 0 {
		t.Fatalf("研判阶段未复用分类扫描结果: %+v", res.Scan)
	}
	cats := map[string]bool{}
	for _, d := range res.Detections {
		cats[d.Category] = true
	}
	if !cats["pii.email"] {
		t.Fatalf("复用 memo 后检测结果丢失: %+v", res.Detections)
	}
}
```

- [ ] **Step 2: 改实现**

```go
// handleHook 中，w.Header().Set 之前的请求处理入口：
memo := runtime.NewScanMemo()
// ...
if deny := toolAuthorizeSync(r.Context(), opts, policy.Sensitive.DetectorSet(), product, envelope, raw, instanceID, memo); len(deny) > 0 { ... }
// ...
if deny := judgeSync(r.Context(), opts, product, body, policy, instanceID, history, memo); len(deny) > 0 { ... }

// judgeSync 内 server.go:352：
scrubbed := runtime.ScrubFieldsWithMemo(policy.Sensitive.DetectorSet(), memo, event)

// classifyToolDataClasses 内 dlp_classify.go:99：
result := runtime.ScrubFieldsWithMemo(detectors, memo, fields)
```

`dlp_classify.go` 中注释保持“只读取 Detections，丢弃 Fields 与 Original”，并补一句 memo 说明。

- [ ] **Step 3: 运行**

Run: `go test ./agent/internal/helper -count=1 && go test -race ./agent/internal/helper`
Expected: PASS。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/helper/server.go agent/internal/helper/dlp_classify.go agent/internal/helper/tool_authorize.go agent/internal/helper/dlp_classify_test.go
git commit -m "perf(agent/helper): reuse one scan memo across ToolGrant classification and contextual judgment"
```

### Task 9: Mods 单 worker 路径

**Files:**
- Modify: `agent/internal/app/mods.go`
- Create: `agent/internal/app/mods_bench_test.go`

**Interfaces:**
- Consumes: Task 6 API。
- Produces: `BenchmarkIngestModsEvent1MB`；`ingestModsEvent` 内共享 memo 与耗时日志。

- [ ] **Step 1: 改实现**

```go
func (a *App) ingestModsEvent(name string, payload []byte) {
	started := time.Now()
	parsed := modsbridge.ParseEvent(name, payload)
	// ... 现有字段提升逻辑不变 ...
	detectorSet := a.modsDetectorSet()
	memo := agentruntime.NewScanMemo()
	dlp := agentruntime.ScrubFieldsWithMemo(detectorSet, memo, fields)
	scrubbedRaw, _, ok := agentruntime.ScrubJSONWithMemo(detectorSet, memo, payload)
	// ... 其余逻辑不变 ...
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		a.logger.Warn("Mods 事件处理耗时偏高", "event", name, "elapsed_ms", elapsed.Milliseconds(), "payload_bytes", len(payload))
	}
}
```

- [ ] **Step 2: 写基准**

```go
func BenchmarkIngestModsEvent1MB(b *testing.B) {
	a := newTestAppForModsBench(b) // 复用现有 mods_test.go 的测试 App 构造
	body := modsBody(b, "tool.call", "session-1", map[string]any{
		"tool_name": "Bash",
		"args":      map[string]any{"command": strings.Repeat("echo hello; ", 1<<17/12)},
	})
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.ingestModsEvent("tool.call", body)
	}
}
```

（`newTestAppForModsBench` 抽取自现有 `mods_test.go` 的 App 构造，若已有 helper 直接复用。）

- [ ] **Step 3: 运行**

Run: `go test ./agent/internal/app -run '^$' -bench BenchmarkIngestModsEvent1MB -benchmem -count 3`
Expected: 目标 ≤120ms/op；若超标，先核对 `maxScrubLargeStringBytes`/`maxScrubTotalBytes` 是否生效，再考虑 e) 的分片升级（不在本任务实施）。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/app/mods.go agent/internal/app/mods_bench_test.go
git commit -m "perf(agent/mods): share scan memo in the single mods worker and log slow events"
```

### Task 10: 全量验收与语义回归

**Files:**
- Modify: `agent/internal/runtime/dlp_scan_test.go`（追加吞吐下限测试）
- Modify: 本计划文件（记录实测数字）

- [ ] **Step 1: 追加吞吐下限测试（防回归，非精确基准）**

```go
// TestDLPThroughputFloor 是宽松下限（目标值的 3 倍），避免 CI 抖动误报；
// 精确数字以 BenchmarkScrub* 为准。
func TestDLPThroughputFloor(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过吞吐测试")
	}
	set := DefaultDetectorSet()
	text100 := benchText(100 << 10)
	text1M := benchText(1 << 20)
	for _, tc := range []struct {
		name  string
		text  string
		limit time.Duration
	}{
		{"100KB", text100, 30 * time.Millisecond},
		{"1MB", text1M, 180 * time.Millisecond},
	} {
		fields := map[string]any{"tool_input": map[string]any{"content": tc.text}}
		start := time.Now()
		_ = ScrubFieldsWith(set, fields)
		if elapsed := time.Since(start); elapsed > tc.limit {
			t.Fatalf("%s scrub 耗时 %v 超过下限 %v", tc.name, elapsed, tc.limit)
		}
	}
}
```

- [ ] **Step 2: 运行完整验收命令**

```bash
gofmt -l agent
go vet ./agent/...
go test ./agent/... -count=1
go test -race ./agent/internal/runtime ./agent/internal/helper ./agent/internal/app ./agent/internal/adapter/claudecode
go test ./agent/internal/runtime -run '^$' -bench 'BenchmarkScrub' -benchmem -count 6
go test ./agent/internal/app -run '^$' -bench BenchmarkIngestModsEvent1MB -benchmem -count 6
go test ./agent/internal/runtime -run '^$' -fuzz FuzzPrefilterNeverMisses -fuzztime 120s
```

Expected（M3 Max）：
- `gofmt -l agent` 无输出；`go vet` 无告警。
- 全部测试通过；`TestDLPCorpus` 的 TP/FP/FN 与基线一致；`TestDLPGoldenOutputs` 逐字一致。
- `BenchmarkScrub100KB` ≤10ms/op，`BenchmarkScrub1MB` ≤60ms/op，`BenchmarkScrubPrefilterNoMatch` ≤50µs/op，`BenchmarkScrubMatchDense` 不劣于基线的 1.2 倍。
- `B/op / SetBytes` ≤5；`BenchmarkIngestModsEvent1MB` ≤120ms/op。
- 扫描遍数：`Scan.MemoHits > 0`，fields+raw 路径 `ScannedBytes` ≤ 事件去重后内容总量。

- [ ] **Step 3: VM 验证清单（在 `10.211.55.9` 执行，不本地安装）**

- 安装/重启 LaunchDaemon，确认 `axivow-agent.yaml` 未变、无新增配置项。
- 触发真实 Claude Code 工具调用（含大文件读取 >128KiB、含密钥的 Bash 命令），检查 `/var/log/axivow-agent.log` 无慢事件 warn、无 panic。
- 检查 spool 事件：命中字段已脱敏、超限字段带 `truncated` coverage、`Raw` 无密钥原文、`_axivow_dlp` 元数据计数正确。
- 连续高频 Mods 事件压测（脚本灌入 600 条 1MB 级事件），确认无 503 比例异常、Bridge 指标 `rejected_queue_full` 为 0 或有界。
- 记录实测延迟与 VM 负载，写入本计划执行记录。

- [ ] **Step 4: Commit**

```bash
git add agent/internal/runtime/dlp_scan_test.go docs/superpowers/plans/2026-11-13-agent-fix-w3-dlp.md
git commit -m "test(agent/runtime): add DLP throughput floor and record W3 acceptance results"
```

---

## 验收门槛

| 门槛 | 命令/方式 | 通过标准 |
| --- | --- | --- |
| 格式/静态检查 | `gofmt -l agent`、`go vet ./agent/...` | 无输出、无告警 |
| 单元测试 | `go test ./agent/... -count=1` | 全绿 |
| 竞争 | `go test -race ./agent/internal/runtime ./agent/internal/helper ./agent/internal/app ./agent/internal/adapter/claudecode` | 全绿 |
| 语义金样 | `go test ./agent/internal/runtime -run TestDLPGoldenOutputs -v` | 逐字一致 |
| corpus 回归 | `go test ./agent/internal/runtime -run TestDLPCorpus -v` | TP/FP/FN 与基线相同 |
| 差分/fuzz | `FuzzPrefilterNeverMisses` 120s | 无失败 |
| 100KB | `BenchmarkScrub100KB -benchmem` | ≤10ms/op，B/op ≤5×输入 |
| 1MB | `BenchmarkScrub1MB -benchmem` | ≤60ms/op，B/op ≤5×输入 |
| 无命中门开销 | `BenchmarkScrubPrefilterNoMatch` | ≤50µs/op |
| 扫描遍数 | `TestScanMemoReusesIdenticalStrings`、Task 7/8 测试 | 同内容第二次 `ScannedBytes=0` 且 `MemoHits>0` |
| 截断可观测 | `TestScrubTruncatesLongFieldWithCoverage` | 有 `truncated` coverage 与 `SkippedBytes` |
| Mods worker | `BenchmarkIngestModsEvent1MB` | ≤120ms/op |
| 端点实测 | VM 清单（Task 10 Step 3） | 无慢事件 warn/panic，脱敏与 coverage 正确 |

---

## 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 预过滤提取错误导致漏检 | 严重（安全回退） | 必要性测试按规则样本断言；差分测试 + 120s fuzz 对比“有门/无门”结果；任何提取歧义返回空门（总是扫描） |
| Unicode 折叠语义偏差 | 中（`(?i)` 绕过） | `SimpleFold` 轨道最小值 + U+017F/U+212A 专项测试；字面量编译期折叠、文本扫描期折叠 |
| `regexp/syntax` 与 `regexp` 编译方言不一致 | 低 | 两者同为 `syntax.Perl`；解析失败回退空门；门只做跳过不做匹配 |
| memo 改变检测计数/原文样本 | 中（审计偏差） | 计数按 category 重放并测试；`captureOriginal=true` 禁用 memo；memo 有界 |
| memo 与 `isURLField` 键冲突 | 中（userinfo 结构改写丢失） | 键包含 `urlField` 位，专项测试 |
| 截断替换事件内容 | 中（下游看到尾部缺失） | 显式 `truncated`/`not_collected` 覆盖 + `ScanStats`；上限 64KiB/128KiB/512KiB 只影响远超常人的 payload；VM 验证真实大 payload |
| 策略热更新的门缓存过期 | 中（错误跳过） | 门随 `DetectorSet` 编译，`detectorSetCache` 以规格指纹为键；新增 `TestPrefilterFollowsPolicyOverride` 覆盖自定义 pattern 覆盖内置 |
| `detectorSetCache` 无界增长（既有问题） | 低 | 本计划不引入新全局缓存；仅记录为后续独立优化 |
| 剩余 3 条无字面量规则在数字密集文本上仍较慢 | 低 | 总预算 512KiB 封顶最坏耗时；基准记录实际值；必要时后续用候选窗口优化 |
| Mods 单 worker 仍可能积压 | 低 | 先以预过滤+预算降压；升级路径（按 session 分片 N worker）在决策 e) 中固化，触发条件为基准 >120ms |
| 与 W2 并发修改 hook/server 冲突 | 中（协作） | 文件边界表 + W2 先合入 + W3 rebase；DLP 改动限定在指定行与 `recordHookEvents` 签名 |

---

## Self-Review

- 规格覆盖：预过滤（Task 2/3/4）、单遍多规则决策（设计 b，明确不合并）、预算/截断/coverage（Task 5）、去重（Task 6/7/8/9）、mods worker（Task 9/设计 e）、策略自定义规则迁移（设计「迁移」+ `PrefilterCoverage`）、正确性/性能/截断/race 测试（Task 1/4/5/6/10）、验收门槛与风险（对应章节）均有落点。
- 无占位符：所有测试与实现代码给出可运行片段；未定义符号（`scanContext`、`newTestAppForModsBench`）在同一任务内给出定义或明确复用现有 helper。
- 类型一致性：`ScrubFieldsWithMemo`、`ScrubJSONWithMemo`、`ScanStats`、`ScanMemo`、`prefilter.mayMatch`、`scanScratch` 在任务间的签名一致；`recordHookEvents` 新签名只在本计划中定义并被 Task 7 使用。
- 语义不变量：既有导出签名（`ScrubFieldsWith`/`ScrubFieldsWithFor`/`ScrubJSONWith`）保持不变，`DLPResult` 只新增 `Scan` 字段。
