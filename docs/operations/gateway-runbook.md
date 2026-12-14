# AI Security Gateway Runbook

## 启动

1. 准备 `/etc/axivow/gateway.yaml`（独立/生产部署参考 `configs/gateway.yaml`；Compose 组合使用仓库内的 `deployments/docker/gateway.yaml`，已把 `controlPlane.baseURL` 指向 Compose 网络内的 `http://api:8080`）。
2. 将控制面令牌、Key HMAC secret 等敏感文件放入 `/etc/axivow/secrets`，权限 0600；Bundle 公钥 `bundle.pub` 是公开材料，可保持 0644 或 0600（但 Linux 上需容器用户 65532 可读）。Docker Compose（`compose.gateway.yaml`）把 `deployments/docker/secrets` 只读挂载到该路径，与 api 共用同一份文件：
   - `gateway-control-token`：与 Backend `gateway.token_file`（Compose 的 `deployments/docker/backend.yaml`）指向的文件内容一致；缺失时 Backend 禁用 Bundle 端点，网关无法获得路由与策略。
   - `bundle.pub`：Backend `policy_signing.key_file` 对应的公钥，导出命令见下文“控制面接入”。
   - `policy-signing-key.pem`：同时作为网关 `secrets.keyHMACFile`，必须与 Backend `policy_signing.key_file` 是同一份文件。
   - 可选 `gateway-kek`（32 字节，0600）：只在 Backend 的 `gateway.kek_file` 使用；网关数据面不持有 KEK，`gateway.yaml` 不配置 `secrets.kekFile`。
   - TLS 证书与私钥不在默认组合中；本地 Compose 监听明文 HTTP 8443，生产必须由外部 TLS 终止，或取消注释 `gateway.yaml` 的 `listen.tls` 并只读挂载证书目录 `./tls`。
   - `secrets.keyHMACFile` 是必填项。为空、文件不可读、权限宽于 0600（非 Windows），或文件为 PEM ed25519 私钥但其公钥与 `controlPlane.bundlePublicKeyFile` 不一致时，网关启动直接失败，不会以“无虚拟 Key 校验”的状态运行。
   - HMAC 校验必须使用与 Backend `policy_signing.key_file` 完全相同的字节（Backend 从该文件派生虚拟 Key 的哈希），因此推荐直接挂载同一个 PEM 文件。
3. 启动（叠加在 Control Plane 上；`gateway` 服务声明了 profile，需显式启用）：

```bash
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
```

## 健康检查与冒烟

基础探针（独立/生产 TLS 部署）：

```bash
curl -fsS https://gateway.local:8443/livez
curl -fsS https://gateway.local:8443/readyz
curl -fsS https://gateway.local:8443/metrics | head
```

本地 Compose 默认不启用网关 TLS（8443 明文，仅本机/受控内网），探针改用 HTTP：

```bash
curl -fsS http://127.0.0.1:8443/livez
curl -fsS http://127.0.0.1:8443/readyz
curl -fsS http://127.0.0.1:8443/metrics | head
```

`/readyz` 返回 503 表示 Bundle 未加载或已超过 `expiresAt + controlPlane.maxStaleness`（默认宽限 10 分钟）；先检查控制面与 `/var/lib/axivow/gateway/bundle.lkg`。`/readyz` 与请求路径使用同一过期边界，避免“探针说就绪但请求被拒”的不一致。

一键冒烟（`scripts/gateway/smoke.sh`）：

```bash
# 仅存活/就绪检查
BASE_URL=https://gateway.local:8443 scripts/gateway/smoke.sh

# 附带一次最小 chat 转发校验（需要虚拟 Key）
BASE_URL=https://gateway.local:8443 \
API_KEY_FILE=/etc/axivow/secrets/gateway-smoke-key \
  scripts/gateway/smoke.sh

# 本地自签证书
BASE_URL=https://127.0.0.1:8443 INSECURE=1 scripts/gateway/smoke.sh

# 本地 Compose（网关明文 HTTP）
BASE_URL=http://127.0.0.1:8443 scripts/gateway/smoke.sh
```

- 脚本依次检查 `/livez`、`/readyz`；两者非 200 时退出非零并给出排查提示。
- 提供 `API_KEY` 或 `API_KEY_FILE` 时，额外向 `/v1/chat/completions` 发送一次最小请求，断言非 5xx；未提供时明确输出 SKIP，不把未验证模型转发当成通过。
- Key 通过 `API_KEY_FILE`（0600）读取，避免写入脚本、仓库或命令行历史；脚本不写死任何密钥。
- 验证上游转发时应使用真实可用的虚拟 Key 与已发布路由；4xx 只告警不失败，需结合网关日志确认是否为路由/鉴权/上游参数问题。

## 请求标识与 App 归属

网关区分客户端请求 ID 与服务端请求 ID，二者不混用：

| 头 | 来源 | 用途 |
| --- | --- | --- |
| `X-Request-Id` | 客户端（供应商/SDK 自带） | 仅作请求元数据：原样保留在请求记录原文（`gateway_request_logs` 的 request 文本）并照常透传到上游。**不**作为审计、trace、请求记录的主键，也不参与正文采样。 |
| `X-Axivow-Request-Id` | 网关（capture 中间件最外层，`crypto/rand` 16 字节十六进制） | 该请求唯一的服务端 ID。审计 `event_id`/`request_id`、trace `id`、请求记录 `request_id` 以及 `trace.captureSample` 的采样哈希全部使用它。客户端传入该头会被网关覆盖，不能用来固定或复用 ID。 |

行为说明：

- 每次请求都生成新的服务端 ID；客户端重复提交相同的 `X-Request-Id`（或伪造 `X-Axivow-Request-Id`）不会造成审计被 `ON CONFLICT` 丢弃、请求记录被覆盖，也不能规避 20% 等采样比例。
- capture 中间件未启用（`audit.captureBodies=false` 或无控制面令牌）时，pipeline 自行生成服务端 ID；此时任何客户端传入的 `X-Axivow-Request-Id` 都不会被采信为主键。
- 未进入 pipeline 的请求（如鉴权失败）由 capture 的 fallback 审计记录，使用与 pipeline 相同的服务端 ID；同一次请求只产生一条审计/请求记录，不存在两个不同 ID。

App 归属规则：

- 请求通过虚拟 Key 鉴权时，`app_id` 一律取 Key 绑定的 AppID；客户端 `X-Axivow-App` 不会覆盖它，审计与 trace 归属到 Key 所属应用。
- 仅 pass-through 路由（无 `auth.Identity`）使用客户端 `X-Axivow-App` 作为 `app_id`；缺省时为空，不做推断。
- capture 的 fallback 审计与 pipeline 同源：优先上下文中已验证的 Key 身份，其次复用 pipeline 解析出的 AppID，最后才回退到客户端头。审计和 trace 的 AppID 可能为空（无身份且未提供头），控制台按“未知应用”展示，不代表安全通过。

## 性能基准与回归

基准入口为 `test/load/gateway/run.sh`，覆盖 `inspect.Compile/Scan`、`stream` Framer 与 Detector、`trace.Recorder`、`proxy` 透传与 SSE。

```bash
# 首次运行：生成当前环境的基线（test/load/gateway/out/baseline.txt）
test/load/gateway/run.sh

# 后续运行：输出 current 并与 baseline 对比
BENCH_COUNT=5 test/load/gateway/run.sh

# CI 包装入口；可用 BENCHTIME 缩短单次时长
BENCHTIME=100ms scripts/ci/gateway-bench.sh
```

- 安装 `benchstat` 后脚本会打印基线/当前对比：`go install golang.org/x/perf/cmd/benchstat@latest`；未安装时只输出文件路径与安装提示，不伪造回归结论。
- 基线必须来自目标部署环境，记录主机、CPU、Go 版本与命令行；不要混用不同机器的数据。
- 回归阈值按 M0b 实测基线与部署目标确定，脚本不硬编码百分比阈值；出现明显劣化时再结合 `benchstat` 的 p 值人工判断是否阻断发布。
- 环境变量：`OUT_DIR`（输出目录）、`BENCH_COUNT`（重复次数，默认 5）、`BENCHTIME`（单次时长）、`PKG`（测试包）。
- 1 小时每夜 soak 尚未纳入自动化；可用 `scripts/ci/gateway-soak.sh <url> <key> 1h 600` 手动执行，脚本每 30 秒采样 RSS/fd。
- **2026-11-05 实测（本机 macOS arm64，独立网关实例 + mock 上游）**：600 rps × 3600s，请求 **2,114,070**、错误 **0**；p50 **0.51ms**、p95 **1.22ms**、p99 **2.70ms**；TTFT p50 **0.38ms**、p99 **2.39ms**；RSS 起始 16.9MB → 结束 33.5MB（峰值 34.3MB），fd 12 → 37（峰值 47），无持续增长。
- 该结果验证的是单实例在目标速率下的稳定性；mock 上游不含真实供应商网络延迟，600 rps 是 50M/日（≈579 rps）的近似，不等于生产供应商容量承诺。
- 首轮 soak 曾暴露内存兜底 store 无上限（6 分钟 RSS 430MB），已改为有界（各保留 2000 条）；上述为修复后的结果。
- **2026-11-05 真实供应商实测（本机网关 → DeepSeek `https://api.deepseek.com/anthropic`，模型 `deepseek-v4-flash`）**：`test/load/gateway/loadgen` 原实现只统计传输错误，会把 4xx/5xx 当作成功；现已改为非 2xx 计为错误并输出 `statuses` 与首个错误响应体，重测结果如下：
  - 8 rps × 60s：479 请求，HTTP 200 479，错误 0；p50 **835ms**、p95 **1.19s**、p99 **1.33s**；TTFT p50 835ms、p99 1.33s。
  - 20 rps × 15s：299 请求，HTTP 200 299，错误 0；p50 852ms、p95 1.13s、p99 1.19s。
  - 流式（`stream:true`）单请求校验：SSE 事件完整，包含 `message_start`、`content_block_start/delta/stop`、`message_delta`、`message_stop`。
  - 该链路是控制台创建 Provider/路由/虚拟 Key → 签名 Bundle → 网关注入凭证 → 真实 DeepSeek。延迟主要来自供应商（~0.8s），网关自身开销未单独拆分。
  - 未验证 50M/日真实供应商容量：按当前 600 rpm 配额（令牌桶容量 600、10 rps 补充）无法持续跑 579 rps，且会产生真实供应商费用；50M 口径仍是算术推导。

### 性能修复与批量上报（2026-11-05）

- **DLP 预过滤**：`inspect.Compiled` 用 `regexp/syntax` 提取“每次匹配必然包含”的字面量，文本不含该字面量时跳过规则；内置 66 条规则中 52 条获得预过滤。真实 33 条 request 规则扫描：4KB 3.24ms → **1.66ms**，20KB 16.62ms → **8.56ms**。规则查找表与按方向索引在编译期缓存，`Redact`/`Evaluate` 不再每次重建 map。
- **流式检测**：`Detector.Feed` 每个 delta 只做一次全量扫描并复用 hits；`MaxLen` 改为语法树上界，修复 `\d{16}` 等量词被低估导致的跨块漏检。含无界模式时 holdback 上限为 4096 字节，这是明确的安全上限；代价是 20KB 流式文本在存在 redact/block 规则时逐 delta 扫描成本较高，当前 Bundle 全为 alert/observe，走“结束后一次扫描”路径。
- **SSE 重写**：无有效 redact/block 响应规则时不再逐事件 JSON 解析/重写，直接观察或透传；有规则时未命中的事件原样回写。observe-only 场景基准从 334–398µs 降到 **100–108µs**，分配减少约 91%；纯透传从 372–418µs 降到 **77–81µs**。
- **SSE 帧解析**：改为 `bufio.ReadSlice` 批量读取，100 事件从约 70µs 降到 **22µs**；事件字节与换行符保持原样。
- **路由匹配**：精确 host 索引 + 通配列表，1000 条路由从约 6µs 降到约 **70ns**；proxy 复用 routing 中间件已匹配的路由，不再二次匹配。
- **响应侧 findings**：非流式 JSON 的 alert/observe 命中现在写入 trace、audit 与 `runtime_events(direction=response)`；流式在存在任意 response 规则时累积响应文本（上限 1MiB）并在结束后扫描一次，同一规则按 count 聚合；超过上限写入 `gateway.response_scan_truncated` 覆盖缺口标记。有 redact/block 规则的流式路径仍逐事件脱敏，结束扫描同时补齐 alert/observe 命中（只记录 findings，不改已发送内容）。
- **请求记录批量上报**：网关按最多 50 条 / 200ms / 8MiB 聚合，Backend 同一端点兼容单条与 `{"items":[...]}`（最多 100 条、整包 ≤32MiB、单条 request+response ≤32MiB），用 `pgx.Batch` 一次往返写入。本机 600 rps × 10s 实测 5,970/5,971 条落库、0 丢弃。
- **捕获内存**：新增 `audit.maxCaptureRequestBytes` / `maxCaptureResponseBytes`（0 继承 `maxCaptureBytes`，上限 16MiB）；队列满时先判断容量，不再构造 1–2MiB 字符串后丢弃。
- **trace 批量写入**：Backend trace ingest 改为一次 `WriteBatch` + 一次 `PutContentBatch`，保留逐条回退。
- **凭证缓存**：按 provider 的 singleflight，TTL 到期瞬间并发请求只回源一次。
- **队列丢弃指标**：`/metrics` 新增 `gateway_queue_dropped_total{queue="audit|trace|events|capture"}`，每秒从各 sink 采样；队列满不再只靠日志发现。
- 端到端对照（4KB 请求、真实 DeepSeek、8 rps）：网关 CPU 约 **4.93ms/请求 → 3.32ms/请求**；仍主要花在 33 条 DLP 规则扫描与上游 TLS/JSON 处理上。该数字来自不同进程运行，仅作趋势参考。


## 容量限制与超时

数据面最外层执行并发与请求体保护；`/livez`、`/readyz`、`/metrics` 不受并发上限和请求体上限约束，便于饱和时继续观测。

| 配置 | 默认 | 作用与语义 |
| --- | --- | --- |
| `limits.maxConcurrentRequests` | 2000 | 全局在途请求上限。饱和返回 429 `server_busy`，不进入路由、鉴权、捕获或审计。 |
| `limits.maxConcurrentStrict` | 32 | strict 路由整包缓冲并发上限。饱和时在写出任何响应字节前返回 503 `strict_capacity_exceeded`。 |
| `limits.maxRequestBodyBytes` | 32MiB | 请求体上限。已知 `Content-Length` 超限在进入数据面前返回 413 `body_too_large`；chunked/未知长度体在读取超限时同样映射为 413。 |
| `limits.maxInspectBodyBytes` | 2MiB | 请求方向 DLP 检查上限，必须不大于 `maxRequestBodyBytes`。 |
| `limits.maxResponseBufferBytes` | 4MiB | 非流式 JSON 响应检查上限；`response` 规则生效时超限返回 502 `response_not_inspectable`，不再回放未检查输出。 |
| `limits.maxStrictBufferBytes` | 8MiB | strict 路由整包缓冲上限，独立于 JSON 上限。 |
| `limits.serverReadTimeout` | 30s | HTTP 单请求读取超时（含请求体），不约束响应写入。 |
| `limits.serverIdleTimeout` | 120s | keep-alive 空闲连接回收。 |
| `timeouts.upstreamIdle` | 120s | 上游 `http.Transport.IdleConnTimeout`。 |

响应语义：

- 429 `{"error":{"message":"server_busy","code":"server_busy"}}`，指标 `gateway_requests_total{route="server_busy",status="429"}`。
- 413 `{"error":{"message":"body_too_large","code":"body_too_large"}}`，指标 `gateway_requests_total{route="body_too_large",status="413"}`。
- 503 `{"error":{"message":"strict_capacity_exceeded","code":"strict_capacity_exceeded"}}`：strict 缓冲饱和，失败关闭，不回落为未检查输出。
- 三种拒绝都是容量保护，不是 DLP 策略判定；请求在进入路由/鉴权/捕获/审计前结束，不会产生 `allow` 审计。若 `maxInspectBodyBytes` 等于 `maxRequestBodyBytes`，pipeline 读取超限被 `http.MaxBytesReader` 截断时同样失败关闭：客户端收到 413 `body_too_large`，审计为 `decision=deny`，不存在把未检查请求放行的分支（实现细节见下文「请求/响应 DLP 失败语义」）。
- `WriteTimeout` 固定为 0，避免截断 SSE；容量拒绝发生在响应写出之前。

超时说明：

- `timeouts.upstreamDial`、`upstreamTLSHandshake`、`upstreamResponseHeader` 分别控制上游拨号、TLS 握手和响应头等待。
- 同步 DLP 扫描不可中断，因此没有提供扫描超时配置：能命中规则的正则扫描是安全判定的一部分，强制中断会造成半扫描或漏检；请求级超时由 server Read/Idle 与上游超时控制。
- 多副本部署时并发上限按实例生效，集群总量约为配置值 × 副本数。

调优建议：

- 提高 `maxConcurrentRequests` 前先按 `maxRequestBodyBytes`、响应缓冲、trace/capture 队列估算内存；429 持续出现时结合 `/metrics` 的队列丢弃指标与上游延迟判断是扩容还是限流。
- `maxConcurrentStrict` 增高会放大 strict 路由内存占用（每并发最多 `maxStrictBufferBytes`）；503 持续出现应优先检查上游慢响应和 strict 规则范围。

## 证书轮换

替换证书与私钥文件后调用 `TLSReloader.Reload`（当前版本在下次启动时生效；热更新入口见 `server/tls.go`）。

## 控制面不可用与失败关闭

网关继续使用 last-known-good。检查网关进程日志（网关以 JSON 写标准输出，没有独立的
日志文件配置；Compose 部署用下面的命令，systemd/前台运行时直接看进程输出）：

```bash
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml logs --tail=100 gateway
```

失败语义（默认 `failureMode.request: closed`）：

- Bundle 从未加载，或已超过 `expiresAt + controlPlane.maxStaleness`（默认 10m）时，数据面在路由、鉴权、捕获和凭证注入之前直接返回
  `503 {"error":{"message":"policy_stale","code":"policy_stale"}}`，同时上报 `gateway_requests_total{route="policy_stale",status="503"}`。
- 宽限期内（刚过 `expiresAt` 但未超过 `maxStaleness`）请求继续使用当前 Bundle 放行。
- 只有显式配置 `failureMode.request: open` 才会在 Bundle 不可用时继续转发；这表示接受“策略未知仍转发”的风险，不作为推荐默认值。
- `failureMode.response` 为响应侧失败语义预留，当前请求入口不读取；默认值同为 `closed`。
- 恢复控制面后，最迟一个 `pollInterval`（默认 15s）内拉取到新 Bundle，`/readyz` 与请求路径同时恢复。

## 请求/响应 DLP 失败语义（大 body、非 JSON、不可检查响应）

“需要强制检查”指请求方向存在生效的 `block`/`redact` 规则，或当前虚拟 Key 配置了非空 `allowedModels`。满足任一条件时，无法检查的请求不再放行：

- `Content-Type` 非空且不是 `application/json`：返回 `415 {"error":{"message":"unsupported_content_type","code":"unsupported_content_type"}}`，审计 `decision=deny, action=rejected_content_type`。
- 请求体超过 `limits.maxInspectBodyBytes`：返回 `413 {"error":{"message":"body_too_large_for_policy","code":"body_too_large_for_policy"}}`，审计 `decision=deny, action=rejected_large_body`。
- 模型白名单在任何转发之前校验；Key 配置了 `allowedModels` 而请求无法解析出 model（包括空 body、非 JSON、超限 body）时返回 `403 model_not_allowed`。
- 只有 `alert`/`observe` 规则且 Key 没有模型白名单时保持放行，但审计明确记录 `skipped_large_body` / `skipped_content_type`。这是已知的检查覆盖缺口，不能当作安全通过。
- 请求体无法读取（连接中断、被 `http.MaxBytesReader` 截断、其他读取错误）：强制检查时按失败关闭处理——`http.MaxBytesError` 返回 `413 {"error":{"message":"body_too_large","code":"body_too_large"}}`，其他读取错误返回 `400 {"error":{"message":"read_body_failed","code":"read_body_failed"}}`；审计 `decision=deny`，不转发未检查请求，trace 增加 `request_coverage` span。未强制检查时保持既有放行并审计 `read_body_failed`。
- 请求不匹配任何已配置协议（`no_protocol_match`）：强制检查时返回 `415 {"error":{"message":"no_protocol_match","code":"no_protocol_match"}}`，`decision=deny` 审计；否则放行。
- 请求体 JSON 解析失败（`parse_failed`）：强制检查时返回 `400`，`decision=deny` 审计；否则放行。两种情况都保留既有 `inspect` span 并新增 `request_coverage` span，便于在 trace 中区分“解析失败”与覆盖缺口。
- 请求脱敏改写失败（`redact_failed`，只在非 observe 的 redact 决策下出现）：返回 `500 {"error":{"message":"redact_failed","code":"redact_failed"}}`，`decision=deny` 审计，不把未脱敏原文转发。

响应侧在 Bundle 存在 `response` 方向规则时启用失败关闭（`limits.maxStrictBufferBytes` 为缓冲上限）：

- 上游返回非空 `Content-Encoding`（含压缩 SSE）：网关无法检查正文，返回 `502 {"error":{"message":"response_not_inspectable","code":"response_not_inspectable"}}`，不再原样回放。
- JSON 响应超过 `limits.maxStrictBufferBytes`：同样返回 502，不再回放未检查的模型输出。
- Bundle 没有 `response` 规则时保持透传（不额外失败），但也不会把该响应标记为已检查。
- 响应流式 `block` 依赖 route 的 `streamingProfile: strict`（全缓冲）。发布时若存在生效的 response `block` 规则而任一 route 不是 strict，发布失败并返回 `block rule requires strict streamingProfile on all routes`；网关加载到违反该约束的旧 Bundle 时会拒绝应用并在日志记录 `bundle rejected: response block rules require strict streamingProfile on every route`，继续使用上一版本。
- 非 JSON、非 SSE 的非流式响应（如 `text/plain`、`application/x-ndjson`）：无法被 JSON 检查器解析，默认透传正文与状态码（不因无法检查而失败）；若请求进入时存在生效的 `response` 规则，trace 记录覆盖缺口 finding `gateway.response_content_type_unscanned`（`action=unscanned`、`detector=gateway.coverage_gap`、`field_path=$response.body`）。
- OpenAI Responses SSE（入站路径按 `/responses` 协议后缀匹配，不依赖出站 provider BaseURL 路径）：流式事件没有 `choices`/`delta` 结构，inline 流式检查不适用；无论是否配置 SSE 包装，trace 记录协议级覆盖缺口 `gateway.responses_stream_unscanned`（`field_path=$response.stream`）。若 Responses 事件出现在非标准路径上，Recorder 以事件顶层 `type`（`response.*`）兜底标记。这与流式工具参数的边界同属“发送时未检查”，不是检测结论。
- 非空 `Content-Encoding`（含压缩 JSON、压缩 SSE）不写覆盖缺口：这些响应本就不进入任何检查路径；存在 `response` 规则时仍按上面的 502 `response_not_inspectable` 失败关闭。
- 覆盖缺口只写 trace/audit/response 事件（`action=unscanned`），不改变响应正文和状态码；缺口标记不代表检查通过，也不能计入“已检查”。
- 热更新时效不对称：响应侧失败关闭使用网关构造 `Options` 时的规则快照，而缺口标记使用请求进入 pipeline 时的运行时快照；热更新瞬间两者可能短暂不一致，下一个请求起一致。

排查：

```bash
# 被拒绝的请求（需审计入库）
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml logs gateway | grep -E "rejected_content_type|rejected_large_body|no_protocol_match|parse_failed|read_body_failed|redact_failed"
# 不可检查的响应
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml logs gateway | grep "response_not_inspectable"
```

覆盖缺口（`gateway.response_content_type_unscanned`、`gateway.responses_stream_unscanned`）不写应用日志，而是随 trace findings 入库；排查时查 `gateway_traces` 的 findings 或 response 事件的 `categories`，并结合 `request_coverage` span 判断请求侧覆盖状态，不能仅凭日志缺失推断“已检查”。

若要放行大于 `maxInspectBodyBytes` 的请求，应调整规则（改为仅 alert）或提升该限制，并确认相应内存与延迟成本；不要通过放宽 Content-Type 检查绕过强制 DLP。

## 流式协议 DLP 覆盖矩阵

“逐事件扫描”指流式重写器在事件到达时对文本字段做检测与脱敏（跨事件 holdback，敏感值被拆到多个 delta 也能识别）；“结束扫描”指存在任意 response 规则时 Recorder 累积文本（上限 1MiB），在请求结束后扫描一次，只产生 findings、不修改已发送内容。两者并行：有 redact/block 规则时仍逐事件脱敏，结束扫描只补充 findings。

| 协议 / 流式字段 | 逐事件扫描与脱敏 | 结束扫描（存在 response 规则时） | findings 出口 | 已知限制 |
| --- | --- | --- | --- | --- |
| OpenAI chat `delta.content` | 是（holdback） | 是 | trace / audit / `runtime_events(direction=response)` | 无 |
| OpenAI chat `delta.tool_calls[].function.arguments` | 是（每个 tool_call index 独立 holdback，在 arguments 字符串层跨片段脱敏；无可暂存尾部时保留原始字节） | 是（Recorder 累积片段） | alert 规则命中可在 trace / audit / response 事件看到 | 尾部在 `finish_reason` 非空、`[DONE]` 或 EOF 时以原 `tool_calls` 形状补发；并行/交错工具调用按 index 隔离。检测不是 JSON 结构感知的，跨 JSON 字段边界的拼接可能误报；替换文本若含 JSON 特殊字符会影响 arguments 内部结构（默认占位符不含）。 |
| Anthropic `text_delta.text` | 是（holdback） | 是 | 同上 | 无 |
| Anthropic `thinking_delta.thinking` | 是（与 text_delta 相同的检测语义，使用独立的 holdback 缓冲） | 是（与非流式扫描一致，thinking 计入累积文本） | 同上 | 脱敏后客户端看到的推理文本与上游不同，属预期行为 |
| Anthropic `input_json_delta.partial_json`（工具参数） | **否**：JSON 片段不能做文本替换，否则会产生非法 JSON | 是（累积片段做一次事后扫描，不修改已发送内容） | 每个流至少一条覆盖缺口 finding：`gateway.stream_tool_args_unscanned`（`action=unscanned`、`detector=gateway.coverage_gap`、`field_path=$response.tool_calls.arguments`），写入 trace、audit 与 response 事件 `categories` | 工具参数发送时未被检查/脱敏；缺口标记不代表参数安全 |
| OpenAI legacy `/v1/completions` 流式 `choices[].text` | 是（与 chat `delta.content` 相同的 holdback 检测/脱敏语义，未命中时保留原始字节） | 是（Recorder 累积 `choices[].text`） | trace / audit / `runtime_events(direction=response)` | 只扫描 `choices[0]`（与 chat 路径一致），`n>1` 的其余 choice 不保证覆盖；holdback 尾随文本在 `[DONE]` 前以 legacy text 形状的合成事件补齐；异常事件同时带 `delta` 与 `text` 时 delta 走流式 holdback、text 按事件无 holdback 脱敏 |
| 非流式 JSON 响应 | 全部字符串字段扫描/脱敏 | 不适用 | trace / audit / response 事件 | 受 `maxResponseBufferBytes` / strict 缓冲上限约束 |
| OpenAI Responses SSE（`/v1/responses`） | 否（事件无 `choices`/`delta` 结构） | 否 | 入站路径匹配时无条件写覆盖缺口 `gateway.responses_stream_unscanned`（`field_path=$response.stream`） | 流式内容发送时未检查；标记不改变事件字节 |
| 非流式非 JSON、非 SSE 响应（`text/plain`、`application/x-ndjson` 等） | 否（JSON 检查器不解析） | 不适用 | 存在生效 response 规则时写覆盖缺口 `gateway.response_content_type_unscanned`（`field_path=$response.body`） | 默认透传；零 response 规则部署不产生噪声标记 |

说明：

- `responseScan` 在 Bundle 存在任意 response 规则时开启（alert/observe/redact/block 均计入）。生效 redact/block 规则仍由流式重写器逐事件脱敏；结束扫描是响应 findings 的唯一来源，因此 redact/block 流式路径的 alert/observe 命中不再丢失，但结束扫描只针对 Recorder 捕获的上游原文，不会回改已发送内容。
- 覆盖缺口 finding 的 `action=unscanned` 不属于 allow/alert/redact/block；当一次响应只有缺口 finding 时，response 事件的 `decision` 走既有兜底记为 `truncated`。应检查 `rule_id` 是否出现来判断覆盖状态，不能把该事件当作“已检查”或安全通过。
- 缺口标记只表示“发送时未检查”。事后扫描（alert/observe 配置，或存在 redact/block 规则时）命中的内容已经发送给客户端，不会回改；缺口标记与命中 finding 同时出现时，不能把 `action=redact` 的 finding 理解为该工具参数字段已被脱敏。
- OpenAI 工具参数已在 arguments 字符串层做跨片段 holdback（按 tool_call index 隔离），但检测不是结构感知的：跨 JSON 字段拼接可能产生少量误报；替换文本若含引号等 JSON 特殊字符可能破坏 arguments 内部 JSON（默认占位符安全）。Anthropic 的 `input_json_delta.partial_json` 仍受 JSON 片段边界限制，只做事后扫描，跨片段拆分的敏感值可能漏报。
- 请求侧与响应侧的不对称是有意的：请求无法完整检查（`incomplete_inspection`）且存在强制规则时失败关闭（400），响应无法检查时默认透传并标记（用户批准的 A 方案）；两种情况都不能表述为“已检查”。

## LKG 签名与升级

- LKG 现在以 JSON 信封保存：`{"version":1,"raw":"<base64 bundle>","signature":"<base64 ed25519 签名>"}`，文件权限 0600，写入采用临时文件 + rename 原子替换。
- 启动时用 `controlPlane.bundlePublicKeyFile` 校验 LKG 签名；签名缺失、被篡改或不是合法信封时拒绝加载并记录错误。
- 升级步骤（从旧版网关升级）：
  1. 旧版本写下的 LKG 是无签名原始 YAML。新版本默认拒绝加载它（日志出现“LKG 不是有效的签名信封”），但网关仍会在控制面可达时通过 `Refresh` 拉取签名 Bundle，并按新格式重写 LKG。
  2. 如果升级窗口内控制面不可达、又必须保留旧 LKG 兜底，可临时设置 `controlPlane.allowUnsignedLKG: true` 并重启。该开关只影响本地 LKG，不放松在线 Bundle 的签名校验。
  3. 控制面恢复、LKG 被以签名信封重写后（可检查文件头部是否为 `{"version":1`），改回 `allowUnsignedLKG: false` 并重启，消除兼容窗口。
- 不要手工编辑 LKG；损坏后删除即可，网关会在控制面可达时重新写入。

## 控制面接入

1. Backend 配置 `gateway.token_file`（Compose 为 `deployments/docker/backend.yaml`，独立部署为 `configs/backend.yaml`），写入一个高熵随机串（0600）；未配置或文件缺失时 `/api/v1/gateway/bundles` 禁用。
2. 网关 `controlPlane.tokenFile` 指向内容相同的 Secret 文件；`controlPlane.baseURL` 指向 Backend（Compose 内为 `http://api:8080`）。
3. 网关 `controlPlane.bundlePublicKeyFile` 使用 Backend `policy_signing.key_file` 对应的公钥（与 Agent 策略公钥是同一把），导出方式（Compose 默认写到 `deployments/docker/secrets/bundle.pub`）：

```bash
openssl pkey -in deployments/docker/secrets/policy-signing-key.pem -pubout \
  -out deployments/docker/secrets/bundle.pub
```

4. `secrets.keyHMACFile` 必须指向与 Backend `policy_signing.key_file` 内容相同的文件（同一份密钥材料用于虚拟 Key 的 HMAC 校验）；不一致会导致所有虚拟 Key 校验失败。网关启动时校验该文件可读、权限 0600、非空，并在为 PEM ed25519 私钥时校对其公钥与 `bundlePublicKeyFile` 一致；任一项不满足即启动失败。
5. 修改并发布敏感信息防护策略后，Backend 只刷新网关规则快照并把控制台标记为「有未发布变更」；网关仍使用上一版签名 Bundle。必须在「AI Gateway → 模型与路由」发布一次，网关才会在 `pollInterval` 内拉取 `/api/v1/gateway/bundles`；响应带 `ETag` 与 `X-Axivow-Signature`，网关校验签名后才应用。Key 创建/禁用触发的自动发布同样会先刷新策略快照再签名。

### 服务令牌 scope

- 单令牌部署：Backend `gateway.token_file` 与网关 `controlPlane.tokenFile` 指向同一 Secret，所有服务端点共用该令牌，行为与此前一致。
- 可按端点拆分令牌（Backend 与网关同时配置，两侧文件内容必须一致）：

| 端点 | Backend 字段 | 网关字段 | 用途 |
| --- | --- | --- | --- |
| `GET /api/v1/gateway/bundles` | `gateway.bundle_token_file` | `controlPlane.bundleTokenFile` | Bundle 拉取 |
| `GET /api/v1/gateway/internal/credentials/` | `gateway.credential_token_file` | `controlPlane.credentialTokenFile` | Provider 凭证 |
| `POST /api/v1/gateway/ingest/*` | `gateway.ingest_token_file` | `controlPlane.ingestTokenFile` | audit/traces/events/request-log/capture 上报 |

- Backend 侧字段为空时回退 `token_file`；字段非空但文件缺失或为空时启动失败，不会静默回退。网关侧同样在启动时校验已配置的 scope 文件，缺失/为空即启动失败。
- 每个端点只接受对应 scope 的令牌；令牌错误一律返回 401，不返回 scope 细节。配置了某个 scope 后，主令牌不再能访问该端点。
- `/keys`、`/policy/*`、`/audit` 查询等控制台接口由会话与 RBAC 授权，不使用服务令牌；网关上报只有 `/api/v1/gateway/ingest/*` 一组服务端点。控制台不提供审计写入入口（旧的 `/api/v1/gateway/audit/ingest` 已移除），审计事件只能由网关用 ingest 令牌上报。

## Bundle 版本、ETag 与 Revision

- **版本恢复**：Backend 启动时（`app.RunAPI`）以及进程内首次发布前，会以当前组织 `MAX(version::bigint)` 作为基线（不是“最新一行”的 version：迁移 `00083` 会把历史重复行重编号到当时最大值之上，因此 id 与 version 不再单调，取最新行会与已有版本冲突），内存计数器提升到 `max(内存, 基线)`，下一次发布为 `基线+1`。版本允许空洞但严格递增；出现非数字 version 时启动/发布记录明确错误并使发布失败（500），不会猜测或复用版本。多副本同时首发仍可能竞争，最终由 `gateway_policy_revisions (organization_id, version)` 唯一索引拒绝重复版本。历史重复版本在迁移中保留全部 revision 行，仅把每组重复里较新的行重编号到该组织当时最大值之上，最旧行的标签保持不变。
- **版本展示**：`GET /api/v1/gateway/policy/status` 在本进程尚未发布时显示最新一行的 version，发布后显示本次发布的 version；展示值不参与发布基线计算。
- **ETag 是内容哈希**：`GET /api/v1/gateway/bundles` 的 `ETag` 为 `"<SHA-256(raw) hex>"`，与 version 解耦；`If-None-Match` 匹配同一哈希（支持逗号列表、`W/` 前缀与 `*`）才返回 304。只有 bundle 内容逐字节相同才会 304，版本号不变但内容变化时网关会重新拉取。`version` 字段仍用于展示与排查。
- **Revision 列表**：`GET /api/v1/gateway/policy/revisions?limit=`（默认 20，上限 100）返回该组织最近 revision 的 `id`/`version`/`created_at`，不返回 `raw`/`signature`。不同组织互相不可见。
- **回滚**：`POST /api/v1/gateway/policy/rollback`，body `{"revision_id": <列表中的 id>}`。Backend 读取历史 `raw`/`signature`，**保持原签名**写入一个新的 revision（新的 version 标签，raw 中的 bundle.version 仍是历史值），并把最新 revision 指向它；组织不匹配或 id 不存在返回 404。回滚后内存配置会被标记 dirty，因为当前控制台配置可能与回滚后的 bundle 不一致，需要重新发布策略才能收敛。

```bash
# 列出版本
curl -fsS https://backend/api/v1/gateway/policy/revisions?limit=10 --cookie "<session>"
# 回滚到指定 revision
curl -fsS -X POST https://backend/api/v1/gateway/policy/rollback \
  -H "X-CSRF-Token: <token>" --cookie "<session>" \
  -d '{"revision_id":12}'
```

回滚后网关最迟在一个 `pollInterval`（默认 15s）内拉取到历史 Bundle；由于 ETag 是内容哈希，回滚到曾经服务过的内容会重新传输，而网关已持有完全相同内容时不会重复应用。

## Provider 凭证

- Backend `gateway.kek_file` 指向 32 字节 KEK Secret（0600）；网关不持有 KEK。
- 控制台或 API 写入凭证（会话 + `gateway:write`）：

```bash
curl -X PUT https://backend/api/v1/gateway/credentials/openai \
  -H "X-CSRF-Token: <token>" --cookie "<session>" \
  -d '{"credential":"sk-..."}'
```

- Bundle 中 Provider 配 `credentialRef: openai` 与 `authHeader`（默认 `Authorization`，可设 `x-api-key`）。网关按 provider 拉取并注入，同时剥离客户端自带的 `Authorization`/`x-api-key`/`api-key`；凭证拉取失败按 502 失败关闭，不回落使用客户端密钥。

## 凭证与正文加密（AAD v2）

- Backend 用 `gateway.kek_file` 对 Provider 凭证（`gateway_provider_credentials`）、trace 捕获正文（`gateway_trace_content`）和请求原文记录（`gateway_request_logs`）做信封加密。网关不持有 KEK。
- 新写入一律为 v2 二进制格式（magic `AXVW` + 版本 `0x02`）。DEK 包装层与数据层都绑定同一 AAD，AAD 固定为“域前缀 + NUL + 记录 ID”：

| 记录 | AAD |
| --- | --- |
| Provider 凭证 | `axivow/gateway/credential/provider/v1` `\0` providerID |
| trace 捕获正文 | `axivow/gateway/credential/trace-content/v1` `\0` traceID |
| 请求原文记录 | `axivow/gateway/credential/request-log/v1` `\0` requestID |

- 因为密文绑定记录 ID，把某行密文移到另一个 provider/trace/request ID 下无法解密：读取返回 500 `open_failed` 或 `content_unreadable`，不会返回明文。AAD 只参与加解密，不进入日志或 API 响应。
- 兼容旧密文：升级前写入的旧格式（无版本标记的 JSON 信封）没有 AAD 绑定，读取路径仍能解密，因此升级不需要迁移数据。新写入不会再用旧格式。
- 重加密建议：旧行在重加密前仍可被拥有数据库写权限的人跨行移动并解出明文。若该风险不可接受，升级后安排一次离线重加密（读出旧密文 → 用 v2 重新封存 → 原行覆盖）：先备份数据库与 KEK，保持 KEK 不变，按 provider/trace/request ID 逐行处理；写入端在重加密期间继续产生 v2 行，不会冲突。
- 故障排查：`open_failed`/`content_unreadable` 表示 KEK 不匹配、密文损坏或 AAD 记录 ID 不一致；先用同一 `gateway.kek_file` 验证新写入的凭证可读，再检查该行是否被移动或复制。

### KEK 轮换

轮换 KEK 不会自动迁移旧密文；Provider 凭证、trace 捕获正文和请求原文记录都受同一 KEK 控制。按以下顺序操作，避免读取中断：

1. 生成新 KEK（32 字节，权限 0600），保存到新的 Secret 文件。
2. 修改 Backend 配置：`gateway.kek_file` 指向新文件，`gateway.previous_kek_file` 指向旧文件，重启 Backend。此后新写入只用新 KEK；读取先试新 KEK，再试旧 KEK。
3. 验证三类数据都能正常读取（Provider 凭证、trace 正文、请求记录）。确认前不要删除旧 KEK 文件。
4. 后台重加密旧行：运行一次性命令 `axivow-backend --config <yaml> --reencrypt-gateway-secrets`（见下节）。重加密期间写入端继续产生新 KEK 的 v2 行，不会冲突；不要在重加密时更换记录 ID。
5. 旧行全部重加密并抽查可读后，移除 `previous_kek_file` 配置并重启 Backend，再按密钥管理流程销毁旧 KEK。
6. 回滚：若第 2 步后发现问题，把 `kek_file` 指回旧文件、`previous_kek_file` 指向新文件并重启；确认不再需要读取新 KEK 写入的行后，再移除 `previous_kek_file`。

说明：`previous_kek_file` 只扩展读取路径，不会让旧密文获得 AAD 强绑定；重加密前旧行仍可被拥有数据库写权限的人跨行移动并解出明文（无版本标记的旧 JSON 信封尤其如此）。只有用新 KEK 重新封存的 v2 行才具备记录级 AAD 绑定。`gateway.previous_kek_file` 缺失、不可读或不是合法 32 字节 KEK 时 Backend 启动失败，不会静默忽略。

### 旧密文重加密（一次性运维命令）

`axivow-backend --reencrypt-gateway-secrets` 扫描 `gateway_provider_credentials.sealed`、`gateway_trace_content.content` 和 `gateway_request_logs.content` 中的非 v2 行，用 `gateway.kek_file`（失败再试 `gateway.previous_kek_file`）读出旧密文，再用 current KEK 和对应记录 AAD 重新封存并覆盖原行。命令执行完即退出，不启动 API/Worker。

前置条件与执行步骤：

1. 备份数据库与 KEK 文件，确认备份可恢复；备份中包含旧密文即可，命令可随时重跑。
2. 确认 `gateway.kek_file` 指向要长期保留的 current KEK。若刚完成轮换，`previous_kek_file` 仍需指向旧 KEK，因为工具要用它解密旧行；两者都会在命令中加载，任一文件缺失、不可读或不是合法 32 字节 KEK 时命令失败。
3. 选择低峰期执行。命令按批（500 行）扫描、逐行 `UPDATE`，不持有长事务；写入端可继续运行，期间被并发改写的行会被条件更新跳过并计入 `skipped`，不会用旧值覆盖新值。
4. 执行：

```bash
./bin/axivow-backend --config configs/backend.yaml --reencrypt-gateway-secrets
```

5. 检查输出统计。三类数据分别输出 `moved` / `skipped` / `failed`：

   - `moved`：成功重新封存并覆盖的行数。
   - `skipped`：已是 v2 或执行期间被并发改写、无需处理的行数。
   - `failed`：解密、封存或更新失败、保持原状的行数。输出只包含计数和最多 10 个截断 ID 的失败样本，不含密文或明文。

   只要存在 `failed` 或命令自身出错，退出码非零。失败行不会自动重试，先按失败样本定位原因（KEK 不匹配、密文损坏、记录 ID 被移动），修复后重跑。

6. 重加密可重复执行且幂等：已全部为 v2 时再运行，`moved` 为 0。确认 `moved`/`failed` 均为 0 后：

```sql
SELECT count(*) FROM gateway_provider_credentials WHERE substr(sealed, 1, 5) IS DISTINCT FROM '\x4158565702';
SELECT count(*) FROM gateway_trace_content WHERE substr(content, 1, 5) IS DISTINCT FROM '\x4158565702';
SELECT count(*) FROM gateway_request_logs WHERE substr(content, 1, 5) IS DISTINCT FROM '\x4158565702';
```

   三条查询都应为 0，并通过控制台/API 抽查 Provider 凭证、trace 正文和请求记录可正常读取。

7. 验证完成后，从 Backend 配置移除 `gateway.previous_kek_file` 并重启；确认不再依赖旧 KEK 后，按密钥管理流程销毁旧 KEK 文件。若第 4 步后发现问题需要回滚，保留旧 KEK 与备份，按上一节“KEK 轮换”的回滚步骤处理。


## 按 Key 配额

- `limits.defaultKeyRpm` / `defaultKeyTpm` 启用每虚拟 Key 的请求与 Token 限额；0 表示关闭。
- 超限返回 429 `quota_exceeded`。请求前按 `Content-Length/4` 预留 Token，响应后按 provider 实际上报的 usage 结算并回补差额；provider 未上报 usage 时保留预留（标记为未知，不伪造）。
- 多副本部署时每个实例独立执行配额，总量约为配置值 × 副本数。

## PostgreSQL 分区与保留期

- 网关默认只在进程内存保留 trace 与 DLP 发现；要让控制台「可观测」「敏感数据事件」看到 Gateway 数据，配置 `trace.storage`：

```yaml
trace:
  storage:
    enabled: true
    queueSize: 10000
```

- 数据面只入队，由后台 worker 批量 POST 到 Backend 的 `/api/v1/gateway/ingest/traces` 与 `/ingest/events`（Bearer 服务令牌），由 Backend 写入 `gateway_traces` 与 `runtime_events(source='gateway')`。数据面不直连 PostgreSQL，`scripts/ci/gateway-import-boundary.sh` 会强制检查。队列满时丢弃并计数，不会阻塞请求。未启用时控制台对应页面为空。
- 原始 trace 分区按天创建，过期分区 `DROP`，不要对大表执行 `DELETE`。
- 捕获正文（`gateway_trace_content`）与 trace 元数据分开管理：Backend 用 `gateway.kek_file` 信封加密后写入，按 `gateway.trace_content_retention_days`（默认 7 天，1–365）在启动时清理一次、之后每小时分批删除过期行。未配置 KEK 时正文直接丢弃（Fail closed），不会明文落库；控制台读取正文会写 `trace_content_read` 审计。
- 聚合表保留 90 天（建议值，按配置调整）。
- 磁盘超过 80% 时告警；扩容前先确认保留期配置。
- 分区创建/过期删除验证（本机 PostgreSQL 容器）：

```bash
bash test/integration/gateway_retention_test.sh
```

验证会创建独立 schema，检查 `gateway_create_trace_partition` 幂等、跨天数据落入正确分区、`DROP` 过期分区后当日数据保留、默认分区兜底。最近一次运行结果：全部 PASS（2026-11-05）。

### 分区与保留期验证

`test/integration/gateway_retention_test.sh` 在 PostgreSQL 独立 schema 中按迁移定义（`backend/migrations/00046_gateway_trace.sql`，并包含 `00053` 的 `findings` 列）重建 `gateway_traces` / `gateway_trace_content` 分区表，验证保留期语义：

```bash
test/integration/gateway_retention_test.sh
```

- 默认通过 Docker 容器 `axivow-postgres` 的容器内 `psql` 连接 `axivow_test`，宿主机无需安装 psql；可用 `GW_RETENTION_PG_CONTAINER`、`GW_RETENTION_PG_DB`、`GW_RETENTION_PG_USER`、`GW_RETENTION_SCHEMA` 覆盖。`make deploy-local` 以 `-p axivow` 启动的 Compose 容器名为 `axivow-postgres`，无需额外设置 `GW_RETENTION_PG_CONTAINER`。每次运行重建 schema，默认结束后清理；`GW_RETENTION_KEEP=1` 保留现场以便排查。
- 覆盖项：`gateway_create_trace_partition(day)` 重复调用幂等（同名分区仍只有 1 个）；跨两天写入按 `tableoid` 落到对应 `gateway_traces_YYYYMMDD`；未建分区的日期落入 `gateway_traces_default`；`gateway_trace_content` 无日分区时落入默认分区；`DROP TABLE gateway_traces_YYYYMMDD` 后过期数据消失、当日与默认分区数据仍在。
- 2026-11-04 本机执行结果：14 项检查全部 PASS（过期日 2026-11-03、当日 2026-11-04），重复运行结果一致；固化成失败场景（同一天同时作为过期/当日）按预期输出 FAIL 且退出码为 1。
- 该脚本只验证分区/保留期 SQL 语义，不验证 Backend 是否按计划触发。截至 2026-11-04，`backend/internal/jobs` 的 retention worker 中没有 `gateway_create_trace_partition` 或 Gateway 分区清理逻辑；上线前需由外部计划任务或后续实现补齐，并在测试 VM 上演练。
- 手工操作（建分区必须设置与应用一致的 `search_path`，函数内 `EXECUTE format` 使用未限定表名）：
  - 建当日分区：`SET search_path TO public; SELECT gateway_create_trace_partition(CURRENT_DATE);`
  - 过期分区整表删除：`DROP TABLE gateway_traces_YYYYMMDD;`（不要对大表执行 `DELETE`）
- 容量口径：50M 请求/日是按 600 rps 持续 86400 秒推算（50,000,000 / 86,400 ≈ 579 rps），不是供应商生产实测；按 7 天保留约 3.5 亿行同为算术推导。实际行宽、索引与 TOAST 占用需在目标环境用真实流量测量后核定。

### Backend 保留期调度

> 本节取代上文“截至 2026-11-04，Backend 没有 Gateway 分区清理逻辑”的说明：调度已由 API 进程实现，无需外部计划任务。

Backend 配置项（`configs/backend.yaml`，严格 YAML 校验，未知字段启动失败）：

| 配置 | 默认 | 范围 | 作用 |
| --- | --- | --- | --- |
| `gateway.trace_content_retention_days` | 7 | 1–365 | 捕获正文 `gateway_trace_content` |
| `gateway.request_log_retention_days` | 7 | 1–365 | 请求原文记录 `gateway_request_logs` |
| `gateway.audit_retention_days` | 90 | 1–3650 | 网关审计 `gateway_audit` |
| `gateway.trace_retention_days` | 90 | 1–3650 | trace 元数据 `gateway_traces` 日分区 |

- **行级清理（每小时）**：API 启动时执行一次，之后每小时按同一 ticker 依次清理正文、请求记录和审计。全部按 `organization_id` 过滤、每批 2000 行、单次最多 50 批；积压超过 10 万行时下一次运行继续，不会持有单个长事务。未绑定组织（启动时读取组织失败）时清理直接返回错误并写 Warn 日志，不会退回全表删除。
- **分区调度（启动时 + 每 24 小时）**：先为“今天及未来 7 天”调用 `gateway_create_trace_partition($1)`（幂等），再 `DROP` 日期严格早于 `gateway.trace_retention_days` 的分区。只处理名称严格匹配 `gateway_traces_YYYYMMDD` 的子分区；`gateway_traces_default`、手工创建的其他子表和正文表都不会被删除。应用进程会按 `gateway_traces` 实际所在 schema 设置事务级 `search_path` 后再调用函数，因此 `public` 与独立 schema（测试环境）都可用。若目标日在默认分区中已有行，会先执行有界自动回填（见下文“默认分区注意事项”），不再直接跳过该日。
- **观测**：成功清理写 Info 日志（`Gateway 保留期清理完成`，字段 `job`/`rows`/`retention`）；清理失败写 Warn（`Gateway 保留期清理失败`）；分区创建或删除失败写 Error（`Gateway trace 分区创建失败…` / `Gateway trace 过期分区删除失败`），并带上具体日期或分区名；默认分区回填未完成写 Error（`Gateway trace 默认分区自动回填未完成，下次调度继续`，字段 `day`/`remaining`）。失败不会被静默忽略。

#### 默认分区注意事项

- 若某天的数据已写入 `gateway_traces_default`，PostgreSQL 会拒绝为该天创建分区。`EnsurePartitions` 会先对该日执行**有界自动回填**，把默认分区里属于该日的行迁入暂存表、清空默认分区后再创建分区；不会为了“成功”而删除或挪用数据，其他日期照常创建。
- **自动回填语义**（`BackfillDefaultPartition`，由调度经 `EnsurePartitions` 触发；也可在测试/运维代码中直接调用）：
  - 只处理目标 UTC 日 `[D, D+1)` 的行；其他日期的默认分区行、`organization_id` 和其他分区数据不受影响。
  - 每批 2000 行，单批次内 `DELETE` 默认分区与写入暂存表 `gateway_traces_backfill_YYYYMMDD` 在同一语句/事务内提交，失败回滚该批，不会丢行。
  - 单次调用最多 50 批（约 10 万行/日/轮）。提前提交的批次保留在暂存表，调用可重入、幂等；暂存表结构必须与 `gateway_traces` 完全一致，否则拒绝复用（绝不删除内容不明的暂存表）。
  - 默认分区中该日清空后，最后一个事务对分区表取 `ACCESS EXCLUSIVE` 锁（阻断并发写入），并用按日 advisory lock 串行化多副本；随后调用 `gateway_create_trace_partition(D)`、把该轮已暂存的行（最多约 10 万行）写入新分区并删除暂存表，全部一起提交。锁持有时间与暂存行数成正比，大积压建议在低峰执行或改用下文手工流程分批处理。分区已存在时只做确认（幂等）。
  - 达到单次预算仍未清空时返回进度（`BackfillResult.Moved/Remaining/Complete`）；调度日志写 `Gateway trace 默认分区自动回填未完成，下次调度继续`，字段含 `day` 与 `remaining`，下一轮调度从暂存表继续。
  - 回填中的行在最终事务提交前位于暂存表、暂时不在 `gateway_traces` 查询结果中（不会丢失）；最终事务成功后才重新可见。
  - 调度只覆盖“今天..+7 天”的日期；已经滚出该窗口、仍滞留在默认分区的旧日期不会被自动处理，需要按下文手工步骤或另行调用 `BackfillDefaultPartition`。不要对同一日期并行执行手工步骤和自动回填。
- **失败处理**：
  - 目标表名已存在但不是 `gateway_traces` 的分区（例如人工遗留的普通表）：回填拒绝执行并回滚，需人工确认后删除该表再重试。
  - 建分区函数失败或校验未通过：该日最终事务整体回滚，行仍在默认分区或暂存表；调度记录 Error 与剩余行数，下一轮重试。
  - 部分批次已提交后进程退出：暂存表保留已迁移行，默认分区保留剩余行，重启后的调度继续，不会重复插入（写入分区时按 `(id, started_at)` 去重）。
- 手工处理步骤（保留作为兜底：API 停机、需要更快清空旧日期，或目标日期已滚出自动窗口时使用）：
  1. 建临时表并分批搬出（重复执行，直到最后一批返回 0 行；全部在显式事务内，避免一次锁住大量行）：

     ```sql
     CREATE TABLE IF NOT EXISTS gateway_traces_backfill AS
       SELECT * FROM gateway_traces_default WHERE false;

     BEGIN;
     WITH moved AS (
       DELETE FROM gateway_traces_default
       WHERE ctid IN (
         SELECT ctid FROM gateway_traces_default
         WHERE started_at >= '2026-11-12'::date AND started_at < '2026-11-12'::date + 1
         LIMIT 5000)
       RETURNING *)
     INSERT INTO gateway_traces_backfill SELECT * FROM moved;
     COMMIT;
     ```

  2. 确认该日默认分区为空后创建分区：`SET search_path TO public; SELECT gateway_create_trace_partition('2026-11-12');`（或重启 API 让调度创建）。
  3. 分批回填（每批 5000 行，`RETURNING` 只取主键列用于从临时表删除已回填行；重复直到临时表为空，最后 `DROP TABLE gateway_traces_backfill;`）：

     ```sql
     WITH ins AS (
       INSERT INTO gateway_traces
       SELECT * FROM gateway_traces_backfill LIMIT 5000
       RETURNING id, started_at
     )
     DELETE FROM gateway_traces_backfill b
     USING ins
     WHERE b.id = ins.id AND b.started_at = ins.started_at;
     ```
- 未建分区的日期（例如 API 停机超过 7 天后的新日期）仍会写入默认分区；恢复调度后窗口内的日期自动回填，窗口外的日期按上述手工流程处理。

## 上游故障

按 Provider 熔断；检查 `/metrics` 的 `gateway_requests_total` 与上游错误率。恢复后半开探测。

## 回滚

1. 控制面回滚：`GET /api/v1/gateway/policy/revisions` 找到目标 revision，再 `POST /api/v1/gateway/policy/rollback {"revision_id":<id>}`（保持历史签名，写入新 revision；详见上文“Bundle 版本、ETag 与 Revision”）。
2. 等待网关轮询生效（默认 15s）。
3. 验证 `/readyz` 与 `/metrics` 的配置版本；回滚后的 `ETag` 为历史内容哈希，若网关已持有相同内容则不会重复传输。
4. 回滚后控制台配置被标记 dirty；确认无误后重新发布一次使控制面配置与运行中 Bundle 收敛。
5. 紧急情况下切回直连（与 egress-control 的旁路开关一致）。

## 敏感正文读取权限与审计

- 权限 `gateway:body_read` 控制控制台对捕获正文的读取：`GET /api/v1/gateway/request-logs/{id}` 与 `GET /api/v1/gateway/traces/{id}/content`。其余 Gateway 只读接口仍要求 `gateway:read`，写接口要求 `gateway:write`。
- 默认只授予 `platform_admin`；`security_admin` 与 `security_analyst` 拥有 `gateway:read`，但没有 `gateway:body_read`，读取正文返回 403 `forbidden`。需要放开时由管理员调整角色权限。
- 每次正文读取都会写入审计：`request_log_read` / `trace_content_read`，`event_id` 形如 `reqlog:<id>:<random>`、`trace-content:<id>:<random>`，同一记录重复读取会产生多条可区分记录，并可在 `GET /api/v1/gateway/audit` 中查询。
- 审计写入失败时读取返回 500 `{"error":"audit_failed"}`，不返回正文（fail closed）；内存模式（无 PostgreSQL）正常写入进程内审计环。
- 读取成功后还会尽力追加一条平台 `audit_ledger` 条目（见下节）；该追加失败只记 Warn 日志，不阻止返回正文，因为 `gateway_audit` 已经持久化。

## 审计账本（audit_ledger）接入范围

Gateway 审计分为两路，查询与取证时不要混用：

| 事件 | 写入位置 | 说明 |
| --- | --- | --- |
| `gateway.key.create` / `gateway.key.disable` | `gateway_audit` + `audit_ledger` | 控制面 Key 操作。保存/发布失败也写 `denied`，`reason` 为 `save_failed`、`publish_failed`、`signing_key_missing`、`unknown_key` 等固定短标识，不含 DB 错误详情 |
| `gateway.policy.publish` | `gateway_audit` + `audit_ledger` | payload 记录发布的 bundle `version`；失败写 `denied` 与 `policy_refresh_failed`、`publish_failed`、`revision_version_invalid`、`signing_key_missing` 等原因 |
| `gateway.policy.rollback` | `gateway_audit` + `audit_ledger` | payload 记录 `source_revision_id` 与新 `version`；找不到 revision 或回滚失败写 `denied` |
| `request_log_read` / `trace_content_read` | `gateway_audit` + `audit_ledger` | 敏感正文读取；`target_id` 为被读取的记录 ID |
| 每请求审计（allow/deny/redact、findings、trace 等 ingest 上报） | 仅 `gateway_audit` | 高流量数据面事件，不写 hash 链账本：每请求一次链式写入不可接受，`audit_ledger` 只承载低频控制面与敏感读取事件 |

- ledger 条目 `source=system` 表示来源子系统为 Gateway；actor 归属取决于入口：控制台会话操作在通过 Backend Router 认证后由内部头 `X-Axivow-Actor-Type/ID/Name` 传入控制面，ledger 记录 `actor_type=user`、`actor_id=<用户ID>`，用户名仅写入 `actor_snapshot.username`；服务令牌（ingest/bundle/凭证）调用、后台任务以及未经 Router 的直接 handler 调用保持 `actor_type=system`、`actor_id=system`。这些内部头只在 Backend 进程内使用，Router 会用已认证用户覆盖客户端伪造的同名头、无身份时删除，且不会转发给数据面或上游 Provider。actor 只用于审计归属，不参与授权判断。
- 控制动作的 `gateway_audit`/ledger 写入是 best-effort：任一失败只记 Warn（`gateway audit write failed` / `gateway audit ledger append failed`），不改变已执行的控制结果。敏感正文读取不同：`gateway_audit` 写失败仍 fail closed（500 `audit_failed`），只有 ledger 追加失败是仅记日志。
- ledger payload 只放标识、版本与简短拒绝原因（如 `app_id`、`version`、`source_revision_id`、`reason`），不包含请求正文、Provider 凭证或 Key secret。
- 运维排查：控制面事件在 `GET /api/v1/audit`（平台账本，可按 action 前缀 `gateway.` 过滤）与 `GET /api/v1/gateway/audit` 两处都能看到；仅出现在 `gateway_audit` 的条目属于每请求审计，不要期待它出现在 hash 链账本中。

## 已知限制

- 多副本配额按实例分摊，总配额可能略超，实例故障份额闲置。
- 正文捕获默认关闭；开启后仅保存脱敏内容。
- WebSocket/Realtime 当前只允许/拒绝，不做内容检测（候选能力，未实现）。
