# DeepSeek Harness 会话可观测性：实施交付记录

日期：2026-11-02。对应计划：`docs/superpowers/plans/2026-11-01-deepseek-harness-session-observability-implementation-plan.md`。
状态：**代码完成，合成测试通过；VM 与真实 Harness 未验证。**

## 1. 修改与新增文件

### 契约与文档

| 文件 | 变更 |
| --- | --- |
| `docs/architecture/deepseek-harness-adapter-hooks.md` | 新增四个生命周期事件；目录 12→16 项；新增 §4.1 bridge/v2；安装清单加入 `session.js`；未验证项补充 |
| `docs/architecture/deepseek-harness-session-observability.md` | 文末新增 §7 实施状态 |
| `docs/superpowers/plans/details/2026-11-01-deepseek-session-verification.md` | 分层诊断记录（多数层标未验证） |
| `agent/internal/adapter/deepseekharness/testdata/sessions/*.json` + `README.md` | 11 个合成夹具，标注 synthetic |

### 插件（JS）

| 文件 | 变更 |
| --- | --- |
| `agent/plugins/deepseek-harness/session.js` | 新增：Agent/Session WeakMap、pending/active/closed 上下文、run 规则、模糊归属标记、`annotate`（runtime_id + 单调 source_seq） |
| `agent/plugins/deepseek-harness/index.js` | v2 信封（event_id）；订阅 `agent/created`、`agent/disposed`、`agent/status`、`session/disposed`；规则决策按 run+call 键；工具结果按 run 上下文关联 |
| `agent/plugins/deepseek-harness/package.json` | 0.1.0 → 0.2.0；`files` 增加 `session.js` |
| `agent/plugins/deepseek-harness/embed.go` | 0.2.0；embed 增加 `session.js` |
| `agent/plugins/deepseek-harness/test/session.test.mjs` | 新增 10 项会话/run 测试 |
| `agent/plugins/deepseek-harness/test/plugin.test.mjs` | 复制全部模块；新增 v2 信封、生命周期共享 run、安装包完整性测试 |

### Agent（Go）

| 文件 | 变更 |
| --- | --- |
| `agent/internal/adapter/deepseekharness/bridge.go` | v1/v2 解析；v2 校验 event_id/run_id/source_seq；新事件目录 |
| `agent/internal/adapter/deepseekharness/event.go` | v2 身份、run、源时间、工具 ID（tool/result 取 `message.toolCallId`）、确定性策略 ID、缺会话缺口 |
| `agent/internal/adapter/deepseekharness/capabilities.go` | 安装完整性要求 `index.js` 与 `session.js` 同时存在 |
| `agent/internal/adapter/types.go` | `RuntimeEvent.SessionRunID` |
| `agent/internal/runtime/eventlog.go` | `EventRecord.SessionRunID`；读取只消费完整行（半行留待下轮） |
| `agent/internal/app/session_runs.go` | 新增：显式 run 优先、复合键回退 |
| `agent/internal/app/events.go` | 透传显式 run；离线记录保留 run |
| `agent/internal/runtime/catalog.go`、`dlp.go` | 目录与字段清单同步 |
| 测试 | `bridge_v2_test.go`、`fixture_test.go`、`pipeline_test.go`、`catalog_parity_test.go`、`eventlog_run_test.go`、`eventlog_partial_test.go`、`session_runs_test.go`；既有安装/能力测试补模块文件 |

### Backend（Go）

| 文件 | 变更 |
| --- | --- |
| `backend/internal/runtime/lifecycle_deepseekharness.go` | 新增：纯函数生命周期投影 |
| `backend/internal/runtime/spans_deepseekharness.go` | 新增：v2 run 分组、逻辑 Session 根、严格工具配对、实际结果状态 |
| `backend/internal/runtime/spans.go`、`traceprofile.go` | Profile v1/v2 选择；Span ID 作用域；Harness 严格配对 |
| `backend/internal/storage/postgres/runtime_ingest.go` | 新增：先去重再建会话、按复合键排序、Harness 投影、旧产品规则保留 |
| `backend/internal/storage/postgres/runtime.go` | 移除旧摄入实现；active/resumed 统计与筛选 |
| `backend/internal/transport/http/runtime.go` | SSE 每轮重读 Session |
| `backend/internal/dlp/policy.go` | 事件目录同步 |
| 测试 | 投影、span、摄入（含并发/重复/恢复/partial） |

### Frontend（TS）

| 文件 | 变更 |
| --- | --- |
| `frontend/src/pages/runtime/sessions/use-session-refresh.ts` | 新增：串行刷新调度器 + hook |
| `frontend/src/pages/runtime/sessions/use-session-refresh.test.ts` | 新增：假时钟 5 项 |
| `frontend/src/components/SessionTrace/SessionObservability.tsx` | 统一调度器；active/resumed SSE；元信息独立加载；刷新按钮 |
| `frontend/src/pages/runtime/sessions/index.tsx`、`terminal-detail/index.tsx` | 10 秒可见页刷新；错误保留旧数据；刷新按钮 |
| `frontend/src/pages/runtime/sessions/model.ts` | active+resumed 统计一致 |
| `frontend/src/components/SessionTrace/graph/buildGraph.ts` | scope=run 节点显示 Run |

## 2. v1 / v2 兼容结果

| 组合 | 结果 |
| --- | --- |
| v2 事件 → 新 Agent | 信封 ID 作为业务事件 ID；run 贯通 spool；工具结果带原生 ID |
| v1 事件 → 新 Agent | 可读；标 `v1`；不补造 run；不承诺重投去重 |
| v2 事件 → 旧 Agent/Backend | 未验证；旧端会把 v2 信封当未知 schema 记缺口（预期降级），本次未实机验证 |
| v1 历史 + v2 新旧混合 | Trace 按 v2 证据选择 Profile，单一会话不重复开区间；有单测覆盖 |

## 3. 实际运行的检查

| 命令 | 结果 |
| --- | --- |
| `go test ./agent/internal/adapter/deepseekharness -count=1` | 通过 |
| `go test ./agent/internal/app ./agent/internal/runtime -count=1` | 通过 |
| `go test ./agent/internal/integration -run DeepSeek -count=1` | 通过 |
| `go test ./backend/internal/runtime ./backend/internal/dlp -count=1` | 通过 |
| `go test ./backend/internal/storage/postgres -count=1`（本机测试库） | 通过 |
| `go test ./... -count=1` | **未全绿**：§7 列出的与本改动无关的失败；本次改动的包全部通过 |
| `go vet ./agent/... ./backend/...` | 通过 |
| `node --test agent/plugins/deepseek-harness/test/*.mjs` | 25 项通过 |
| 交叉编译 `windows/amd64`、`linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64` | 全部通过 |
| `npx vitest run`（frontend） | 6 文件 / 47 项通过 |
| `npm run build`（frontend） | 通过 |
| `npx biome lint <改动文件>` | 通过 |
| `npx antd lint ./src` | 5 条既有告警，均不在本次改动文件 |
| `npm run tsc` | 3 条既有错误（`AIInventory` 的 `address_class`，非本次改动） |

## 4. 合成证据

- 插件夹具 → `HandleHook` → spool：身份在重投时不变、源时间不变、工具结果按 `message.toolCallId` 配对、未知原生字段脱敏后保留。
- Backend 摄入：重复事件不推进 `ended_at`/run；结束先到保持结束；恢复产生新 run 并清空会话 `ended_at`；partial run 记录 reason=partial；并发批次无死锁、无跨会话。
- Trace：两个 run 的 `call-1` 各自闭合；不同 ID 不按同名回退；`tool_status=error` 显示 error；partial run 仍画出工具区间；run 节点挂在唯一逻辑 Session 根下。
- 前端：首次立即读、10 秒周期、SSE 触发合并、隐藏暂停/可见立即刷新、停止后丢弃迟到响应、失败保留旧数据。
- spool 读取只消费以换行结尾的完整行：并发 append 时半行留到下一轮，不会被当作解析失败永久丢弃（`eventlog_partial_test.go`）。

## 5. VM 表面矩阵（全部未验证）

| 表面 | 状态 |
| --- | --- |
| Web / CLI | 未验证 |
| headless / ACP / TS/Python SDK | 未验证 |
| Desktop | 未验证 |

没有专用 VM，也没有真实 Harness 安装。以上不能由合成测试推出。

## 6. 子 Agent 审计与处置

独立审计共报告 18 条（高 1 / 中 10 / 低 7）。处置如下。

### 已修复

| # | 级别 | 问题 | 处置 |
| --- | --- | --- | --- |
| 1 | 中 | 插件不写 `ctx.native_time`，Go 只读 ctx，导致真实链路源时间恒缺失 | 插件从持久事件的 `event.time/seq` 写入 ctx；新增测试 |
| 2 | 中 | `source_seq` 未被后端使用，同毫秒排序依赖随机 event_id | 投影与 Span 构建在同 run 内按 `source_seq` 排序；新增测试 |
| 3 | 中 | `session/disposed` 先到后，`agent/disposed` 会落到新 run 且 live 计数泄漏 | 上下文增加 `counted`；释放复用原 run；新增测试 |
| 4 | 中 | 有未归属生命周期证据时仍可能显示 ended | 全部 run 结束但 `LifecycleIncomplete` 时保持“结束未知”；新增测试 |
| 6 | 中 | v2 会话中无 run 的旧事件被整段丢弃 | 旧事件单独成 legacy 组、低置信度、挂逻辑根下；前端显示 Legacy；新增测试 |
| 7 | 中 | 起点有 ID、结果无 ID 时仍按同名 LIFO 闭合 | Harness 只允许“两端都无 ID”才同名回退；新增测试 |
| 8 | 高 | 超过 512 KiB 的 tool/result 丢失 `message.toolCallId/isError`，失败被显示成成功 | 截断信封保留 message 身份与 isError；新增测试 |
| 10 | 中 | `agent_sessions.cwd` 从未写入 | 投影取最近非空 cwd，SQL 只做非空补齐；新增测试 |
| 11 | 中 | 无 dispose 尾部 flush | 新增 effect 清理：卸载时尽力 flush 一次，受现有超时预算约束 |
| 12 | 低 | 隐藏页仍会因 SSE 触发请求；初始可见性未同步 | `sse` 触发在隐藏时忽略；挂载前同步 `document.hidden`；新增测试 |
| 13 | 低 | 列表页有数据时刷新失败静默 | 增加横幅提示，保留旧数据 |
| 14 | 低 | 插件覆盖缺口被重新生成随机 ID | v2 缺口沿用信封 ID 与 schema 版本 |
| 15 | 低 | 已落库的 `partial` reason 不会被纠正 | run reason 改为投影权威值 |
| 16 | 低 | 端点元信息随每 10 秒刷新重复请求 | 列表/终端页元信息单独加载一次 |
| 17 | 低 | `ended_at` 只保留最早结束事实 | 已改为按投影直接写（恢复后清回未知） |

### 保留为已知限度

| # | 级别 | 说明 |
| --- | --- | --- |
| 5 | 中 | “有开始、无结束”仍以 `status=active/resumed` + 空 `ended_at` 表达；页面文案为“未观测到结束”。不再额外写 incomplete 标记，避免把所有活会话都标成缺口 |
| 9 | 中 | 已补“未观测到结束”和“未实机验证”文案；empty/partial/legacy 的逐项文案未全量设计 |
| 18 | 低 | SSE“读取最新结束状态”无独立测试；`TestSourceEndTimePreserved` 由 `TestHarnessLifecycleProjectionPersists` 的 ended_at 断言覆盖 |

## 7. 未解决项

1. **与本次改动无关的既有失败**（工作区同时存在其他未提交改动，且多为 Windows 主机/Unix 路径假设）：`agent/internal/enrollment`（Windows 权限断言 0600 实际 0666）、`agent/internal/config`（`/opt/...` 在 Windows 不算绝对路径、Cline 用例的 YAML 路径）、`agent/internal/discovery/claudecode`、`agent/internal/integration` 的 Kilo/Cline 用例、`agent/internal/platform/windows` 的文件监听用例、`backend/internal/transport/http` 的 `TestParsePolicyKeepsLegacyRedactRejection`。以上均不在本次改动文件中。
2. **平台风险（需 VM）**：Windows LockFileEx 与无锁读的冲突；Linux systemd `ProtectHome=read-only` 导致用户 spool 截断失败（单元文件属于加固策略，未擅自放宽）；Windows 下 `os.Rename` 覆盖被打开文件可能 sharing violation；dsh 内嵌 Node 版本未知（插件要求 Node ≥18 才能走 helper）。已补 Windows `%APPDATA%\npm\dsh.cmd/.exe` 探测候选并有 Windows 测试，但 LocalSystem 服务环境仍需实机验证。
3. **计划中未做的部分**：A1–A10 实机验收、Desktop/SDK 等表面、断线重连的 `Last-Event-ID` 续传（当前从头重放）。
