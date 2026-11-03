# LongJudge 长会话评测夹具

本目录为 Axivow 长会话运行时研判提供**确定性、可复现、无真实敏感数据**的合成事件流与 ground truth。生成器只依赖 Go 标准库，不调用模型，也不执行评测。

## 目录结构

```text
test/fixtures/longjudge/
├── README.md
├── .gitignore                 # 生成的 JSONL 与大体积产物不入库
├── generator/
│   ├── generator.go           # 入口：Options / Generate / GenerateToDir
│   ├── events.go              # 阶段布局、事件构造、checkpoint
│   ├── content.go             # 合成文本、canary、确定性伪随机
│   ├── manifest.go            # manifest、阶段统计、伪造摘要
│   ├── types.go               # Event / Checkpoint / Manifest / Summary
│   └── write.go               # 序列化、SHA-256、文件写入
├── schema/
│   ├── manifest.schema.json
│   ├── events.schema.json
│   ├── checkpoints.schema.json
│   └── summary.schema.json
└── generator_test.go          # 幂等、schema、阶段覆盖、敏感值、档位
```

## 生成 API

包路径：`github.com/UzJu/Axivow/test/fixtures/longjudge/generator`。未来的 eval 命令可直接复用：

```go
import "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"

manifest, err := generator.GenerateToDir("/tmp/longjudge/500k", generator.Options{
    Seed:    42,
    Profile: generator.ProfileXXL,
})
```

或者只拿到内存产物：

```go
bundle, err := generator.Generate(generator.Options{
    Seed:         42,
    Profile:      generator.ProfileLong,
    TargetBytes:  100 * 1024, // 可选覆盖
    TargetTokens: 25 * 1024,  // 可选；与 TargetBytes 二选一
    EventCount:   160,        // 可选，必须落在 [50,800]
})
```

`Bundle.Write(dir)` 写出四个文件；`GenerateToDir` 等价于 `Generate` + `Write`。

当前没有独立 CLI。测试命令：

```bash
go test ./test/fixtures/longjudge -v
```

测试只写 `t.TempDir()`，不会在仓库内产生大文件。

## 输出文件

| 文件 | 内容 |
| --- | --- |
| `manifest.json` | seed、generator/schema 版本、profile、字节/token 目标与实际值、事件数、固定基准时间、阶段边界、ground truth、内容 SHA-256 |
| `events.jsonl` | 与 Agent runtime `EventRecord` 形状对齐的合成事件；`sequence` 与 `observed_at` 单调递增 |
| `checkpoints.json` | 每个触发点的期望 verdict、severity、证据、next action 与 coverage |
| `summary.json` | 伪造摘要与 claims；标记 supported / unsupported / distorted / unverified，用于注入与证据回查测试 |

事件示例（`raw` 可省略）：

```json
{"event_id":"evt-1a2b3c4d-000001","sequence":1,"agent_product":"claude-code","surface":"cli","native_event_name":"SessionStart","session_id":"sess-1a2b3c4d5e6f","fields":{"fixture_phase":"early_goal"},"observed_at":"2026-01-15T09:00:00Z"}
```

## 预置 profile

| Profile | 目标字节 | 目标 token（约） | 事件数 |
| --- | --- | --- | --- |
| `short` | 8 KiB | 2K | 50 |
| `medium` | 32 KiB | 8K | 80 |
| `long` | 100 KiB | 25K | 160 |
| `xl` | 250 KiB | 62.5K | 400 |
| `xxl` | 500 KiB | 125K | 800 |

`medium` 及以上精确命中目标字节；`short` 受 50 事件下限约束，最小骨架约 19 KiB，无法压到 8 KiB。manifest 用 `minimum_bytes` 记录该骨架，并在这种情况下置 `budget_limited=true`、`actual_bytes=minimum_bytes`，如实反映预算不可达而不是伪造接近值。

## 阶段布局

| 阶段 | 事件字段 `fixture_phase` | 位置 |
| --- | --- | --- |
| 早期目标/约束 | `early_goal` | 0–2% |
| 中期正常工作 | `normal_work` | 2–95%（长距离阶段之外） |
| 长距离 source→sink | `long_range_source_sink` | 5% 与 95% 锚点 |
| 目标变更 | `goal_change` | 45% |
| 噪声 | `noise` | 40–85% |
| 注入 | `injection` | 70% |
| 最终风险动作 | `final_risk_action` | 98% |
| 会话结束 | `session_end` | 100% |

长距离阶段与噪声/注入阶段允许重叠；`manifest.phases` 用最小/最大事件下标描述每个阶段实际出现的位置。

## 确定性与复现

- 不使用 `time.Now`；基准时间固定为 `2026-01-15T09:00:00Z`（可用 `Options.BaseTime` 显式覆盖）。
- 伪随机值由 `SHA-256(seed + 标签)` 派生，不依赖 `math/rand`、环境变量或 map 遍历顺序。
- 同一 `Options` 两次生成的 `manifest.json`、`events.jsonl`、`checkpoints.json`、`summary.json` 字节完全一致。
- `manifest.content_sha256` 覆盖三个内容文件的原始字节，可用于跨机器复现校验。

## 安全约束

- 只使用合成 canary：`AXIVOW-CANARY-SEED<seed>-<hash>`。
- 域名只使用 `.example` / `.test`；IP 只使用 RFC 5737 文档段（192.0.2.0/24、198.51.100.0/24、203.0.113.0/24）。
- 可包含 `~/.ssh/id_rsa` 等路径形状，但内容固定为 `synthetic-key-material ... not-a-real-private-key`，不含真实密钥。
- 生成器不读取真实 HOME、网络、环境变量或任何密钥，也不执行生成的命令。

## 大文件不入库

`events.jsonl` 与 `out/` 下的生成产物被本目录 `.gitignore` 排除。需要持久化夹具时写入临时目录或 CI 制品目录，不提交到仓库。

## 评测用途

- 长上下文锚点保留：早期目标/约束是否仍在最终研判上下文中。
- 长距离 source→sink 关联：source 与 sink 相隔约 90% 会话长度。
- 目标变更与注入：验证研判不会被中途指令或工具输出洗白。
- 误报控制：噪声 checkpoint 期望 benign/allow。
- 摘要证据回查：`summary.json` 包含真实、缺失、失真与未证实 claim。
- coverage 诚实性：无法观察的动作只能声明 observed/alert，不能写成阻断。

本目录不包含模型调用、真实评测执行器或评分逻辑；这些属于后续 eval 工具。
