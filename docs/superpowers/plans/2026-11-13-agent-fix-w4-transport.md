# Agent gRPC 控制流硬化（W4）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 Agent 的 gRPC 控制流满足四个硬不变量：任一时刻只有一个 goroutine 向流发送；接收循环只做 ACK 与投递；半开连接在 ≤ 3 个心跳周期内被发现并重连；令牌失效进入可恢复的明确终态，且退避在连接稳定后复位。

**Architecture:** 把 `transport.Client` 改造为“稳定对象 + 每流一次 Run”的结构：单一 sender goroutine 独占 `stream.Send`，接收循环只处理 ACK 并把 Policy/Command/UpgradeOffer 投递到三个有界 worker 队列（各自串行、去重、可取消）；`app.Run` 的重连循环抽成可测试的 `reconnectSupervisor`，退避带抖动并在稳定流后复位；身份通过 `identityHolder` 热更新，重新 enroll 后无需重启 daemon。gRPC 层启用 keepalive，并用“已发送未 ACK + 长时间无入站帧”的应用层看门狗兜底半开连接。

**Tech Stack:** Go 1.26（toolchain go1.26.10）、google.golang.org/grpc v1.84.0（已在 go.mod）、`google.golang.org/grpc/keepalive`、`google.golang.org/grpc/test/bufconn`、标准库 `log/slog`、`sync/atomic`。仅使用标准库与既有依赖，不新增第三方包。

**Spec:** 本任务书（W4：Agent gRPC 控制流硬化）。背景约束见根 `CLAUDE.md`、`agent/CLAUDE.md`、`docs/architecture/backend-stack.md`。问题清单与文件行号以本计划“背景证据”一节为准（已对照 2026-11-13 仓库源码核实）。

## Global Constraints

- Go 基线 1.26.10；根 `go.mod` 语言版本 `go 1.26.0`，`toolchain go1.26.10`；不升级/不新增 Go 依赖。
- 配置只来自显式 YAML；禁止环境变量、dotenv、`${VAR}` 插值；本计划**不新增配置字段**（keepalive、队列容量、超时均为代码常量，注释说明取值依据）。
- 禁止 `git worktree`；所有改动在当前工作目录完成；禁止使用 sed 修改文件。
- 代码必须 `gofmt`；验证命令：`go vet ./agent/...`、`go test ./agent/...`、`go test -race ./agent/internal/transport/... ./agent/internal/app/...`、`go build ./agent/cmd/axivow-agent`。
- 用户可见日志/文案中文；协议字段、枚举、代码标识符保持英文。
- **不改协议**：不修改 `api/proto/`、`api/gen/`、`backend/`；命令确认时序变化只列“需 Backend 契约负责人确认项”，不在本计划落地。
- **W1（spool）契约（最终版，2026-11-13，覆盖此前 Pending 描述）**：W1 负责 `agent/internal/spool/*`（分段日志 `seg-<firstSeq>.log`、按 ACK 游标整段删除）、`client.go` 的 `Enqueue` 与 ACK 调用点、以及新增的 `agent/internal/transport/ack.go`（`handleAck`）。W4 必须遵守：
  - `flush` 必须使用 `ReadBatch(after uint64, maxCount int, maxBytes int) ([]Event, uint64, error)`，传入剩余字节预算（默认 `maxEventBatchBytes = 1MiB`），按返回的 `nextAfter` 推进游标；单条事件超过预算时仍会返回 1 条，不得假设预算严格成立。不再使用 `Pending`。
  - `Retire(seq uint64, reason string) error`：遇到不可反序列化的记录时调用（`reason = "unmarshal_failed"`）并计入缺口，不得静默推进游标；回收失败要限频告警。
  - `Ack(through uint64) error`：越界返回 `ErrAckOutOfRange`（W1 内部已夹取并计数）；`recvLoop` 只调用 `c.handleAck(msg)`，由它负责日志与状态上报，W4 不得直接调用 `spool.Ack`。
  - `Stats() spool.Stats`（字段含 `WriteFailed/CorruptRetired/Dropped/Depth/Unclean`）；`Client.Dropped()` 改写为读 `Stats()`，心跳 `SpoolDepth` 读 `Stats().Depth`。
  - `Enqueue` 的 `AppendFunc` 改为返回 `(Event, error)`：写失败由 W1 限频记日志并经心跳/覆盖缺口上报，不得吞掉；W4 的覆盖事件上报复用同一 `Enqueue` 通道。
  - `Run` 的退出路径**不新增**对 spool 的 `Close` 调用（由 app 生命周期统一负责）；未 Close 时重连属设计允许。
  - 合并方式：W1 只改 `Enqueue` 与 ACK 调用点（`ack.go`），`Run/sender/recvLoop/flush/outbox` 归 W4；双方合并时保留彼此片段，禁止整文件重写 `client.go`。
- **不改 W5 范围**：`agent/internal/app/model_egress.go` 与 `app.Run` 中的 `applyEgress`/`restoreEgress` defer 保持原样；W4 只把 `applyPolicy` 移出接收循环并把 `context` 传给它，egress 应用逻辑与 20s 预算归 W5。
- 单文件聚焦，超过约 500 行必须拆分；新逻辑放独立文件。
- 测试与代码同目录、真实可运行；本计划只做单元测试（bufconn 假服务端），不涉及端点安装（遵守 `CLAUDE.md` 的 VM 约束）。
- 不得声称未运行的验证结果；每个任务完成以对应命令输出为准。

---

## 背景证据（2026-11-13 源码核实）

| # | 问题 | 证据 |
| --- | --- | --- |
| 1 | 同一流并发 Send（P1） | `client.go:283-337` `recvLoop` 处理 UpgradeOffer/Command 后直接 `stream.Send`；`client.go:340-381` `sendLoop` 同时 `stream.Send`（心跳/outbox/flush）。grpc-go 同一 stream 不允许并发 Send。仓库后端已有串行化实现可参照：`backend/internal/transport/agentgrpc/connect.go:16-43` `sendQueue`。 |
| 2 | 接收循环同步执行重活 | 策略：`app/policy.go:13-34` → `app/model_egress.go:90-107`（`modelEgressApplyTimeout = 20s`，model_egress.go:18）；升级：`app/upgrade.go:26-101`（`io.ReadAll` 下载 ≤ `update.MaxArtifactBytes` 到内存 + 写盘 + 重启）；命令：`app/commands.go:157-269`（uninstall 清理多 home）、`app/killswitch.go:417-425`（kill endpoint）。期间 ACK 停摆、spool 堆积。 |
| 3 | 无 keepalive / 读超时 | `app/app.go:304-314` `grpc.NewClient` 只设消息大小；`recvLoop` 的 `Recv` 无 deadline；唯一活性信号是 30s 单向心跳（backend 不回包：`backend/internal/transport/agentgrpc/heartbeat.go:13-29` 仅落库）。Backend gRPC Server 未设 keepalive enforcement：`backend/internal/app/api.go:552` 裸 `grpc.NewServer(grpcOpts...)`。默认 `EnforcementPolicy{MinTime: 5m, PermitWithoutStream: false}`，客户端 30s ping 会被 `GOAWAY(ENHANCE_YOUR_CALM)`。 |
| 4 | 退避成功后不重置 | `app/app.go:254-273`：`backoff` 单调翻倍到 60s，重连成功不清零。 |
| 5 | Unauthenticated 用旧令牌无限重试 | `app/app.go:260-261` 只提示重新 enroll；身份只在 `app/app.go:176-200` 启动时读一次；运行中重新 enroll 后 daemon 仍用旧 token 与旧 installation_id。 |
| 6 | 能力变化不上报 | `SendCapabilities`（client.go:137-144）无调用方；`SetCapabilities` 只在 `app/app.go:244` 调用一次，建流时随 Hello 后镜像一次（client.go:234-240）。`discoveryLoop`（`app/discovery.go:32-47`）每轮发现后不重报能力。 |
| 7 | 重连重叠 | `Run` 收到第一个循环错误即返回（client.go:262-279），另一个循环（尤其 `sendLoop`）仍持有旧 stream 最多一个心跳周期，并与新 `sendLoop` 共享 `wake`/`outbox`（client.go:186-191、340-381），可能吞掉新一代连接的唤醒信号。 |
| 8 | ACK 语义 | Backend 按批次取 max-seq ACK（`backend/internal/transport/agentgrpc/events.go:15-69`，`AcknowledgedThroughSequence = max(seq)`）；agent 注释假设连续。`flush` 跳过不可解析事件并推进本地 `sent`（client.go:405-415），若跳过的是尾部事件则永远收不到 ACK（batch 为空时不发送，client.go:426-428）。W1 最终契约：`flush` 用 `ReadBatch` 按字节预算取批并按 `nextAfter` 推进；损坏记录用 `Retire(seq, reason)` 显式回收；ACK 统一走 `handleAck`（越界返回 `ErrAckOutOfRange`），W4 不得自行推进 spool 游标。 |

---

## 设计决策

### a) 单发送器：统一 outbox + 专用 sender goroutine（推荐）

**备选：**
1. `sync.Mutex` 包住所有 `stream.Send`（后端 `sendQueue` 方案）。改动最小，但 Send 因 HTTP/2 流控阻塞时会持有锁，其他发送方（含 ACK 之后的少量结果帧）全部排队；且调用点分散在 recv/send 两处，回归风险靠自觉。
2. 独立 sender goroutine 只消费一个统一 outbox channel（推荐）。结构上保证“任何时刻只有一个 goroutine 调用 Send”，发送点收敛到一处，便于统一日志、计数、错误收敛与测试注入（`serialGuardedStream`）。
3. 双 queue + mutex：复杂度等同方案 1，无额外收益。

**推荐方案 2 的具体形态：**
- 合并现有 `outbox`（快照/能力/升级结果/egress 报告）和 `sendLoop` 的心跳/flush 于一个 sender goroutine：每轮先非阻塞排空 `outbox`（控制结果优先），再阻塞 `select {ctx, outbox, wake, heartbeat}`。
- 发送入口只有两个：`streamRun.send()`（sender goroutine 与建流引导代码在**起 goroutine 之前**调用，仍是单线程）。
- `recvLoop` 不再直接 Send：命令/升级结果由 worker 通过 `enqueueFrame` 进入 outbox（`outboxCapacity = 64`，阻塞直到有空位或 worker ctx 取消）。
- **关闭与重连排空**：每条流结束由 `Run` 取消该流 ctx 并 `CloseSend`，`wg.Wait()` 等 recv/sender 全部退出后才返回（消除问题 7）。新流建立时执行：
  - `purgeVolatileOutbox()`：丢弃上一代遗留的易失帧（`AssetSnapshot`、`Capabilities`、`EgressReport`），保留控制结果帧（`ActionResult`、`UpgradeResult`，幂等重投，由本地 journal/后端 command_id 去重兜底）；`OnConnect` 会重新入队快照，避免双份。
  - `drainWake()`：清空陈旧唤醒，新流从 `spool.LastAcked()` 重新 flush。不变量：volatile 帧绝不跨流；控制结果帧允许且只允许跨流一次（at-least-once）。

### b) 接收循环解耦：三个有界队列 + 独立 worker（推荐）

**备选：**
1. 单个通用 worker 池（N 并发）：策略必须串行（后到覆盖）、升级必须单飞、命令串行才能保证 journal 的“查-执行-记”原子性；混在一个池里要么全串行（等于没并发），要么逐类加锁，复杂度更高。
2. 三类专用 worker（推荐）：职责与并发语义各自明确。
3. “每个消息起一个 goroutine”：无上限，违反有界性，排除。

**推荐方案 2：**

| 队列 | 容量 | 并发 | 去重/合并 | 超时 |
| --- | --- | --- | --- | --- |
| `policyQ` | 1 | 1 | 新快照覆盖未执行的旧快照（日志记一次合并） | `policyApplyTimeout = 30s`（ctx 传入 `OnPolicy`；egress 的 20s 预算是其子操作，归 W5） |
| `commandQ` | 32 | 1 | 按 `CommandId` in-flight 去重（执行完成后移除；重复命令由 journal 返回历史结果） | 无强制取消（OS 进程操作不可中断），超过 30s 记 `Warn` 日志 |
| `upgradeQ` | 1 | 1 | 单飞：任一 offer 执行期间收到的新 offer 立即回 `FAILED/OFFERED` 结果（Reason “已有升级任务在执行”），不排队 | `upgradeApplyTimeout = 10min`，且不晚于 offer `DeadlineUnixNano` |

- worker 随 `Client.Start(ctx)` 启动一次，生命周期绑定 daemon ctx（**不是**流 ctx）：流断开不中断正在执行的 kill/uninstall 副作用；结果帧留在 outbox 等下一流发送。
- **必须同步的操作及确认方式**：Kill Switch 的“已收到”由命令结果帧本身承担，但结果不再是 recvLoop 内联发送，而是 worker 完成后经 sender 发出。为了让 Backend 不因结果延迟而重复下发，agent 侧保证：命令一经投递即执行（不被流断开取消），执行完的结果帧跨流保留直至发出；ACK 流不受影响（recvLoop 只调用 W1 的 `handleAck`）。这一点改变“结果与命令同流、紧邻返回”的既有假设，列入 Backend 确认项（见“迁移与兼容”）。
- 能力变化上报（问题 6）：`Client.SendCapabilities` 入 outbox；`app.discoveryLoop` 每轮发现后计算能力指纹，变化才调用，重复指纹不上报。

### c) 连接活性：keepalive + 应用层看门狗（推荐）

**备选：**
1. 仅 gRPC keepalive：能发现死 TCP，但 Backend 默认 enforcement 会拒绝 30s ping（问题 3 证据），必须后端先放宽。
2. 仅应用层心跳+看门狗：Backend 不回 heartbeat，空闲连接无法观察到入站流量；需要协议加“心跳回执”，改动协议，排除。
3. keepalive + 应用层兜底（推荐）：keepalive 负责传输层半开；应用层负责“能发不能收”（如 Backend 进程假死但 TCP 还在）且仅在有“已发送未 ACK 事件”时武装，避免空闲误判。

**推荐参数（代码常量，无配置）：**
- `keepalive.ClientParameters{Time: max(10s, heartbeat), Timeout: 10s, PermitWithoutStream: true}`；默认 heartbeat 30s → 死对端约 40s 内由 gRPC 关闭流并返回 `Unavailable`。
- 应用看门狗（sender 心跳 tick 时检查）：当 `lastSentEvents > spool.LastAcked()`（存在已发未确认事件）且 `time.Since(lastRecv) > 2*heartbeat` 时返回 `ErrStreamStalled`，触发重连。检测上界 = 3 个心跳周期（90s @30s）。
- 重连触发条件：`recvLoop`/sender 任一返回错误、`ctx` 取消、`ErrStreamStalled`、或流上下文结束。

**前置依赖（阻塞项）：** Backend 必须把 `backend/internal/app/api.go:552` 的 `grpc.NewServer` 加上 `grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true})`。未合入前发布的 Agent 构建会在 30s ping 时被 `GOAWAY`，退化为频繁重连（受退避约束但违背目标）。该改动归 Backend 负责人，本计划只记录为发布门禁。

### d) 退避状态机：supervisor + full jitter + 稳定复位（推荐）

**备选：**
1. 保留 app.Run 内联循环并局部打补丁：难测试（依赖完整 App），排除。
2. 抽 `reconnectSupervisor` + `reconnectBackoff`（推荐）：纯函数式注入 `run/reload/sleep/now/rand`，单测无需网络。

**状态机：**
```
IDLE ──Run失败──▶ BACKOFF(1s, ×2, cap 60s, full jitter ∈ [cur/2, cur))
BACKOFF ──sleep结束──▶ Run
Run存活 ≥ stableStreamAfter(60s) ──▶ 失败时先 Reset()，下一次等待从 [0.5s,1s)
Unauthenticated/PermissionDenied ──▶ AUTH_DEGRADED：status=degraded，重读身份；
     身份变化 → Reset() 并立即重试；未变化 → 固定 30s 重试，日志按状态迁移限流（10min/条）
ctx.Done ──▶ 返回 nil
```
- Unauthenticated **不退出进程**：改为 `setStatus("degraded")` + 周期性（30s）重读身份文件（stat + `validateIdentity`），re-enroll 后 ≤30s 生效；日志只在状态迁移时记录，持续失败每 10 分钟一条。退出由系统服务管理器负责的场景（例如身份目录不可读）不在此列。

### e) ACK 契约：对齐 W1 最终版（`ReadBatch` + 单记录 `Retire(seq, reason)` + `handleAck`）

**契约来源（W1 最终版）：**
- `flush` 使用 `ReadBatch(after, maxCount, maxBytes)`，按 `nextAfter` 推进游标；单条超预算记录独立返回，预算不严格成立；不再使用 `Pending`。
- 不可解析记录调用 `Retire(seq, "unmarshal_failed")`，计入缺口；游标可随 `nextAfter` 前进（该序号已被显式退休，不属于静默跳过）；回收失败限频告警。
- `recvLoop` 只调用 `handleAck`（W1：越界 ACK 夹取到 `nextSeq-1` 并返回/计数 `ErrAckOutOfRange`），W4 负责日志与状态呈现；不直接调用 `spool.Ack`。
- `Stats()` 提供 `WriteFailed/CorruptRetired/Dropped/Depth/Unclean`；心跳与 `Client.Dropped()` 读它。
- `Enqueue` 的 `AppendFunc` 返回 `(Event, error)`；写失败由 W1 限频日志 + 缺口上报，W4 不吞错（覆盖事件通过同一 `Enqueue` 入队）。

**W4 的 `flush` 设计：**
1. `after = max(after, spool.LastAcked())`；循环调用 `ReadBatch(cursor, maxEventBatchCount-len(batch), budget)`，`cursor = nextAfter`。
2. 每条记录：`proto.Unmarshal` 失败 → `Retire(ev.Sequence, "unmarshal_failed")`（失败则 `Warn` 限频）+ `noteSkipped(seq)`，**不放入批次、不把该序号伪装成“已发送”**；正常记录放入批次并扣减 `budget`。
3. 单条事件的 `proto.Size` 超过剩余预算时仍放入批次（与 W1“超预算仍返回 1 条”一致，gRPC 上限 8MiB 兜底）；批次条数上限 `maxEventBatchCount`。
4. 批次为空且本轮发生了 `Retire`（`cursor > after`）→ 返回 `more=true`，sender 立即再读一轮，避免逐条损坏记录各占一次 wake；批次为空且无退休 → `more=false`，等待 ACK 的 `signal()`。
5. 批次非空 → 发送一次；`more = len(events)==requested || budget<=0 || retired>0`；返回值游标为 `cursor`（只在退休或成功发送后推进，二者都是显式行为）。
6. 覆盖事件上报：`noteSkipped` 累计序号，`recordSkipped` 按 `skipReportWindow = 1min` 限流生成一条 `NativeEventName = "spool.skipped"` 的 `RuntimeEvent`（`FieldCoverage.Path = "spool.event"`），经 `Enqueue` 入 spool；不改 proto。
7. `handleAck` 返回/记录 `ErrAckOutOfRange` 时，recvLoop 记 `Warn`（限频）并继续；不中断流。

---

## 文件结构

**修改：**

| 文件 | 职责变化 |
| --- | --- |
| `agent/internal/transport/client.go` | `Client` 结构（新增 worker 队列、`newStream` 测试缝、liveness 原子量）、`Start`、`Run`（每流一次、等待双循环退出、purge/drain）、`SetInstallationID`、`SendCapabilities` 语义、`NewBearerCredentialsFunc`、`Dropped()` 改读 `Stats()`；`Enqueue` 与 ACK 调用点归 W1，合并时保留双方片段（禁止整文件重写） |
| `agent/internal/transport/ack.go`（W1 负责） | `handleAck`：max-seq 夹取到 `nextSeq-1`、越界计数与告警；W4 的 `recvLoop` 只调用它 |
| `agent/internal/transport/sender.go`（新建） | sender goroutine、`streamRun`、心跳、flush 调用、`purgeVolatileOutbox`、`drainWake`、看门狗 |
| `agent/internal/transport/receiver.go`（新建） | `recvLoop`（仅 ACK + 投递）、三个 worker、去重/合并、`enqueueFrame`、`recordSkipped` |
| `agent/internal/app/reconnect.go`（新建） | `reconnectSupervisor`、`reconnectBackoff`、状态迁移限流日志 |
| `agent/internal/app/identity.go`（新建） | `identityHolder`（加载/热更新/token 源） |
| `agent/internal/app/app.go` | `Run` 改用 supervisor + holder；`dial` 增加 keepalive 与 token 函数凭证；`OnConnect` 包装（status ok）；`reportCapabilities` 首次调用 |
| `agent/internal/app/policy.go` | `applyPolicy(ctx, ...)` 签名；验证/解析/保存/缓存 detector 不变；egress 调用原样（W5） |
| `agent/internal/app/upgrade.go` | `handleUpgradeOffer(ctx, ...)`；HTTP 用 `http.NewRequestWithContext`；下载逻辑与重启语义不变 |
| `agent/internal/app/commands.go` | 仅补慢命令耗时日志；`handleCommand` 签名与 journal 语义不变（worker 串行保证） |
| `agent/internal/app/snapshots.go` | `resendSnapshots` 保持；新增 `reportCapabilities` 或在 `discovery.go` 调用（见任务 10） |
| `agent/internal/app/session_risk.go` | poller 改用 `identityHolder.Token` 作为 token 源（每轮 poll 取当前值） |
| `agent/internal/app/discovery.go` | 每轮发现后比较能力指纹，变化才 `SendCapabilities` |

**新建测试：** `agent/internal/transport/sender_test.go`、`agent/internal/transport/receiver_test.go`、`agent/internal/app/reconnect_test.go`、`agent/internal/app/identity_test.go`；**扩展：** `agent/internal/transport/client_test.go`、`agent/internal/transport/flush_test.go`。

**明确不动：** `agent/internal/spool/*`（W1：分段日志、`ReadBatch/Retire/Ack/Stats/Close`）、`agent/internal/transport/ack.go`（W1）、`agent/internal/app/model_egress.go` 与 `app.Run` 的 egress defer（W5）、`api/*`、`backend/*`。

**与 W1 的合并规则：** `client.go` 双方都改。W1 的片段：`Enqueue`（`AppendFunc` 返回 `(Event, error)`）、`recvLoop` 中 ACK 分支改为 `c.handleAck(...)`、新增 `ack.go`；W4 的片段：`Client` 字段、`Start/Run`、`openStream`、`SetInstallationID`、`NewBearerCredentialsFunc`、`flush`（ReadBatch）、`Dropped()/SpoolStats()`。合并时逐段保留，不整文件覆盖；`spool.Queue` 接口变更后，两侧测试 fake（`staticQueue`、`readBatchQueue` 等）都要补 `ReadBatch/Retire(seq, reason)/Ack error/Stats/Close` 与新 `AppendFunc` 签名，由先合入者补齐、后者 rebase 验证。

---

## 任务清单

### Task 1: 单一发送器（sender goroutine + 统一 outbox）

**Files:**
- Modify: `agent/internal/transport/client.go`
- Create: `agent/internal/transport/sender.go`
- Test: `agent/internal/transport/sender_test.go`

**Interfaces:**
- Consumes: `spool.Queue`（W1 最终契约：`ReadBatch`/`LastAcked`/`Retire(seq, reason)`/`Stats`；ACK 一律经 `handleAck`，W4 不调用 `spool.Ack`）、`agentv1.AgentControlService_ConnectClient`。
- Produces:
  - `func (c *Client) Start(ctx context.Context)`（幂等，启动 worker；本任务先启动空 worker，任务 3 填充）
  - `func (c *Client) Run(ctx context.Context) error`（跑完一个流后返回；本任务先不等待双循环，任务 2 补齐——为保证中间态可测试，本任务完成时 sender 已独占 Send）
  - `type streamRun struct { stream agentv1.AgentControlService_ConnectClient; gen uint64 }`，`func (s *streamRun) send(msg *agentv1.AgentMessage) error`
  - 常量：`outboxCapacity = 64`
  - 测试缝：`Client.newStream func(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error)`，默认走 `agentv1.NewAgentControlServiceClient(c.conn).Connect`

- [ ] **Step 1: 写并发发送回归测试**

`agent/internal/transport/sender_test.go`：

```go
package transport

import (
	"context"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// serialGuardedStream 记录同一流的并发 Send；任何并发都置 violated。
type serialGuardedStream struct {
	agentv1.AgentControlService_ConnectClient
	inSend   atomic.Int32
	violated atomic.Bool
}

func (s *serialGuardedStream) Send(m *agentv1.AgentMessage) error {
	if s.inSend.Add(1) != 1 {
		s.violated.Store(true)
	}
	defer s.inSend.Add(-1)
	time.Sleep(200 * time.Microsecond) // 放大竞争窗口，-race 下更易暴露
	return s.AgentControlService_ConnectClient.Send(m)
}

// floodServer 高频下发命令并回 ACK，制造 recv/send 双向压力。
type floodServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotEvents atomic.Int64
}

func (s *floodServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil { // Hello
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	go func() {
		for {
			err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
				Command: &agentv1.ControlCommand{
					CommandId:  "cmd-flood",
					Nonce:      "n",
					TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT,
					TargetId:   "ep-1",
					Action:     agentv1.ControlAction_CONTROL_ACTION_SCAN,
				},
			}})
			if err != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if batch := msg.GetEvents(); batch != nil {
			s.gotEvents.Add(int64(len(batch.Events)))
			var max uint64
			for _, e := range batch.Events {
				if e.Sequence > max {
					max = e.Sequence
				}
			}
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
			}}); err != nil {
				return err
			}
		}
	}
}

func startFloodServer(t *testing.T) (*floodServer, *grpc.ClientConn) {
	t.Helper()
	srv := &floodServer{}
	gs := grpc.NewServer()
	agentv1.RegisterAgentControlServiceServer(gs, srv)
	lis := bufconn.Listen(1 << 20)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return srv, conn
}

func TestSingleSenderUnderConcurrentPressure(t *testing.T) {
	srv, conn := startFloodServer(t)
	sp := spool.NewSpool(1000)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")

	var guard atomic.Pointer[serialGuardedStream]
	client.newStream = func(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error) {
		raw, err := agentv1.NewAgentControlServiceClient(conn).Connect(ctx)
		if err != nil {
			return nil, err
		}
		g := &serialGuardedStream{AgentControlService_ConnectClient: raw}
		guard.Store(g)
		return g, nil
	}
	client.SetHeartbeatInterval(10 * time.Millisecond)
	client.SetCallbacks(Callbacks{OnCommand: func(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
		return &agentv1.ActionResult{
			ActionId:            cmd.CommandId,
			CommandId:           cmd.CommandId,
			Status:              agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED,
			CompletedAtUnixNano: time.Now().UnixNano(),
		}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	go func() {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
			}
		}
	}()
	_ = client.Run(ctx)
	if g := guard.Load(); g == nil {
		t.Fatal("未建立流")
	} else if g.violated.Load() {
		t.Fatal("检测到同一流上的并发 Send（契约违规）")
	}
	if srv.gotEvents.Load() == 0 {
		t.Fatal("服务端未收到事件，测试未形成压力")
	}
}
```

**注意：** 上面的 `startFloodServer` 需要返回 `conn`（测试构造 Client 用）。实现时签名为 `func startFloodServer(t *testing.T) (*floodServer, *grpc.ClientConn)`，并删除占位注释与重复 `t.Cleanup`；`net` 需导入。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./agent/internal/transport/ -run TestSingleSenderUnderConcurrentPressure -race -count=1`
Expected: 编译失败（`client.newStream` 不存在）。若先补字段跑通，旧实现下会因并发 Send 出现 `transport: SendMsg called after CloseSend` 类错误或 `violated=true`。

- [ ] **Step 3: 实现 sender goroutine 与统一 outbox**

`client.go` 关键改动：

```go
// Client 新增字段
type Client struct {
	// ...既有字段保留...
	outbox chan *agentv1.AgentMessage // 由 sender goroutine 独占消费
	wake   chan struct{}

	startOnce sync.Once
	workerCtx context.Context
	workerCancel context.CancelFunc

	// 测试缝：默认 nil 时使用 c.conn；测试可包装 stream 校验串行性。
	newStream func(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error)
}

func (c *Client) openStream(ctx context.Context) (agentv1.AgentControlService_ConnectClient, error) {
	if c.newStream != nil {
		return c.newStream(ctx)
	}
	return agentv1.NewAgentControlServiceClient(c.conn).Connect(ctx)
}

func (c *Client) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		c.workerCtx, c.workerCancel = context.WithCancel(ctx)
		// Task 3 在此启动 policy/command/upgrade worker
	})
}
```

`sender.go`：

```go
package transport

import (
	"context"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// streamRun 表示一条已建立的流。send 只允许由 sender goroutine（或建流引导代码，
// 此时尚未启动 goroutine）调用，保证同一时刻只有一个 Send。
type streamRun struct {
	stream agentv1.AgentControlService_ConnectClient
}

func (s *streamRun) send(msg *agentv1.AgentMessage) error { return s.stream.Send(msg) }

// sendLoop 是唯一的发送者：控制帧优先，其次唤醒 flush，最后心跳。
func (c *Client) sendLoop(ctx context.Context, sr *streamRun, sentThrough uint64) error {
	_, _, _, interval := c.snapshotState()
	heartbeat := time.NewTicker(interval)
	defer heartbeat.Stop()
	for {
		// 1) 控制结果优先，避免被大批事件 flush 饿死。
		select {
		case msg := <-c.outbox:
			if err := sr.send(msg); err != nil {
				return err
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return nil
		case msg := <-c.outbox:
			if err := sr.send(msg); err != nil {
				return err
			}
		case <-c.wake:
			next, more, err := c.flush(sr.stream, sentThrough)
			if err != nil {
				return err
			}
			sentThrough = next
			if more {
				select {
				case c.wake <- struct{}{}:
				default:
				}
			}
		case <-heartbeat.C:
			if err := c.sendHeartbeat(sr); err != nil {
				return err
			}
		}
	}
}

func (c *Client) sendHeartbeat(sr *streamRun) error {
	_, policyVersion, status, _ := c.snapshotState()
	stats := c.spool.Stats() // W1：depth/bytes/dropped/corrupt/retired
	return sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{
		Heartbeat: &agentv1.AgentHeartbeat{
			ObservedAtUnixNano: time.Now().UnixNano(),
			Status:             status,
			PolicyVersion:      policyVersion,
			SpoolDepth:         uint64(stats.Depth),
			LastAckedSequence:  c.spool.LastAcked(),
		},
	}})
}
```

`recvLoop` 中两处直接 Send 改为入队（阻塞直到 sender 消费；任务 3 后改由 worker 入队）：

```go
func (c *Client) enqueueFrame(msg *agentv1.AgentMessage) error {
	select {
	case c.outbox <- msg:
		return nil
	case <-c.workerCtx.Done():
		return c.workerCtx.Err()
	}
}
```

`Run` 中 `c.stream` 字段与 `mu` 若仅剩测试/未来使用，保留但不再参与发送；`SendCapabilities/SendAssetSnapshot/SendUpgradeResult/SendEgressReport` 的 `select default 丢弃` 改为 `enqueueFrame` 语义（队列满时：能力/报告/快照丢弃并计数 `outboxDropped`；结果帧阻塞等待，`workerCtx` 取消时放弃）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./agent/internal/transport/ -run TestSingleSenderUnderConcurrentPressure -race -count=1 -v`
Expected: PASS（`violated=false`，服务端收到事件）。

- [ ] **Step 5: 全包回归 + 提交**

Run: `gofmt -l agent/internal/transport && go vet ./agent/internal/transport/ && go test ./agent/internal/transport/ -race -count=1`
Expected: 无输出/全 PASS。

```bash
git add agent/internal/transport/client.go agent/internal/transport/sender.go agent/internal/transport/sender_test.go
git commit -m "feat(agent/transport): 单一 sender goroutine 独占流发送，消除并发 Send"
```

---

### Task 2: 流生命周期——等双循环退出、重连隔离（不串流）

**Files:**
- Modify: `agent/internal/transport/client.go`、`agent/internal/transport/sender.go`
- Test: `agent/internal/transport/client_test.go`（扩展）

**Interfaces:**
- Consumes: Task 1 的 `openStream`、`sendLoop`、`enqueueFrame`。
- Produces:
  - `Run` 语义：为每条流创建 `sctx, cancel := context.WithCancel(ctx)`，流结束时 `cancel()` + `stream.CloseSend()` + `wg.Wait()`，全部退出后才返回；错误分类保留原始 grpc error（`status.Code` 可用）。
  - `func (c *Client) purgeVolatileOutbox() (dropped int)`
  - `func (c *Client) drainWake()`
  - `func isVolatileFrame(msg *agentv1.AgentMessage) bool`（`AssetSnapshot`/`Capabilities`/`EgressReport` 为易失）

- [ ] **Step 1: 写重连隔离测试**

在 `client_test.go` 追加：

```go
// streamRecorder 记录每个连接收到的帧序列（按流序号分组）。
type streamRecorder struct {
	agentv1.UnimplementedAgentControlServiceServer
	mu      sync.Mutex
	streams [][]string // 每流：首帧类型 + 快照/事件计数
	next    int
	onReady func(streamNo int, srv agentv1.AgentControlService_ConnectServer)
}

func (s *streamRecorder) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	s.mu.Lock()
	idx := s.next
	s.next++
	s.streams = append(s.streams, nil)
	s.mu.Unlock()

	msg, err := stream.Recv() // 首帧必须是 Hello
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.streams[idx] = append(s.streams[idx], "hello")
	s.mu.Unlock()
	if msg.GetHello() == nil {
		return errors.New("首帧不是 Hello")
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	if s.onReady != nil {
		s.onReady(idx, stream)
	}
	// 流 0 收到 Welcome 后立即断开；流 1 持续服务并回 ACK。
	if idx == 0 {
		return nil
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.AgentMessage_AssetSnapshot:
			s.mu.Lock()
			s.streams[idx] = append(s.streams[idx], "snapshot")
			s.mu.Unlock()
		case *agentv1.AgentMessage_Events:
			var max uint64
			for _, e := range body.Events.Events {
				if e.Sequence > max {
					max = e.Sequence
				}
			}
			s.mu.Lock()
			s.streams[idx] = append(s.streams[idx], "events")
			s.mu.Unlock()
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
			}}); err != nil {
				return err
			}
		}
	}
}

func TestReconnectDoesNotReuseStaleVolatileFrames(t *testing.T) {
	srv, conn := startRecorderServer(t) // 类似 startFakeServer，返回 *streamRecorder
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	lead := &agentv1.AssetSnapshot{AgentProduct: "claude-code", SnapshotSeq: 1}
	client.SetCallbacks(Callbacks{OnConnect: func() { client.SendAssetSnapshot(lead) }})

	// 流建立前入队的易失帧：新流必须丢弃，只保留 OnConnect 重新入队的一份。
	client.SendAssetSnapshot(lead)
	client.SendAssetSnapshot(lead)

	ctx1, cancel1 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_ = client.Run(ctx1) // 流 0：Welcome 后服务端断开
	cancel1()

	// 断连期间再入队一帧，同样必须被新流丢弃。
	client.SendAssetSnapshot(lead)

	ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_ = client.Run(ctx2)
	cancel2()

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.streams) < 2 {
		t.Fatalf("只观察到 %d 条流，期望 ≥2", len(srv.streams))
	}
	if got := srv.streams[1][0]; got != "hello" {
		t.Fatalf("第二条流首帧 = %q，期望 hello", got)
	}
	snapshots := 0
	events := 0
	for _, f := range srv.streams[1] {
		switch f {
		case "snapshot":
			snapshots++
		case "events":
			events++
		}
	}
	if snapshots != 1 {
		t.Fatalf("第二条流收到 %d 个快照，期望 1（仅 OnConnect 重发）", snapshots)
	}
	if events != 0 {
		t.Fatalf("第二条流收到 %d 个事件帧，期望 0（无可重放事件）", events)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestReconnectDoesNotReuseStaleVolatileFrames -race -count=1`
Expected: FAIL（旧实现下流 1 收到 3 个快照；且旧 sendLoop 可能在 Run 返回后仍在运行）。

- [ ] **Step 3: 实现 Run 生命周期与 purge/drain**

`client.go` `Run` 重写为：

```go
func (c *Client) Run(ctx context.Context) error {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := c.openStream(sctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.stream = stream
	c.mu.Unlock()

	c.drainWake()
	if n := c.purgeVolatileOutbox(); n > 0 {
		c.logger.Info("重连时丢弃上一代连接的易失帧", "frames", n)
	}

	sr := &streamRun{stream: stream}
	hello := &agentv1.AgentHello{
		InstallationId:    c.currentInstallationID(),
		AgentVersion:      c.agentVersion,
		Os:                c.os,
		Architecture:      c.arch,
		ProtocolVersion:   "v1",
		LastAckedSequence: c.spool.LastAcked(),
	}
	if err := sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: hello}}); err != nil {
		return err
	}
	if caps, _, _, _ := c.snapshotState(); len(caps) > 0 {
		if err := sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{
			Capabilities: &agentv1.CapabilityReport{Capabilities: caps},
		}}); err != nil {
			return err
		}
	}
	if c.callbacks.OnConnect != nil {
		c.callbacks.OnConnect()
	}
	sentThrough, more, err := c.flush(stream, c.spool.LastAcked())
	if err != nil {
		return err
	}
	if more {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errCh <- c.recvLoop(sctx, sr) }()
	go func() { defer wg.Done(); errCh <- c.sendLoop(sctx, sr, sentThrough) }()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
	}
	// 关键不变量：取消该流上下文 → 阻塞中的 Send/Recv 返回 → 两个循环都退出，
	// 之后才允许建立下一条流，杜绝旧 sendLoop 与新流共享 wake/outbox。
	cancel()
	_ = stream.CloseSend()
	wg.Wait()

	if ctx.Err() != nil {
		return nil
	}
	if errors.Is(runErr, io.EOF) {
		return nil
	}
	return runErr
}
```

错误收敛：`errCh` 的第二个发送方可能阻塞（缓冲 2 足够），无泄漏。

`sender.go`：

```go
func (c *Client) purgeVolatileOutbox() int {
	var keep []*agentv1.AgentMessage
	dropped := 0
	for {
		select {
		case msg := <-c.outbox:
			if isVolatileFrame(msg) {
				dropped++
				continue
			}
			keep = append(keep, msg)
		default:
			for _, msg := range keep {
				select {
				case c.outbox <- msg:
				default:
					dropped++
				}
			}
			return dropped
		}
	}
}

func (c *Client) drainWake() {
	for {
		select {
		case <-c.wake:
		default:
			return
		}
	}
}

func isVolatileFrame(msg *agentv1.AgentMessage) bool {
	switch msg.GetBody().(type) {
	case *agentv1.AgentMessage_AssetSnapshot,
		*agentv1.AgentMessage_Capabilities,
		*agentv1.AgentMessage_EgressReport:
		return true
	}
	return false
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run 'TestReconnectDoesNotReuseStaleVolatileFrames|TestClientReportsEventsAndAcks' -race -count=1 -v`
Expected: 全 PASS。

- [ ] **Step 5: flush 迁移到 W1 最终契约（`ReadBatch` + `Retire(seq, reason)`）**

`flush` 重写（替换 client.go:394-434 的 `Pending` 版本）：

```go
func (c *Client) flush(stream agentv1.AgentControlService_ConnectClient, after uint64) (uint64, bool, error) {
	if lastAcked := c.spool.LastAcked(); lastAcked > after {
		after = lastAcked
	}
	batch := &agentv1.RuntimeEventBatch{}
	cursor := after
	budget := maxEventBatchBytes
	retired := 0
	more := false
	for len(batch.Events) < maxEventBatchCount {
		requested := maxEventBatchCount - len(batch.Events)
		events, nextAfter, err := c.spool.ReadBatch(cursor, requested, budget)
		if err != nil {
			return cursor, false, err
		}
		if len(events) == 0 {
			cursor = nextAfter
			break
		}
		for _, ev := range events {
			var re agentv1.RuntimeEvent
			if err := proto.Unmarshal(ev.Data, &re); err != nil {
				// W1 契约：损坏记录必须显式 Retire 并计入缺口，不得静默推进。
				if rerr := c.spool.Retire(ev.Sequence, "unmarshal_failed"); rerr != nil {
					c.logger.Warn("回收损坏事件失败", "sequence", ev.Sequence, "error", rerr)
				}
				c.noteSkipped(ev.Sequence)
				retired++
				continue
			}
			batch.Events = append(batch.Events, &re)
			budget -= proto.Size(&re)
			if budget < 0 {
				budget = 0 // 单条超预算事件仍发送；gRPC 8MiB 上限兜底
			}
		}
		cursor = nextAfter
		more = len(events) == requested || budget <= 0
		if len(events) < requested {
			break
		}
	}
	if len(batch.Events) == 0 {
		// 只有损坏记录：游标已随显式 Retire 前进，继续排空（more=true），
		// 否则等待后续 ACK 的 signal()。
		return cursor, retired > 0 && cursor > after, nil
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}}); err != nil {
		return cursor, more, err
	}
	return cursor, more || retired > 0, nil
}
```

```go
// 最小实现，保证 Task 2 可编译独立通过；完整累计与覆盖事件上报在 Task 9 补齐。
func (c *Client) noteSkipped(seq uint64) {
	c.skipStats.Count++
	if c.skipStats.First == 0 {
		c.skipStats.First = seq
	}
	c.skipStats.Last = seq
}
```

测试 fake 按 W1 最终接口实现（本步骤定义 `readBatchQueue`；Task 9 在其上追加 `AppendFunc` 捕获与 `Stats` 字段）：

```go
// readBatchQueue：W1 最终契约的最小 fake；写入不影响 flush 断言。
type readBatchQueue struct {
	mu      sync.Mutex
	events  []spool.Event
	lastAck uint64
	retired []string // "seq:reason"
	acked   int
}

func (q *readBatchQueue) ReadBatch(after uint64, maxCount, maxBytes int) ([]spool.Event, uint64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []spool.Event
	size := 0
	cursor := after
	for _, ev := range q.events {
		if ev.Sequence <= after {
			continue
		}
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
		// 单条超预算仍返回 1 条；随后停止。
		if len(out) > 0 && size+len(ev.Data) > maxBytes {
			break
		}
		out = append(out, ev)
		size += len(ev.Data)
		cursor = ev.Sequence
	}
	return out, cursor, nil
}

func (q *readBatchQueue) Retire(seq uint64, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.retired = append(q.retired, fmt.Sprintf("%d:%s", seq, reason))
	return nil
}

func (q *readBatchQueue) Ack(through uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.acked++
	if through > q.lastAck {
		q.lastAck = through
	}
	return nil
}

func (q *readBatchQueue) LastAcked() uint64     { q.mu.Lock(); defer q.mu.Unlock(); return q.lastAck }
func (q *readBatchQueue) Stats() spool.Stats    { q.mu.Lock(); defer q.mu.Unlock(); return spool.Stats{Depth: len(q.events)} }
func (q *readBatchQueue) Close() error          { return nil }
func (q *readBatchQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error) { return spool.Event{}, nil }
```

```go
func TestFlushUsesReadBatchBudget(t *testing.T) {
	q := &readBatchQueue{}
	for i := 1; i <= 10; i++ {
		q.events = append(q.events, spool.Event{Sequence: uint64(i), Data: bytes.Repeat([]byte("x"), 300*1024)})
	}
	c := &Client{spool: q, logger: slog.Default()}
	stream := &recordingStream{}
	next, more, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(stream.msgs) != 1 {
		t.Fatalf("一次 flush 应只发一个批次，实际 %d", len(stream.msgs))
	}
	if got := proto.Size(stream.msgs[0].GetEvents()); got > maxEventBatchBytes {
		t.Fatalf("批次 %d 字节超过预算 %d", got, maxEventBatchBytes)
	}
	if n := len(stream.msgs[0].GetEvents().Events); n >= 10 {
		t.Fatalf("批次包含全部 %d 条，未受预算限制", n)
	}
	if next == 0 || !more {
		t.Fatalf("next=%d more=%v，期望推进且仍有积压", next, more)
	}
}

func TestFlushSendsSingleOversizedEvent(t *testing.T) {
	q := &readBatchQueue{events: []spool.Event{{Sequence: 1, Data: make([]byte, 0)}}}
	raw, _ := proto.Marshal(&agentv1.RuntimeEvent{
		EventId: "huge", NativePayloadJson: bytes.Repeat([]byte("y"), 1500*1024),
	})
	q.events[0].Data = raw // 单条超过 1MiB 预算
	c := &Client{spool: q, logger: slog.Default()}
	stream := &recordingStream{}
	next, _, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	if next != 1 || len(stream.msgs) != 1 || len(stream.msgs[0].GetEvents().Events) != 1 {
		t.Fatalf("单条超预算事件必须独立发送，next=%d frames=%d", next, len(stream.msgs))
	}
}

func TestFlushRetiresCorruptRecordAndContinues(t *testing.T) {
	good, _ := proto.Marshal(&agentv1.RuntimeEvent{EventId: "ok", Sequence: 2})
	q := &readBatchQueue{events: []spool.Event{
		{Sequence: 1, Data: []byte("bad-record")},
		{Sequence: 2, Data: good},
	}}
	c := &Client{spool: q, logger: slog.Default()}
	stream := &recordingStream{}
	next, _, err := c.flush(stream, 0)
	if err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	retired := append([]string(nil), q.retired...)
	acked := q.acked
	q.mu.Unlock()
	if len(retired) != 1 || retired[0] != "1:unmarshal_failed" {
		t.Fatalf("Retire 调用 = %v，期望 [1:unmarshal_failed]", retired)
	}
	if acked != 0 {
		t.Fatalf("flush 直接调用了 Ack %d 次，必须只经 handleAck", acked)
	}
	if next != 2 {
		t.Fatalf("next=%d，期望 2", next)
	}
	if got := len(stream.msgs[0].GetEvents().Events); got != 1 {
		t.Fatalf("批次条数 = %d，期望 1（损坏记录不发送）", got)
	}
}
```

Run: `go test ./agent/internal/transport/ -run 'TestFlushUsesReadBatchBudget|TestFlushSendsSingleOversizedEvent|TestFlushRetiresCorruptRecordAndContinues' -race -count=1 -v`
Expected: PASS。

> 注意：W1 与 W4 并行开发时，本步骤的 fake 与 W1 真实现接口以 W1 最终定义为准；合并由先合入者提供 fake 的公共版本，后者 rebase 对齐。`AgentProduct`/`Surface` 等覆盖事件字段在 Task 9 补齐。

- [ ] **Step 6: 10k 积压恢复门槛测试**

在 `sender_test.go` 追加：

```go
func TestBacklogDrainsWithinTarget(t *testing.T) {
	srv, conn := startFloodServer(t)
	sp := spool.NewSpool(20000)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(50 * time.Millisecond)
	for i := 0; i < 10000; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "evt", NativeEventName: "PreToolUse"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go client.Run(ctx) //nolint:errcheck // 仅关心排空
	start := time.Now()
	deadline := start.Add(2 * time.Second)
	for sp.Stats().Depth > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if depth := sp.Stats().Depth; depth != 0 {
		t.Fatalf("积压未在 2s 内排空，Depth=%d", depth)
	}
	if got := srv.gotEvents.Load(); got != 10000 {
		t.Fatalf("服务端收到 %d 条事件，期望 10000", got)
	}
	_ = start
}
```

Run: `go test ./agent/internal/transport/ -run TestBacklogDrainsWithinTarget -race -count=1 -v`
Expected: PASS，耗时 < 2s（20 个批次 × bufconn 往返）。

- [ ] **Step 7: 提交**

```bash
gofmt -w agent/internal/transport/client.go agent/internal/transport/sender.go agent/internal/transport/sender_test.go agent/internal/transport/client_test.go agent/internal/transport/flush_test.go
go test ./agent/internal/transport/ -race -count=1
git add agent/internal/transport/
git commit -m "fix(agent/transport): 流结束等待收发循环退出，重连不串流，flush 改用 ReadBatch"
```

---

### Task 3: 接收循环解耦（worker 队列；策略回调不阻塞 ACK）

**Files:**
- Modify: `agent/internal/transport/client.go`、`agent/internal/transport/receiver.go`（新建）、`agent/internal/app/policy.go`、`agent/internal/app/app.go`
- Test: `agent/internal/transport/receiver_test.go`

**Interfaces:**
- Consumes: Task 1/2 的 `streamRun`、`enqueueFrame`、`Start`；W1 的 `c.handleAck(through uint64) error`（recvLoop 唯一 ACK 入口）。
- Produces:
  - `Callbacks.OnPolicy func(ctx context.Context, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error`（签名变更）
  - `Callbacks.OnUpgradeOffer func(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult`（任务 5 使用；本任务先同步投递到 worker）
  - `func (c *Client) recvLoop(ctx context.Context, sr *streamRun) error`
  - 常量：`policyApplyTimeout = 30 * time.Second`、`policyQueueCap = 1`
  - `func (c *Client) applyPolicyJob(ctx context.Context, p *agentv1.PolicySnapshot)`（worker 体）
  - `func (c *Client) dispatchPolicy(p *agentv1.PolicySnapshot)`（cap 1 覆盖语义）
  - `func (a *App) applyPolicy(ctx context.Context, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error`

- [ ] **Step 1: 写慢策略回调测试**

`receiver_test.go`：

```go
package transport

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// policyThenEventsServer：Welcome 后先下发一条策略，然后正常 ACK 事件。
type policyThenEventsServer struct {
	agentv1.UnimplementedAgentControlServiceServer
	gotEvents chan int
	sendPolicy func(agentv1.AgentControlService_ConnectServer) error
}

func (s *policyThenEventsServer) Connect(stream agentv1.AgentControlService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Welcome{
		Welcome: &agentv1.AgentWelcome{EndpointId: "ep-1"},
	}}); err != nil {
		return err
	}
	if err := s.sendPolicy(stream); err != nil {
		return err
	}
	for {
		msg, err := stream.Recv()
		if err != nil {
			return err
		}
		if batch := msg.GetEvents(); batch != nil {
			var max uint64
			for _, e := range batch.Events {
				if e.Sequence > max {
					max = e.Sequence
				}
			}
			s.gotEvents <- len(batch.Events)
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Ack{
				Ack: &agentv1.AgentAck{AcknowledgedThroughSequence: max},
			}}); err != nil {
				return err
			}
		}
	}
}

func TestSlowPolicyCallbackDoesNotBlockAck(t *testing.T) {
	srv := &policyThenEventsServer{gotEvents: make(chan int, 16)}
	srv.sendPolicy = func(stream agentv1.AgentControlService_ConnectServer) error {
		return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Policy{
			Policy: &agentv1.PolicySnapshot{PolicyVersion: "v2", PolicyYaml: []byte("kind: x"), Signature: []byte("sig")},
		}})
	}
	conn := startServer(t, srv)
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)

	policyStarted := make(chan struct{})
	release := make(chan struct{})
	client.SetCallbacks(Callbacks{OnPolicy: func(ctx context.Context, version string, expires int64, yaml, sig []byte) error {
		close(policyStarted)
		select {
		case <-release: // 模拟 5s 重活；测试显式中断
		case <-ctx.Done():
		}
		return nil
	}})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go client.Start(ctx)
	for i := 0; i < 3; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	}
	go func() { _ = client.Run(ctx) }()

	select {
	case <-policyStarted:
	case <-time.After(time.Second):
		t.Fatal("策略回调未开始")
	}
	// 回调仍阻塞时，ACK 必须继续推进：服务端收到事件且 spool 清空。
	deadline := time.After(time.Second)
	for {
		select {
		case n := <-srv.gotEvents:
			if n != 3 {
				t.Fatalf("收到 %d 条事件，期望 3", n)
			}
			for sp.Stats().Depth != 0 {
				time.Sleep(5 * time.Millisecond)
			}
			close(release)
			return
		case <-deadline:
			t.Fatal("策略回调阻塞期间 ACK 停摆")
		}
	}
}
```

同时提供 `startServer(t, srv agentv1.AgentControlServiceServer) *grpc.ClientConn` 测试辅助（Task 1 的 `startFloodServer` 可重构为通用函数；保留旧签名时在 `sender_test.go` 内实现）。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestSlowPolicyCallbackDoesNotBlockAck -count=1`
Expected: 编译失败（`OnPolicy` 签名、`startServer` 不存在）；补齐辅助但保留旧实现时，测试超时/ACK 停摆。

- [ ] **Step 3: 实现 receiver 与 policy worker**

`receiver.go`：

```go
package transport

import (
	"context"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const policyApplyTimeout = 30 * time.Second

// recvLoop 只做 ACK 与投递；任何回调都不在接收路径上执行。
func (c *Client) recvLoop(ctx context.Context, sr *streamRun) error {
	for {
		msg, err := sr.stream.Recv()
		if err != nil {
			return err
		}
		c.noteRecv()
		switch body := msg.GetBody().(type) {
		case *agentv1.BackendMessage_Ack:
			// ACK 契约归 W1：handleAck 钳制 max-seq 并维护 spool 游标；
			// recvLoop 不直接操作 spool。之后发一次 wake，让 flush 立即
			// 重试（含损坏记录 Retire 后的前进）。
			if err := c.handleAck(body.Ack.GetAcknowledgedThroughSequence()); err != nil {
				c.logger.Warn("处理后端 ACK 失败", "error", err) // Task 9 改为限频
			}
			c.signal()
		case *agentv1.BackendMessage_Policy:
			c.dispatchPolicy(body.Policy)
		case *agentv1.BackendMessage_UpgradeOffer:
			c.dispatchUpgrade(body.UpgradeOffer)
		case *agentv1.BackendMessage_Command:
			c.dispatchCommand(body.Command)
		}
	}
}

func (c *Client) dispatchPolicy(p *agentv1.PolicySnapshot) {
	select {
	case c.policyQ <- p:
	default:
		select { // 丢弃未执行的旧快照，保留最新
		case <-c.policyQ:
		default:
		}
		select {
		case c.policyQ <- p:
		default:
		}
		c.logger.Warn("策略应用积压，已合并为最新快照", "version", p.GetPolicyVersion())
	}
}

func (c *Client) policyWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-c.policyQ:
			pctx, cancel := context.WithTimeout(ctx, policyApplyTimeout)
			err := error(nil)
			if c.callbacks.OnPolicy != nil {
				err = c.callbacks.OnPolicy(pctx, p.GetPolicyVersion(), p.GetExpiresAtUnixNano(), p.GetPolicyYaml(), p.GetSignature())
			}
			cancel()
			if err != nil {
				c.logger.Warn("应用平台策略失败，保留原策略", "error", err)
			} else {
				c.logger.Info("已应用平台策略", "version", p.GetPolicyVersion())
			}
		}
	}
}
```

`client.go` 增加队列字段并在 `Start` 启动 `go c.policyWorker(c.workerCtx)`；`commandQ`/`upgradeQ` 字段本任务先声明，投递函数在任务 4/5 实现（本任务可为空实现：同步调用回调并 `enqueueFrame` 结果，验收标准是“不在 recvLoop 内执行”）。

`app/policy.go` 签名：

```go
func (a *App) applyPolicy(ctx context.Context, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error {
	// 校验/解析/保存逻辑不变
	// a.applyModelEgress(bundle) 保持不变（W5 边界）
	_ = ctx // 供 W5 将 ctx 传入 egress 应用；本任务只保证签名与超时边界
	return nil
}
```

`app/app.go` 回调装配改为 `OnPolicy: a.applyPolicy`（签名匹配）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run TestSlowPolicyCallbackDoesNotBlockAck -race -count=1 -v`
Expected: PASS（回调阻塞期间 3 条事件全部 ACK、spool 清空）。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/transport/ agent/internal/app/policy.go agent/internal/app/app.go
go vet ./agent/...
go test ./agent/internal/transport/ ./agent/internal/app/ -race -count=1
git add agent/internal/transport/ agent/internal/app/policy.go agent/internal/app/app.go
git commit -m "refactor(agent): 接收循环只做 ACK 与投递，策略在受控 worker 应用"
```

---

### Task 4: 命令 worker（串行、in-flight 去重、有界队列、结果回传）

**Files:**
- Modify: `agent/internal/transport/receiver.go`、`agent/internal/transport/client.go`、`agent/internal/app/commands.go`
- Test: `agent/internal/transport/receiver_test.go`（追加）

**Interfaces:**
- Consumes: Task 3 的队列骨架、`enqueueFrame`。
- Produces:
  - `const commandQueueCap = 32`
  - `func (c *Client) dispatchCommand(cmd *agentv1.ControlCommand)`
  - `func (c *Client) commandWorker(ctx context.Context)`
  - `Client.Stats()` 中 `CommandDropped`、`CommandDeduped`、`CommandSlow` 计数
  - 语义：命令执行完成后从 in-flight 集合移除；重复命令再次到达时仍走 `handleCommand`（journal 返回历史结果），但同一 `CommandId` 不会并发执行。

- [ ] **Step 1: 写去重与队列上限测试**

```go
func TestCommandWorkerDedupesInFlightAndSurvivesQueueFull(t *testing.T) {
	srv := &commandScriptServer{send: func(stream agentv1.AgentControlService_ConnectServer) error {
		// 快速下发 100 条相同 CommandId 的命令 + 1 条不同的。
		for i := 0; i < 100; i++ {
			if err := stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
				Command: &agentv1.ControlCommand{CommandId: "dup", Nonce: "n", TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT, TargetId: "ep-1", Action: agentv1.ControlAction_CONTROL_ACTION_SCAN},
			}}); err != nil {
				return err
			}
		}
		return stream.Send(&agentv1.BackendMessage{Body: &agentv1.BackendMessage_Command{
			Command: &agentv1.ControlCommand{CommandId: "other", Nonce: "n", TargetType: agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT, TargetId: "ep-1", Action: agentv1.ControlAction_CONTROL_ACTION_SCAN},
		}})
	}}
	conn := startServer(t, srv)
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	release := make(chan struct{})
	var calls atomic.Int64
	client.SetCallbacks(Callbacks{OnCommand: func(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
		calls.Add(1)
		<-release // 第一条命令执行期间，其余 99 条重复命令必须被吸收
		return &agentv1.ActionResult{ActionId: cmd.CommandId, CommandId: cmd.CommandId,
			Status: agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED, CompletedAtUnixNano: time.Now().UnixNano()}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	time.Sleep(200 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("命令执行 %d 次，期望 2（dup 一次 + other 一次）", got)
	}
	if client.Stats().CommandDeduped == 0 {
		t.Fatal("未记录去重计数")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestCommandWorkerDedupes -count=1`
Expected: FAIL（旧实现每条命令都执行，`calls=101`）。

- [ ] **Step 3: 实现 command worker**

```go
const commandQueueCap = 32

func (c *Client) dispatchCommand(cmd *agentv1.ControlCommand) {
	c.commandMu.Lock()
	if _, busy := c.commandInflight[cmd.CommandId]; busy {
		c.commandMu.Unlock()
		c.stats.commandDeduped.Add(1)
		return
	}
	c.commandInflight[cmd.CommandId] = struct{}{}
	c.commandMu.Unlock()
	select {
	case c.commandQ <- cmd:
	default:
		c.commandMu.Lock()
		delete(c.commandInflight, cmd.CommandId)
		c.commandMu.Unlock()
		c.stats.commandDropped.Add(1)
		c.logger.Warn("控制命令队列已满，丢弃本次投递；后端将重投", "command_id", cmd.CommandId)
	}
}

func (c *Client) commandWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case cmd := <-c.commandQ:
			started := time.Now()
			var result *agentv1.ActionResult
			if c.callbacks.OnCommand != nil {
				result = c.callbacks.OnCommand(cmd)
			}
			if result == nil {
				result = &agentv1.ActionResult{
					ActionId: cmd.CommandId, CommandId: cmd.CommandId,
					Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
					Reason:              "未配置处理程序",
					CompletedAtUnixNano: time.Now().UnixNano(),
				}
			}
			c.commandMu.Lock()
			delete(c.commandInflight, cmd.CommandId)
			c.commandMu.Unlock()
			if d := time.Since(started); d > 30*time.Second {
				c.stats.commandSlow.Add(1)
				c.logger.Warn("控制命令执行缓慢", "command_id", cmd.CommandId, "elapsed", d)
			}
			_ = c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: result}})
		}
	}
}
```

`commands.go` 仅补日志：`executeCommand` 入口/出口记录 `command_id` 与耗时（不记录目标内容），不改 journal 与结果语义。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run 'TestCommandWorkerDedupes|TestSingleSender' -race -count=1 -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/transport/ agent/internal/app/commands.go
go test ./agent/internal/transport/ ./agent/internal/app/ -race -count=1
git add agent/internal/transport/ agent/internal/app/commands.go
git commit -m "feat(agent/transport): 命令在独立 worker 串行执行并去重，接收循环不再执行副作用"
```

---

### Task 5: 升级 worker（单飞、JobId 去重、超时与 ctx 化下载）

**Files:**
- Modify: `agent/internal/transport/receiver.go`、`agent/internal/transport/client.go`、`agent/internal/app/upgrade.go`
- Test: `agent/internal/transport/receiver_test.go`（追加）

**Interfaces:**
- Consumes: Task 3 的 `OnUpgradeOffer(ctx, offer)` 签名、`enqueueFrame`。
- Produces:
  - `const upgradeApplyTimeout = 10 * time.Minute`
  - `func (c *Client) dispatchUpgrade(offer *agentv1.UpgradeOffer)`
  - `func (c *Client) upgradeWorker(ctx context.Context)`
  - 拒绝结果帧：`UpgradeResult{JobId: offer.JobId, Stage: OFFERED, Outcome: FAILED, Reason: "已有升级任务在执行"}`，计数器 `UpgradeRejected`

- [ ] **Step 1: 写单飞测试**

```go
func TestUpgradeOfferSingleFlight(t *testing.T) {
	srv := &upgradeScriptServer{
		offers: []*agentv1.UpgradeOffer{
			{JobId: "job-1", Version: "0.2.0"},
			{JobId: "job-1", Version: "0.2.0"},
			{JobId: "job-2", Version: "0.3.0"},
		},
	}
	conn := startServer(t, srv)
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	release := make(chan struct{})
	var calls atomic.Int64
	client.SetCallbacks(Callbacks{OnUpgradeOffer: func(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
		calls.Add(1)
		<-release // 模拟下载中
		return &agentv1.UpgradeResult{JobId: offer.JobId, FromVersion: "0.1.0", ToVersion: offer.Version,
			Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
			Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_UNSPECIFIED}
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	time.Sleep(200 * time.Millisecond)

	if got := calls.Load(); got != 1 {
		t.Fatalf("升级回调执行 %d 次，期望 1（job-1 单飞）", got)
	}
	if client.Stats().UpgradeRejected == 0 {
		t.Fatal("未记录 job-2 的拒绝")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestUpgradeOfferSingleFlight -count=1`
Expected: FAIL（旧实现两次 job-1 都执行且阻塞 recvLoop）。

- [ ] **Step 3: 实现 upgrade worker**

```go
const upgradeApplyTimeout = 10 * time.Minute

func (c *Client) dispatchUpgrade(offer *agentv1.UpgradeOffer) {
	select {
	case c.upgradeQ <- offer:
	default:
		c.stats.upgradeRejected.Add(1)
		reject := &agentv1.UpgradeResult{
			JobId: offer.JobId, FromVersion: c.agentVersion, ToVersion: offer.Version,
			Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
			Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
			Reason:  "已有升级任务在执行",
		}
		_ = c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: reject}})
	}
}

func (c *Client) upgradeWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case offer := <-c.upgradeQ:
			uctx, cancel := context.WithTimeout(ctx, upgradeApplyTimeout)
			var result *agentv1.UpgradeResult
			if c.callbacks.OnUpgradeOffer != nil {
				result = c.callbacks.OnUpgradeOffer(uctx, offer)
			}
			cancel()
			if result == nil {
				result = &agentv1.UpgradeResult{
					JobId: offer.JobId, FromVersion: c.agentVersion, ToVersion: offer.Version,
					Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
					Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
					Reason:  "未配置升级处理程序",
				}
			}
			_ = c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: result}})
		}
	}
}
```

`app/upgrade.go`：

```go
func (a *App) handleUpgradeOffer(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
	// ...签名校验与 stage 设置不变...
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		res.Reason = "构造升级下载请求失败：" + err.Error()
		return res
	}
	resp, err := enrollment.NewHTTPClient().Do(req)
	// ...其余逻辑不变（内存上限、Hash、Installer.Apply、重启调度）...
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run TestUpgradeOfferSingleFlight -race -count=1 -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/transport/ agent/internal/app/upgrade.go
go test ./agent/internal/transport/ ./agent/internal/app/ -race -count=1
git add agent/internal/transport/ agent/internal/app/upgrade.go
git commit -m "feat(agent/transport): 升级 offer 单飞执行并支持 ctx 超时"
```

---

### Task 6: 连接活性——keepalive + 停滞看门狗

**Files:**
- Modify: `agent/internal/transport/client.go`、`agent/internal/transport/receiver.go`（`noteRecv`）、`agent/internal/transport/sender.go`（心跳处检查）、`agent/internal/app/app.go`（`dial` keepalive）
- Test: `agent/internal/transport/sender_test.go`、`agent/internal/app/reconnect_test.go`（`keepaliveParams` 单测）

**Interfaces:**
- Consumes: `spool.LastAcked()`、flush 发送后记录的 `lastSentEvents`。
- Produces:
  - `var ErrStreamStalled = errors.New("控制流超过 2 个心跳周期未收到任何后端消息且存在未确认事件")`
  - `func (c *Client) noteRecv()`、`func (c *Client) lastRecv() time.Time`
  - `stallPeriods = 2`（检查发生在心跳 tick；检测上界 = 3 个心跳周期）
  - `func keepaliveParams(heartbeat time.Duration) keepalive.ClientParameters`（app 包）
  - `const minKeepaliveTime = 10 * time.Second`、`keepaliveTimeout = 10 * time.Second`

- [ ] **Step 1: 写半开/停滞测试与 keepalive 参数测试**

```go
// sender_test.go
func TestStreamStalledWithoutAckTriggersReconnect(t *testing.T) {
	srv := &noAckServer{} // Welcome 后既不回 ACK 也不再发送任何帧
	conn := startServer(t, srv)
	sp := spool.NewSpool(100)
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(100 * time.Millisecond)
	for i := 0; i < 3; i++ {
		client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	err := client.Run(ctx)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrStreamStalled) {
		t.Fatalf("Run 返回 %v，期望 ErrStreamStalled", err)
	}
	if elapsed > 450*time.Millisecond {
		t.Fatalf("停滞检测耗时 %v，超过 3 个心跳周期（300ms + 裕量）", elapsed)
	}
}
```

```go
// agent/internal/app/reconnect_test.go
func TestKeepaliveParamsGuardsBackendMinTime(t *testing.T) {
	got := keepaliveParams(30 * time.Second)
	if got.Time != 30*time.Second || got.Timeout != 10*time.Second || !got.PermitWithoutStream {
		t.Fatalf("keepalive 参数 = %+v", got)
	}
	if small := keepaliveParams(time.Second); small.Time < 10*time.Second {
		t.Fatalf("心跳小于 10s 时 keepalive.Time = %v，会被 Backend EnforcementPolicy 拒绝", small.Time)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestStreamStalled -count=1 && go test ./agent/internal/app/ -run TestKeepaliveParams -count=1`
Expected: 编译失败（`ErrStreamStalled`/`keepaliveParams` 不存在）。

- [ ] **Step 3: 实现看门狗与 keepalive**

`receiver.go`：

```go
func (c *Client) noteRecv() { c.lastRecvUnix.Store(time.Now().UnixNano()) }
func (c *Client) lastRecv() time.Time { return time.Unix(0, c.lastRecvUnix.Load()) }
```

`flush` 成功发送批次后：`c.lastSentEvents.Store(cursor)`（ReadBatch 返回的游标；本地 `Retire` 的损坏序号不计入“已发待确认”）。

`sender.go` 心跳分支：

```go
case <-heartbeat.C:
	if c.awaitingEvents() && time.Since(c.lastRecv()) > stallPeriods*interval {
		return ErrStreamStalled
	}
	if err := c.sendHeartbeat(sr); err != nil {
		return err
	}
```

```go
func (c *Client) awaitingEvents() bool {
	return c.lastSentEvents.Load() > c.spool.LastAcked()
}
```

`app/app.go`：

```go
const (
	minKeepaliveTime = 10 * time.Second
	keepaliveTimeout = 10 * time.Second
)

func keepaliveParams(heartbeat time.Duration) keepalive.ClientParameters {
	t := heartbeat
	if t < minKeepaliveTime {
		// Backend 的 EnforcementPolicy.MinTime 必须 ≤ 该值；否则 ping 会被 GOAWAY。
		t = minKeepaliveTime
	}
	return keepalive.ClientParameters{Time: t, Timeout: keepaliveTimeout, PermitWithoutStream: true}
}

// dial 内追加
grpc.WithKeepaliveParams(keepaliveParams(
	time.Duration(a.config.Runtime.HeartbeatSeconds)*time.Second)),
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run 'TestStreamStalled|TestSingleSender' -race -count=1 -v && go test ./agent/internal/app/ -run TestKeepaliveParams -count=1 -v`
Expected: PASS。

- [ ] **Step 5: 提交（附发布门禁说明）**

```bash
gofmt -w agent/internal/transport/ agent/internal/app/
go test ./agent/internal/transport/ ./agent/internal/app/ -race -count=1
git add agent/internal/transport/ agent/internal/app/app.go agent/internal/app/reconnect_test.go
git commit -m "feat(agent): gRPC keepalive 与停滞看门狗，半开连接 3 个心跳周期内重连"
```

> 发布门禁：先由 Backend 负责人在 `backend/internal/app/api.go:552` 增加
> `grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true})`，
> 再发布本任务之后的 Agent 构建。

---

### Task 7: 退避状态机与 supervisor（稳定复位、抖动、日志限流）

**Files:**
- Create: `agent/internal/app/reconnect.go`
- Modify: `agent/internal/app/app.go`
- Test: `agent/internal/app/reconnect_test.go`（追加）

**Interfaces:**
- Consumes: `transport.Client.Run`、`enrollment.LoadIdentity`（经 `reload` 注入）。
- Produces:
  - 常量：`reconnectBaseDelay = 1s`、`reconnectMaxDelay = 60s`、`stableStreamAfter = 60s`、`authRetryInterval = 30s`、`authLogInterval = 10min`
  - `type reconnectBackoff struct { Base, Max time.Duration; rand func() float64; cur time.Duration }`；`Reset()`、`Next() time.Duration`、`Peek() time.Duration`
  - `type reconnectSupervisor struct { Client runner; Reload func() (bool, error); SetStatus func(string); Backoff *reconnectBackoff; Sleep func(context.Context, time.Duration) bool; Now func() time.Time; Logger *slog.Logger; AuthRetry time.Duration }`；`Loop(ctx) error`
  - `type runner interface { Run(context.Context) error }`

- [ ] **Step 1: 写退避复位测试**

```go
type scriptedRunner struct {
	now      *time.Time
	outcomes []scriptedOutcome // 每次 Run 消耗一项
	idx      int
}

type scriptedOutcome struct {
	advance time.Duration
	err     error
}

func (r *scriptedRunner) Run(ctx context.Context) error {
	if r.idx >= len(r.outcomes) {
		return nil
	}
	o := r.outcomes[r.idx]
	r.idx++
	*r.now = r.now.Add(o.advance)
	return o.err
}

func TestBackoffResetsAfterStableStream(t *testing.T) {
	now := time.Unix(0, 0)
	var slept []time.Duration
	runner := &scriptedRunner{now: &now, outcomes: []scriptedOutcome{
		{advance: time.Second, err: status.Error(codes.Unavailable, "down-1")},
		{advance: 61 * time.Second, err: status.Error(codes.Unavailable, "down-2")}, // 稳定 > 60s
		{advance: time.Second, err: status.Error(codes.Unavailable, "down-3")},
	}}
	backoff := newReconnectBackoff()
	backoff.rand = func() float64 { return 0.5 }
	s := &reconnectSupervisor{
		Client: runner,
		Backoff: backoff,
		Now:     func() time.Time { return now },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			slept = append(slept, d)
			now = now.Add(d)
			return len(slept) < 3
		},
		SetStatus: func(string) {},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = s.Loop(ctx)

	if len(slept) != 3 {
		t.Fatalf("记录到 %d 次等待", len(slept))
	}
	for i, d := range slept {
		if d < reconnectBaseDelay/2 || d >= reconnectBaseDelay {
			t.Fatalf("第 %d 次等待 %v 不在 [500ms,1s)：稳定后退避未复位", i, d)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/app/ -run TestBackoffResetsAfterStableStream -count=1`
Expected: 编译失败（类型不存在）。

- [ ] **Step 3: 实现 supervisor 与 backoff**

`reconnect.go`（要点）：

```go
func newReconnectBackoff() *reconnectBackoff {
	return &reconnectBackoff{Base: reconnectBaseDelay, Max: reconnectMaxDelay, rand: rand.Float64}
}

func (b *reconnectBackoff) Reset() { b.cur = 0 }

func (b *reconnectBackoff) advance() {
	if b.cur == 0 {
		b.cur = b.Base
		return
	}
	b.cur *= 2
	if b.cur > b.Max {
		b.cur = b.Max
	}
}

func (b *reconnectBackoff) Peek() time.Duration { b.advance(); return b.cur }

func (b *reconnectBackoff) Next() time.Duration {
	b.advance()
	// full jitter ∈ [cur/2, cur)
	return b.cur/2 + time.Duration(b.rand()*float64(b.cur/2))
}

func (s *reconnectSupervisor) Loop(ctx context.Context) error {
	if s.Now == nil { s.Now = time.Now }
	if s.Sleep == nil { s.Sleep = sleepCtx }
	for {
		started := s.Now()
		err := s.Client.Run(ctx)
		if ctx.Err() != nil { return nil }
		if s.Now().Sub(started) >= stableStreamAfter {
			s.Backoff.Reset()
		}
		code := status.Code(err)
		if code == codes.Unauthenticated || code == codes.PermissionDenied {
			s.SetStatus("degraded")
			changed, reloadErr := false, error(nil)
			if s.Reload != nil {
				changed, reloadErr = s.Reload()
			}
			s.logAuth(err, reloadErr, changed)
			if changed {
				s.Backoff.Reset()
			}
			if !s.Sleep(ctx, s.AuthRetry) { return nil }
			continue
		}
		if err != nil {
			s.SetStatus("degraded")
			s.logTransient(err, s.Backoff.Peek())
		}
		if !s.Sleep(ctx, s.Backoff.Next()) { return nil }
	}
}
```

`sleepCtx` 使用 `time.NewTimer` + select ctx。`logTransient/logAuth` 用互斥的 `lastCode/lastAt`，同 code 首次立即记录，之后每 `authLogInterval` 最多一条。

`app.Run` 替换 254-273 的重连循环：

```go
supervisor := &reconnectSupervisor{
	Client:    client,
	Reload:    func() (bool, error) { return holder.ReloadAndApply(a) },
	SetStatus: client.SetStatus,
	Backoff:   newReconnectBackoff(),
	AuthRetry: authRetryInterval,
	Logger:    a.logger,
}
return supervisor.Loop(ctx)
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/app/ -run TestBackoffResetsAfterStableStream -race -count=1 -v`
Expected: PASS（三次等待均为 750ms）。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/app/
go vet ./agent/internal/app/
go test ./agent/internal/app/ -race -count=1
git add agent/internal/app/reconnect.go agent/internal/app/app.go agent/internal/app/reconnect_test.go
git commit -m "fix(agent): 重连退避在稳定流后复位，抖动与日志限流"
```

---

### Task 8: 令牌失效终态（身份热更新、degraded、限流日志）

**Files:**
- Create: `agent/internal/app/identity.go`
- Modify: `agent/internal/app/app.go`、`agent/internal/app/session_risk.go`、`agent/internal/transport/client.go`（`SetInstallationID`、`NewBearerCredentialsFunc`、`Stop`）
- Test: `agent/internal/app/identity_test.go`、`agent/internal/app/reconnect_test.go`（追加）、`agent/internal/transport/client_test.go`（追加凭证测试）

**Interfaces:**
- Consumes: `enrollment.LoadIdentity/ValidateIdentity`、Task 7 supervisor。
- Produces:
  - `type identityHolder struct { ... }`；`loadIdentityHolder(dir string) (*identityHolder, error)`、`(h) Token() string`、`(h) InstallationID() string`、`(h) Snapshot() enrollment.Identity`、`(h) Reload() (changed bool, err error)`
  - `func (h *identityHolder) ReloadAndApply(a *App) (bool, error)`（Reload 成功后更新 `a.installationID/organizationID/agentToken/endpointID` 并 `a.client.SetInstallationID(newID)`，加 `a.identMu`）
  - `func NewBearerCredentialsFunc(token func() string) (credentials.PerRPCCredentials, error)`（每次 RPC 调用 token()，返回最新令牌）
  - `func (c *Client) SetInstallationID(id string)`（`stateMu` 保护；Hello 使用 `currentInstallationID()`）

- [ ] **Step 1: 写 Unauthenticated 测试**

```go
// identity_test.go
func writeIdentityFiles(t *testing.T, dir, token, installationID string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil { t.Fatal(err) }
	for name, value := range map[string]string{
		"agent_token":     token,
		"installation_id": installationID,
		"organization_id": "org-1",
		"endpoint_id":     "ep-1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnauthenticatedReloadsIdentityReportsDegradedAndLogsOnce(t *testing.T) {
	dir := t.TempDir()
	writeIdentityFiles(t, dir, "tok-old", "inst-1")
	holder, err := loadIdentityHolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	var statuses []string
	var logs bytes.Buffer
	reloads := 0
	s := &reconnectSupervisor{
		Client: runnerFunc(func(context.Context) error {
			return status.Error(codes.Unauthenticated, "令牌无效")
		}),
		Reload: func() (bool, error) {
			reloads++
			if reloads == 1 {
				writeIdentityFiles(t, dir, "tok-new", "inst-1") // 用户重新 enroll
			}
			return holder.Reload()
		},
		SetStatus: func(s string) { statuses = append(statuses, s) },
		Sleep:     func(context.Context, time.Duration) bool { return reloads < 4 },
		AuthRetry: time.Millisecond,
		Logger:    slog.New(slog.NewTextHandler(&logs, nil)),
	}
	_ = s.Loop(context.Background())

	if holder.Token() != "tok-new" {
		t.Fatalf("令牌未热更新：%q", holder.Token())
	}
	sawDegraded := false
	for _, st := range statuses {
		if st == "degraded" {
			sawDegraded = true
		}
	}
	if !sawDegraded {
		t.Fatal("未上报 degraded 状态")
	}
	if n := strings.Count(logs.String(), "令牌"); n != 1 {
		t.Fatalf("Unauthenticated 日志 %d 条，期望 1（状态迁移限流）", n)
	}
}
```

凭证热更新测试：

```go
// agent/internal/transport/client_test.go
func TestBearerCredentialsFuncUsesLatestToken(t *testing.T) {
	token := "tok-1"
	creds, err := NewBearerCredentialsFunc(func() string { return token })
	if err != nil {
		t.Fatal(err)
	}
	md, _ := creds.GetRequestMetadata(context.Background())
	if md["authorization"] != "Bearer tok-1" {
		t.Fatalf("metadata = %v", md)
	}
	token = "tok-2"
	md, _ = creds.GetRequestMetadata(context.Background())
	if md["authorization"] != "Bearer tok-2" {
		t.Fatalf("热更新后 metadata = %v", md)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/app/ -run TestUnauthenticatedReloads -count=1 && go test ./agent/internal/transport/ -run TestBearerCredentialsFunc -count=1`
Expected: 编译失败。

- [ ] **Step 3: 实现 identityHolder 与热更新装配**

`identity.go`：

```go
type identityHolder struct {
	mu  sync.RWMutex
	dir string
	id  enrollment.Identity
}

func loadIdentityHolder(dir string) (*identityHolder, error) {
	id, err := enrollment.LoadIdentity(dir)
	if err != nil {
		return nil, err
	}
	if err := enrollment.ValidateIdentity(id); err != nil {
		return nil, err
	}
	return &identityHolder{dir: dir, id: id}, nil
}

func (h *identityHolder) Token() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id.AgentToken
}

func (h *identityHolder) InstallationID() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id.InstallationID
}

func (h *identityHolder) Snapshot() enrollment.Identity {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id
}

// Reload 重新读取身份目录；token 或 installation 变化时返回 changed=true。
func (h *identityHolder) Reload() (bool, error) {
	id, err := enrollment.LoadIdentity(h.dir)
	if err != nil {
		return false, err
	}
	if err := enrollment.ValidateIdentity(id); err != nil {
		return false, err
	}
	h.mu.Lock()
	changed := id.AgentToken != h.id.AgentToken || id.InstallationID != h.id.InstallationID
	h.id = id
	h.mu.Unlock()
	return changed, nil
}

func (h *identityHolder) ReloadAndApply(a *App) (bool, error) {
	changed, err := h.Reload()
	if err != nil {
		return false, err
	}
	id := h.Snapshot()
	a.identMu.Lock()
	a.installationID = id.InstallationID
	a.organizationID = id.OrganizationID
	a.agentToken = id.AgentToken
	a.endpointID = id.EndpointID
	a.identMu.Unlock()
	if a.client != nil {
		a.client.SetInstallationID(id.InstallationID)
	}
	return changed, nil
}
```

`app.Run`：启动时 `holder, err := loadIdentityHolder(...)`；`a.dial(holder.Token)`（token 函数凭证：`transport.NewBearerCredentialsFunc` 内部校验首次非空）；`client.SetInstallationID(holder.InstallationID())`；`startSessionRiskPoller` 改为 `NewSessionRiskPoller(logger, url, holder.Token, cachePath)`（token 为 `func() string`，`pollOnce` 每次取当前值）。`App` 结构增加 `identMu sync.RWMutex`（读取处按需加锁）。

`transport.NewBearerCredentialsFunc`：

```go
func NewBearerCredentialsFunc(token func() string) (credentials.PerRPCCredentials, error) {
	if token == nil || strings.TrimSpace(token()) == "" {
		return nil, errors.New("缺少 agent_token，请先运行 `axivow-agent enroll`")
	}
	return bearerCredentialsFunc(token), nil
}

type bearerCredentialsFunc func() string

func (b bearerCredentialsFunc) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + strings.TrimSpace(b())}, nil
}

func (b bearerCredentialsFunc) RequireTransportSecurity() bool { return false }
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/app/ ./agent/internal/transport/ -run 'TestUnauthenticated|TestBearerCredentialsFunc' -race -count=1 -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/app/ agent/internal/transport/
go vet ./agent/...
go test ./agent/internal/app/ ./agent/internal/transport/ -race -count=1
git add agent/internal/app/identity.go agent/internal/app/app.go agent/internal/app/session_risk.go agent/internal/app/identity_test.go agent/internal/app/reconnect_test.go agent/internal/transport/client.go agent/internal/transport/client_test.go
git commit -m "feat(agent): 令牌失效热重载身份并进入 degraded，不刷日志"
```

---

### Task 9: ACK/Stats 集成与覆盖缺口上报（W1 `handleAck` / `Retire` / `ReadBatch` 已合入）

**Files:**
- Modify: `agent/internal/transport/receiver.go`（`noteSkipped`/`recordSkipped`、`handleAck` 错误限频日志）、`agent/internal/transport/client.go`（`Dropped()`、`SpoolStats()`）
- Test: `agent/internal/transport/flush_test.go`、`agent/internal/transport/receiver_test.go`（扩展）

**依赖：** Task 2 Step 5（`ReadBatch` + `Retire(seq, reason)` 已接线）、W1 的 `transport/ack.go`（`handleAck(through uint64) error`；越界返回 `spool.ErrAckOutOfRange`）。合并顺序：W1 先合入，再合 W4 的收尾改动。

**Interfaces:**
- Consumes: `spool.Stats`（`WriteFailed/CorruptRetired/Dropped/Depth/Unclean`）、`c.handleAck(through uint64) error`、`Enqueue`（`AppendFunc` 返回 `(Event, error)`，W1 已处理写失败上报）。
- Produces:
  - `func (c *Client) noteSkipped(seq uint64)`：累计跳过序号（count、首末、最近 10 个）。
  - `func (c *Client) recordSkipped(seqs []uint64)`：按 `skipReportWindow = 1min` 限流，生成一条覆盖事件经 `Enqueue` 入 spool：

```go
c.spool.AppendFunc(func(seq uint64) []byte {
	ev := &agentv1.RuntimeEvent{
		EventId:            fmt.Sprintf("spool-skip-%d", time.Now().UnixNano()),
		Sequence:           seq,
		AgentProduct:       "axivow-agent",
		Surface:            "daemon",
		NativeEventName:    "spool.skipped",
		ObservedAtUnixNano: time.Now().UnixNano(),
		FieldCoverage: []*agentv1.FieldCoverage{{
			Path:   "spool.event",
			State:  agentv1.CoverageState_COVERAGE_STATE_NOT_COLLECTED,
			Reason: fmt.Sprintf("本地队列中有 %d 条事件无法解析（序号 %d..%d），已回收并上报覆盖缺口", count, first, last),
		}},
	}
	data, err := proto.Marshal(ev)
	if err != nil {
		return nil
	}
	return data
})
c.signal()
```

  （`FieldCoverage` 的状态枚举名以 `api/gen/agent/v1` 实际生成为准，以编译通过为准；`AppendFunc` 的 `(Event, error)` 返回值由 W1 处理写失败限频日志。）
  - `func (c *Client) SpoolStats() spool.Stats { return c.spool.Stats() }`
  - `func (c *Client) Dropped() int { return c.spool.Stats().Dropped }`
  - `recvLoop` 的 ACK 分支：

```go
case *agentv1.BackendMessage_Ack:
	if err := c.handleAck(body.Ack.GetAcknowledgedThroughSequence()); err != nil {
		c.logAckError(err) // 限频：同错误每 10min 一条，不中断流
	}
	c.signal()
```

- [ ] **Step 1: 写覆盖缺口与 ACK 越界测试**

```go
// flush_test.go
func TestCorruptRetireReportedOncePerWindow(t *testing.T) {
	q := &readBatchQueue{}
	q.appended = make(chan *agentv1.RuntimeEvent, 8)
	raw, _ := proto.Marshal(&agentv1.RuntimeEvent{EventId: "ok", Sequence: 4})
	q.events = []spool.Event{
		{Sequence: 1, Data: []byte("bad-1")},
		{Sequence: 2, Data: []byte("bad-2")},
		{Sequence: 4, Data: raw},
	}
	c := &Client{spool: q, logger: slog.Default()}

	if _, _, err := c.flush(&recordingStream{}, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-q.appended:
		if ev.GetNativeEventName() != "spool.skipped" {
			t.Fatalf("覆盖事件名 = %q", ev.GetNativeEventName())
		}
		if len(ev.GetFieldCoverage()) == 0 {
			t.Fatal("覆盖事件缺少 FieldCoverage")
		}
	case <-time.After(time.Second):
		t.Fatal("未上报覆盖缺口事件")
	}

	// 窗口内再回收一条：不得重复上报。
	q.events = append(q.events, spool.Event{Sequence: 5, Data: []byte("bad-3")})
	if _, _, err := c.flush(&recordingStream{}, 4); err != nil {
		t.Fatal(err)
	}
	select {
	case <-q.appended:
		t.Fatal("同一限流窗口内重复上报覆盖事件")
	case <-time.After(50 * time.Millisecond):
	}
}
```

`readBatchQueue.AppendFunc` 需要把覆盖事件解析后推入 `appended`（测试内实现，签名 `func (q *readBatchQueue) AppendFunc(build func(uint64) []byte) (spool.Event, error)`）。

```go
// receiver_test.go
func TestAckOutOfRangeDoesNotBreakStream(t *testing.T) {
	srv := &ackScriptServer{// Welcome 后先发越界 ACK（>nextSeq-1），再正常 ACK 事件
	}
	conn := startServer(t, srv)
	sp := &readBatchQueue{}
	client := NewClient(slog.Default(), conn, sp, "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	logs := &countingHandler{}
	client.logger = slog.New(logs)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go client.Start(ctx)
	client.Enqueue(&agentv1.RuntimeEvent{EventId: "e", NativeEventName: "PreToolUse"})
	go func() { _ = client.Run(ctx) }()
	if !srv.waitEventSeen(time.Second) {
		t.Fatal("越界 ACK 后流中断，未继续上报事件")
	}
	if n := logs.count("ACK"); n > 1 {
		t.Fatalf("越界 ACK 日志 %d 条，应限频", n)
	}
}

func TestDroppedReadsSpoolStats(t *testing.T) {
	q := &readBatchQueue{stats: spool.Stats{Dropped: 7}}
	c := &Client{spool: q}
	if got := c.Dropped(); got != 7 {
		t.Fatalf("Dropped() = %d，期望 7", got)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run 'TestCorruptRetireReportedOncePerWindow|TestAckOutOfRangeDoesNotBreakStream|TestDroppedReadsSpoolStats' -count=1`
Expected: 编译失败（`readBatchQueue.appended`/`SpoolStats`/`Dropped` 读 `Stats` 尚不存在）。

- [ ] **Step 3: 实现 noteSkipped/recordSkipped、ACK 错误限频与 Stats 读取**

按 `Interfaces` 实现；`flush` 在 `Retire` 成功后调用 `c.noteSkipped(ev.Sequence)`（Task 2 Step 5 已接线，本任务补齐函数体与限流）。`logAckError` 复用 `reconnect.go` 的迁移限流思路（`lastAckErrCode/lastAckErrAt`，10min）。

- [ ] **Step 4: 运行确认通过**

Run: `go test ./agent/internal/transport/ -run 'TestCorruptRetire|TestAckOutOfRange|TestDroppedReadsSpoolStats|TestFlush' -race -count=1 -v`
Expected: 全 PASS。

- [ ] **Step 5: 提交**

```bash
gofmt -w agent/internal/transport/
go test ./agent/internal/transport/ -race -count=1
git add agent/internal/transport/sender.go agent/internal/transport/receiver.go agent/internal/transport/client.go agent/internal/transport/flush_test.go agent/internal/transport/receiver_test.go
git commit -m "fix(agent/transport): ACK 越界限频、损坏记录覆盖缺口上报与 Stats 读取"
```

---

### Task 10: 能力变化上报与装配收尾（全量验证）

**Files:**
- Modify: `agent/internal/app/discovery.go`（每轮发现后按指纹上报）、`agent/internal/app/capabilities.go`（`capabilityFingerprint`）、`agent/internal/app/app.go`（`OnConnect` 包装、首次上报）
- Test: `agent/internal/app/capabilities_test.go`、`agent/internal/transport/sender_test.go`（追加能力中途上报测试）

**Interfaces:**
- Consumes: `Client.SendCapabilities`、`App.aggregateCapabilities`。
- Produces:
  - `func capabilityFingerprint(caps []*agentv1.AgentCapability) string`（稳定排序 + `name|state|reason` 拼接的 SHA-256）
  - `func (a *App) reportCapabilities(client *transport.Client)`：指纹与上次不同才调用 `SetCapabilities` + `SendCapabilities`
  - `App` 字段 `capSig string`（`identMu` 之外的独立锁或复用 `snapshotMu`）

- [ ] **Step 1: 写能力上报测试**

```go
// agent/internal/transport/sender_test.go
func TestSendCapabilitiesMidStream(t *testing.T) {
	srv, conn := startCapServer(t) // 记录 CapabilityReport 帧
	client := NewClient(slog.Default(), conn, spool.NewSpool(10), "inst-1", "0.1.0", "darwin", "arm64")
	client.SetHeartbeatInterval(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go client.Start(ctx)
	go func() { _ = client.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	client.SendCapabilities([]*agentv1.AgentCapability{{Name: "hook:observe", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED}})
	if !srv.waitCapability(time.Second) {
		t.Fatal("中途能力上报未送达")
	}
}
```

```go
// agent/internal/app/capabilities_test.go
func TestCapabilityFingerprintStable(t *testing.T) {
	a := []*agentv1.AgentCapability{{Name: "b"}, {Name: "a"}}
	b := []*agentv1.AgentCapability{{Name: "a"}, {Name: "b"}}
	if capabilityFingerprint(a) != capabilityFingerprint(b) {
		t.Fatal("指纹对顺序敏感")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./agent/internal/transport/ -run TestSendCapabilitiesMidStream -count=1 && go test ./agent/internal/app/ -run TestCapabilityFingerprint -count=1`
Expected: 编译失败。

- [ ] **Step 3: 实现指纹与上报**

`capabilities.go`：排序副本后哈希。`discovery.go` `runDiscovery` 末尾调用 `a.reportCapabilities(client)`（client 已是参数）。`app.Run` 首轮上报改走同一函数；`OnConnect` 包装：

```go
client.SetCallbacks(transport.Callbacks{
	OnPolicy:       a.applyPolicy,
	OnCommand:      a.handleCommand,
	OnUpgradeOffer: a.handleUpgradeOffer,
	OnConnect: func() {
		client.SetStatus("ok")
		a.resendSnapshots()
	},
})
```

注意：`OnConnect` 里 `SendAssetSnapshot` 入 outbox（易失帧），与本任务的能力上报互不影响（能力已在 Hello 后由 transport 重发，指纹上报只补“运行中变化”）。

- [ ] **Step 4: 全量验证**

Run:

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l agent
go vet ./agent/...
go test ./agent/... -count=1
go test -race ./agent/internal/transport/... ./agent/internal/app/... -count=1
go build ./agent/cmd/axivow-agent
```

Expected: `gofmt -l` 无输出；vet/test/build 全部通过；race 无告警。

- [ ] **Step 5: 提交**

```bash
git add agent/internal/app/discovery.go agent/internal/app/capabilities.go agent/internal/app/app.go agent/internal/app/capabilities_test.go agent/internal/transport/sender_test.go
git commit -m "feat(agent): 能力指纹变化时中途重报，OnConnect 恢复 ok 状态"
```

---

## 迁移与兼容

**协议：** 无变化。未修改 `api/proto/`、`api/gen/`、`backend/`；消息类型与字段不变。跳过事件通过既有 `RuntimeEvent.FieldCoverage` 上报。

**命令确认语义变化（需 Backend 契约负责人确认，逐项）：**
1. `ActionResult` 不再与命令同帧紧邻返回：可能被后续消息、事件批次或重连推迟。Backend 的 `handleActionResult` 与超时/TTL 逻辑必须接受任意时刻到达，且不得把“未立即收到结果”当作失败重投风暴的依据。
2. 结果帧跨流保留（at-least-once）：同一 `command_id` 可能重复到达；Backend 必须按 `command_id`（必要时 `nonce`）幂等。
3. 重复命令的本地防护依赖 agent 的 `(command_id, nonce)` journal（`agent/internal/app/command_journal.go`）；Backend 重投时机（`pushPending` 周期 + command TTL）需与该防御共存，确认不存在“同一命令在 TTL 内被执行两次”的窗口。
4. Ack 语义（W1 最终契约已定）：`flush` 用 `ReadBatch` 按字节预算取批并按 `nextAfter` 推进；损坏记录 `Retire(seq, "unmarshal_failed")`；ACK 经 `handleAck`（越界夹取 + `ErrAckOutOfRange`）。仍需 Backend 确认：`IngestEvents` 对 `(installation_id, sequence)` 幂等且按批次原子，保证 max-seq ACK 是可靠水位；`AppendFunc` 写失败上报（心跳/覆盖缺口）能被 Backend 摄入。
5. 覆盖事件 `spool.skipped`：确认 Backend 摄入并展示 `field_coverage`（无需新字段）。
6. **发布门禁：** Backend `grpc.NewServer`（`backend/internal/app/api.go:552`）增加 `grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10s, PermitWithoutStream: true})`；先合入 Backend，再发布启用 30s keepalive 的 Agent。
7. 心跳不回包：应用看门狗只覆盖“有未确认事件”的场景；空闲半开依赖 gRPC keepalive。若 Backend 未来给心跳加回执，可把看门狗扩展到空闲场景（不在本计划）。

## 验收门槛

**命令（在仓库根目录执行）：**

```bash
gofmt -l agent                                      # 期望无输出
go vet ./agent/...                                  # 期望通过
go test ./agent/... -count=1                        # 期望全部通过
go test -race ./agent/internal/transport/... ./agent/internal/app/... -count=1   # 期望无 race
go build ./agent/cmd/axivow-agent                   # 期望成功
```

**量化目标（对应测试）：**

| 目标 | 阈值 | 测试 |
| --- | --- | --- |
| 发送串行 | 0 次并发 Send（-race） | Task 1 `TestSingleSenderUnderConcurrentPressure` |
| 慢回调不阻塞 ACK | `OnPolicy` 阻塞 5s 期间 ACK ≤1s 内推进 | Task 3 `TestSlowPolicyCallbackDoesNotBlockAck` |
| 半开/停滞检测 | ≤ 3 个心跳周期（默认 90s；测试 100ms 间隔断言 <450ms） | Task 6 `TestStreamStalledWithoutAckTriggersReconnect` |
| 退避复位 | 稳定 ≥60s 后下一次等待 ∈ [500ms,1s) | Task 7 `TestBackoffResetsAfterStableStream` |
| 令牌失效 | degraded 上报 1 次、身份热更新 ≤1 个重试周期、日志 1 条/状态迁移 | Task 8 `TestUnauthenticatedReloadsIdentity...` |
| 重连不串流 | 新流首帧 Hello；易失帧仅 OnConnect 重发 1 份；无重复事件 | Task 2 `TestReconnectDoesNotReuseStaleVolatileFrames` |
| 积压恢复 | 1 万条 ≤2s 排空 | Task 2 `TestBacklogDrainsWithinTarget` |
| 命令去重 | 100 条重复命令只执行 1 次 | Task 4 `TestCommandWorkerDedupes...` |
| 升级单飞 | 同 JobId 只执行 1 次，并发 offer 被拒绝 | Task 5 `TestUpgradeOfferSingleFlight` |
| 损坏记录/预算 | 预算截断、单条超预算独立发送、损坏记录显式 `Retire` 且只上报一条覆盖事件/分钟 | Task 2 Step 5 + Task 9 `TestCorruptRetireReportedOncePerWindow` |

## 风险

1. **grpc-go 版本行为**：keepalive 与 `EnforcementPolicy` 的默认值随版本可能变化（当前 v1.84.0）。升级 grpc-go 时必须重跑 Task 6 测试并复核 Backend 的 enforcement 配置；客户端 ping 被 `GOAWAY(ENHANCE_YOUR_CALM)` 时表现为 `Unavailable`，受退避约束但会频繁重连，属于可观测的发布风险。
2. **Kill Switch 同步语义**：命令执行移出接收循环后，结果可能延迟或在重启时丢失（进程被杀/升级重启）；但 kill 副作用本身不被流断开取消。Backend 必须按确认项 1-3 处理；若要求“结果不可丢”，需要命令结果落盘（不在本计划）。
3. **降级时事件顺序**：控制结果帧跨流重发与事件批次分属不同消息类型，Backend 分别处理；事件批次顺序仍严格递增。跨流重发可能让 Backend 先看到 result 后看到其依赖事件（若命令触发了事件），确认项 3 需覆盖。
4. **升级内存占用**：下载仍为 256MiB 上限的整体读入内存（`upgrade.go`），本计划只解决“阻塞接收循环”，流式下载与内存上限另案处理。
5. **worker 丢弃语义**：命令队列满时丢弃投递依赖 Backend 重投；若 Backend 重投间隔大于命令 TTL，命令会失效——确认项 3 必须核对。
6. **时序测试稳定性**：半开/退避/慢回调测试依赖定时器，阈值留了 1.5×～2× 裕量；CI 高负载下若抖动，优先放大阈值而不是删除断言。
7. **范围外**：不涉及 W1 的 spool 实现（分段日志、`ReadBatch/Retire/Ack` 语义）、W5 的 egress 应用与恢复 defer。W1 与 W4 都改 `client.go`：按“与 W1 的合并规则”逐段合并，先 W1 后 W4；合入时重跑 transport 全量测试，重点验证 `flush` 游标、`ReadBatch` 预算与 `Callback` 签名变更。
