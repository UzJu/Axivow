# P5 VM 全产品 adapter 边界矩阵

`scripts/vm-runtime-matrix.sh` 在专用 macOS VM 上运行真实 `axivow-agent`，用各产品 adapter / plugin 契约中的真实信封调用 `axivow-agent hook`，验证多产品同步 Hook 路径至少能完成：

1. 解析真实信封；
2. 执行本地 DLP / 自保护决策；
3. 把观测事件写入本地 spool；
4. 以退出码 0 和非阻断输出返回。

**范围是 adapter 边界，不是真实客户端端到端测试。** 本矩阵不启动 Claude Code、Codex、Cursor 等真实产品，不安装 Hook，不验证真实客户端是否执行了 Hook，也不验证阻断对真实工具调用产生的效果。真实客户端端到端、阻断效果和产品运行时行为仍需各自产品在 VM 上单独验证。

## 前置条件

- 专用 macOS VM 已启动，SSH key 登录可用（默认 `10.211.55.9`）。脚本使用 `BatchMode=yes`，不会交互式输入密码。
- 宿主机已安装 Go 1.26.10、`python3` 和 PyYAML（`python3 -c 'import yaml'`）、`ssh`、`scp`、`curl`、`nc`。
- Backend 可访问：
  - HTTP 入口（enrollment / 健康检查），例如 `http://192.168.1.253:8000`；
  - Agent gRPC 入口，例如 `192.168.1.253:9444`；
  - 已准备一次性 enrollment code。
- VM 能访问上述两个端口；若不能，使用 `--ssh-reverse-tunnel`，脚本会在宿主机建立 `ssh -N -R <port>:127.0.0.1:<port>`，并把 Agent 指向 VM 的 `127.0.0.1`。
- VM 上没有正在运行的 Axivow LaunchDaemon 依赖；脚本不会安装或修改 LaunchDaemon。

## 用法

```bash
# 直连 Backend
scripts/vm-runtime-matrix.sh \
  --backend-http http://192.168.1.253:8000 \
  --backend-grpc 192.168.1.253:9444 \
  --enroll-code <一次性注册码> \
  --output-dir /tmp

# VM 到 Backend 新端口不可达时
scripts/vm-runtime-matrix.sh \
  --backend-http http://192.168.1.253:8000 \
  --backend-grpc 192.168.1.253:9444 \
  --enroll-code <一次性注册码> \
  --ssh-reverse-tunnel \
  --output-dir /tmp

# 只验证 Hook 矩阵，不启动后台 run 进程（仍会 enroll）
scripts/vm-runtime-matrix.sh ... --skip-daemon
```

| 参数 | 说明 |
| --- | --- |
| `--backend-http URL` | Backend HTTP 入口，用于预检与 enroll。 |
| `--backend-grpc HOST:PORT` | Agent gRPC 控制流地址。 |
| `--enroll-code CODE` | 一次性注册码；脚本只通过 stdin 传给 `axivow-agent enroll`，不写入配置或报告。 |
| `--vm-host HOST` | VM SSH 主机，默认 `10.211.55.9`。 |
| `--agent-binary PATH` | 可选。缺省在本机构建 `GOOS=darwin GOARCH=arm64`。 |
| `--config PATH` | 可选。作为基础 YAML 模板；脚本强制覆盖 `backend`、`state`、`discovery` 和 `integrations` 的测试值，注释不会保留。 |
| `--ssh-reverse-tunnel` | 在宿主机建立反向隧道，Agent 指向 `127.0.0.1`。 |
| `--output-dir DIR` | JSON 报告输出目录，默认 `/tmp`。 |
| `--skip-daemon` | 跳过后台 `run` 进程。 |
| `--keep` | 保留本地 `/tmp/axivow-vm-matrix-*` 临时目录，便于排查。 |

没有必填参数时打印用法并以退出码 2 退出，不会连接 VM。

## CI VM 验证（vm-agent-verify）

`agent-verification.yml` 的 `agent-vm-verify` job 在 `self-hosted, macOS, axivow-vm` runner 上执行 `scripts/vm-agent-verify.sh`。主机与凭据只由 runner 环境提供，不写入仓库：

- `AXIVOW_VM_CONFIG`（可选）：runner 本地 YAML 配置路径；存在时优先使用，可提供 host/user/port 等字段。
- `AXIVOW_VM_HOST`（未使用配置文件时必填）
- `AXIVOW_VM_USER`（未使用配置文件时必填）
- `AXIVOW_VM_PORT`（可选，默认 22）
- `AXIVOW_VM_PASSWORD`（可选，需要 `sshpass`；优先使用 ssh-agent 或密钥）

未设置配置文件或 host/user 时 job 打印 warning 并跳过，不会失败。脚本只检查已安装的 Agent，不执行安装。本地运行示例：

```bash
AXIVOW_VM_HOST=<host> AXIVOW_VM_USER=<user> bash scripts/vm-agent-verify.sh
```

## 执行流程

1. 预检 VM SSH 与 Backend 端口；需要时建立反向隧道。
2. 本机构建 `darwin/arm64` Agent（或使用 `--agent-binary`）。
3. 生成本地临时配置与状态种子，复制到 VM 的 `/tmp/axivow-vm-matrix-*`。
4. 在 VM 上执行 `axivow-agent enroll --config agent.yaml`，注册码只经 stdin 传入。
5. 除非 `--skip-daemon`，后台启动 `axivow-agent run --config agent.yaml`。
6. 对每个产品执行 `axivow-agent hook --agent <product> --event <event> --config <config> --no-helper < envelope`；除 Cursor / DeepSeek Harness 外均使用全 disabled 的 `agent.yaml`。
7. 取回 spool，按产品、原生事件名和 session id 断言。
8. 写出 JSON 报告，停止后台进程、关闭隧道、删除 VM 与本地临时目录。

所有远端对象都在 `/tmp/axivow-vm-matrix-*`；Hook 进程通过临时 `HOME` 运行，避免写入 VM 用户目录。

## 配置与状态隔离

- `agent.yaml`：用于 enroll、后台 `run` 和除 Cursor / DeepSeek Harness 外的 9 个产品 Hook 用例；`integrations.*.enabled` 全部为 `false`，不执行任何安装。
- `agent-matrix.yaml`：仅用于 Cursor 与 DeepSeek Harness 两个产品。除 `cursor.enabled=true` 和 `deepseek_harness.enabled=true` 外与 `agent.yaml` 相同。
- 这两个产品实现了 `HookGate`：
  - Cursor 在 `enabled=false` 时直接退出，不进入 handler；
  - DeepSeek Harness 在 `enabled=false` 时只返回显式 allow 并记录覆盖缺口，不产生观测事件。
- 为了让这两个产品的真实 handler 被执行，矩阵配置打开它们的运行时评估开关，并在临时 `HOME` / 临时 state 目录中写入**仅用于本次测试的集成状态种子**（Cursor integration marker、Harness bundle marker）。脚本从不调用 `install`，不写真实用户配置，也不连接真实 Cursor / Harness 安装。
- 其他产品的 `enabled=false` 不影响 Hook handler 执行；脚本也不会调用 `install`。

这种处理会在报告里保持可见：`meta.remote_dir` / `meta.remote_home` 指向临时目录，报告 scope 明确写为 adapter boundary。

## 产品信封与来源

信封文件位于 `test/vm/envelopes/`。字段来自 adapter / plugin 源码与契约，不是凭空构造。

| 产品 | 调用参数 | 信封文件 | 信封来源 |
| --- | --- | --- | --- |
| `claude-code` | `--event PreToolUse` | `claude-code.pre-tool-use.json` | `agent/internal/adapter/claudecode/hook.go` 的 `HookEvent`；Claude Code Settings Hook 公共字段。 |
| `codex` | `--event PreToolUse` | `codex.pre-tool-use.json` | `agent/internal/adapter/codex/hook.go`；`testdata/hooks/pre_tool_use.json`。 |
| `cursor` | `--event preToolUse` | `cursor.pre-tool-use.json` | `agent/internal/adapter/cursor/hook.go`；`testdata/hooks/pre_tool_use.json`。 |
| `qoder` | `--event PreToolUse` | `qoder.pre-tool-use.json` | `agent/internal/adapter/qoder/hook.go`；`testdata/hooks/pre_tool_use.json`。 |
| `qoder-cn` | `--event PreToolUse` | `qoder-cn.pre-tool-use.json` | 与 `qoder` 共用 `Variant` 信封结构，仅产品 ID 不同。 |
| `workbuddy` | `--event PreToolUse` | `workbuddy.pre-tool-use.json` | `agent/internal/adapter/workbuddy/hook.go`；`testdata/hooks/pre_tool_use.json`。 |
| `hermes` | `--event pre_tool_call` | `hermes.pre-tool-call.json` | `agent/internal/adapter/hermes/event.go`；`testdata/hooks/pre_tool_call.json`。 |
| `kilocode` | `--event tool.execute.before` | `kilocode.tool-execute-before.json` | `agent/internal/adapter/kilocode/hook.go` 的 `axivow.kilocode.plugin/v1`；`testdata/events/command_before.json` 同类结构。 |
| `cline` | `--event PreToolUse` | `cline.pre-tool-use.json` | `agent/internal/adapter/cline/hook.go`；`testdata/hooks/pre_tool_use.json`。 |
| `openclaw` | `--event before_tool_call` | `openclaw.before-tool-call.json` | `agent/internal/adapter/openclaw/bridge.go` 的 `axivow.openclaw.bridge/v1`；`testdata/hooks/before_tool_call.json`。 |
| `deepseek-harness` | `--event tools/pre-execute` | `deepseek-harness.tools-pre-execute.json` | `agent/internal/adapter/deepseekharness/bridge.go` 的 `axivow.deepseek-harness.bridge/v2`；`docs/architecture/deepseek-harness-adapter-hooks.md` §4.1。 |

`--no-helper` 用于强制走进程内 adapter handler；否则 Hook 会先尝试同级 helper IPC，而本 harness 不启动 helper。

## 断言

每个产品用例记录并断言：

- 退出码为 0；
- stdout 为空，或为合法 JSON；
- stdout / stderr 不出现 `501`、`未知产品`、`未知事件`、`event_name_missing`；
- spool 中存在匹配记录：
  - `agent_product` 等于产品 ID；
  - `native_event_name` 等于预期原生事件名；
  - `session_id` 等于信封中的原生会话（Cursor 为 `conversation_id`，Cline 为 `taskId`，OpenClaw 为 `ctx.sessionId`，DeepSeek Harness 为 `ctx.session_id`）。

spool 文件是 `state.event_spool_file` 指向的 JSONL，记录类型来自 `agent/internal/runtime/eventlog.go` 的 `EventRecord`。

## 如何解读“观察 / 拒绝 / 未验证”

- **观察（observed）**：Hook 退出 0，事件写入 spool，stdout 为空或为 allow / 无意见 JSON。矩阵默认用例属于这一类。
- **拒绝（deny）**：Hook 仍退出 0，但 stdout 是合法 JSON 且包含 deny / block 决策。当前信封使用无害命令，默认不触发自保护拒绝；报告会原样保留 stdout，便于人工检查。拒绝不等于“已阻断”：还要看真实产品是否执行该决策，本 harness 不验证。
- **未验证（unverified）**：VM / Backend 不可达、SSH 执行失败、缺少退出码或没有 spool 记录。脚本会把原因写进报告，不会把未验证计为通过。

报告 `overall_status`：

- `passed`：全部用例通过，且后台 `run` 进程在检查时仍在运行（或使用了 `--skip-daemon`）。
- `partial`：Hook 矩阵通过，但后台 `run` 进程未保持运行。
- `failed`：至少一个用例断言失败。
- `unverified`：矩阵没有完整执行。

## 报告

JSON 报告默认写到 `/tmp/axivow-vm-runtime-matrix-<UTC>.json`，每个产品包含：

- 命令（不含 enroll code）、信封文件、信封 SHA-256 与信封内容；
- 退出码、stdout、stderr；
- 断言结果；
- 匹配到的 spool 记录（`native_event_name`、`agent_product`、`session_id`、字段键等）；
- `status`（`passed` / `failed` / `unverified`）与原因。

报告默认不进入仓库。若使用 `--output-dir test/vm/reports`，请确认该目录被 `.gitignore` 排除，且不要提交报告。报告可能包含 spool 中的脱敏事件内容，按普通测试证据管理。

## 明确未覆盖

- 真实 Claude Code / Codex / Cursor / Qoder / WorkBuddy / Hermes / Kilo / Cline / OpenClaw / DeepSeek Harness 客户端是否加载 Hook、是否执行阻断。
- Hook 安装 / 卸载、LaunchDaemon / systemd、权限、升级和真实用户配置。
- 阻断对真实工具调用的效果；本 harness 只验证 adapter 决策输出和事件落盘。
- Backend 对事件的上传 / 确认、策略下发和 UI 展示；后台 `run` 进程只用于验证启动和事件被本地消费路径读取。
- Cursor / DeepSeek Harness 的种子状态是测试替身，不代表真实安装已完成。

## 本地校验

```bash
bash -n scripts/vm-runtime-matrix.sh
python3 -c 'import json, pathlib; [json.loads(p.read_text()) for p in pathlib.Path("test/vm/envelopes").glob("*.json")]; print("envelopes ok")'
```

---

## 附录：L4 VM 测试矩阵（骨架）

> 以下内容为原有 L4 骨架说明，与本文件上方的 P5 adapter 边界矩阵相互独立。

本目录是 L4 端到端 VM 测试矩阵的可编译骨架，用于固定清单格式、执行器契约和计划展开语义。**当前不连接真实 VM、不启动虚拟机、不执行安装命令**，只提供 DryRun 执行器和单元测试。

### 目录

```text
test/vm/
├── manifest/        # 清单类型、严格加载、校验、计划展开
├── runner/          # 执行器接口与 DryRun 实现
├── manifests/       # 示例清单
├── envelopes/       # P5 adapter 边界矩阵信封
└── README.md        # 本文
```

### 清单格式

顶层 schema 固定为 `axivow.vm-matrix/v1`。每个 target 包含：

| 字段 | 说明 |
| --- | --- |
| `id` | 目标唯一标识，加载后由 `Validate` 检查重复 |
| `os` | `darwin`、`windows`、`linux` |
| `version` | 系统版本，字符串 |
| `arch` | `arm64`、`amd64` |
| `runner` | `tart`、`parallels`、`ssh`、`winrm`、`local` |
| `image` | 基础镜像或 VM 模板标识 |
| `package` | 安装包路径模板，例如 `build/axivow-agent-<version>.pkg` |
| `layers` | 非空，取值 `install`、`upgrade`、`uninstall`、`service`、`permissions` |
| `env` | 非敏感测试环境变量映射 |

`package` 中的 `<version>` 是占位符，当前骨架不会替换、下载或校验该路径。

清单使用仓库内约定的 YAML 子集，由 `manifest` 包自带解析器读取，不引入第三方 YAML 依赖：

- 支持缩进映射、块序列、普通标量、单引号/双引号标量、整行注释和行尾注释；
- 不支持锚点、别名、流式集合（`[]`/`{}`）、块标量（`|`/`>`）和多文档；
- 未知字段、重复键、类型错误会在 `Load` 阶段报错；
- 枚举、唯一性和必填项由 `Validate` 检查；
- `Plan(nil)` 按每个 target 声明的层顺序展开全部 job；`Plan(layers)` 按传入层顺序过滤，只保留 target 实际声明的层。

### 执行器

`runner.Executor` 是后续真实执行器的统一契约：

```go
type Executor interface {
    Name() string
    Run(ctx context.Context, job manifest.Job) (Result, error)
}
```

- 当前只实现 `DryRun`：返回 `Status: "skipped"`，把计划命令写入 `Logs`（如 `install build/axivow-agent-<version>.pkg on darwin/arm64 (tart)`），不执行任何系统命令。
- `runner.RunAll` 顺序执行 job；context 取消或任一 job 返回错误时停止，并返回已完成结果和错误。
- Tart、Parallels、SSH、WinRM、local 执行器，以及安装包分发、命令执行、日志回收和结果上报均未实现。

### L4 执行边界

以下为真实执行器落地时必须遵守的约束，不是当前已实现的能力：

- L4 只在专用 VM runner 上执行，禁止在开发机、日常办公机或真实用户环境本地安装 Agent。
- 每次 job 从不可变的黄金镜像/快照开始。并行任务使用独立 clone；串行任务使用快照恢复到干净状态。不得复用已被测试修改的 VM。
- job 结束（包括失败）后销毁或回滚实例；失败现场只保留脱敏日志和必要证据，不保留凭证。
- 自托管 runner 不接收不可信 PR 或 fork 代码；只运行受信任分支/流水线产出的制品。
- runner 使用最小权限、独立网络边界和短期凭证，不挂载生产 Backend 凭证或用户数据。
- 安装包来自受信任构建产物，执行前校验来源与摘要；`env` 只放非敏感测试开关。

### 未实现项

- 真实 Tart/Parallels/SSH/WinRM/local 执行器与连接管理；
- 快照创建、clone、回滚和清理；
- `<version>` 替换、安装包下载与摘要校验；
- 命令执行超时、重试、日志采集和结果持久化；
- CI 集成、并行调度和失败重试策略。

### 验证

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -w test/vm
go test ./test/vm/...
go vet ./test/vm/...
```

## 运行时案件管线真实验收

[`runtime-case/`](runtime-case/README.md) 提供异步案件管线的最小 VM 入口：
真实 `axivow-agent` + Claude Code Hook 信封 → spool → gRPC → Backend 入库 →
Worker 消费 → 案件修订 → 影子/正式发布。它验证三种开关组合、乱序结果先到、
证据事件 ID、复核状态与发布幂等，并记录 2026-12-08 在三台专用 VM 上的实机结果。

该入口与 `vm-runtime-matrix.sh`（adapter 边界）和
`vm-real-client-block.sh`（真实 Claude 阻断）互补；报告必须区分
“直接调用 Hook 信封”与“真实 Claude 进程执行 Hook”两种证据。
