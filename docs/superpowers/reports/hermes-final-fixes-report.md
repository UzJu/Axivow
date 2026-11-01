# Hermes Hook Adapter — 最终整分支复审修复报告

## 状态

COMPLETE

- 提交：`ac4655b fix(agent): align Hermes disable semantics and event validation`
- 基线：`e23cc87 test(agent): tighten Hermes e2e assertions`
- 所有 `go test` / `go vet` / `go build` / `gofmt` 仅在测试虚拟机上执行；开发机未运行、未安装任何依赖，未修改 VM 的真实 `~/.hermes/config.yaml`、`/etc/axivow/agent.yaml` 或 LaunchDaemon。

## 重要修复

### 1. `enabled=false` 不再留下仍在采集的 Hook

`agent/internal/integration/hermes.go`

- `Install` 在 `opts.Hooks.Enabled == false` 且 `opts.SettingsPath` 非空时调用
  `hermes.UninstallHooks(opts.SettingsPath)`，只删除带 `--managed-by axivow` 的条目，
  用户 hook、`hooks.outbound`、注释、顺序与其他内容保持不变；随后仍写集成状态文件。
- 状态文件因此记录 `mode=discovery_only`、`commands_hash=""`、`integrity=missing`，
  能力上报的 `hook:runtime` 为 unsupported（`integrations.hermes.enabled=false`），
  与“已禁用”一致。卸载路径本身保持幂等，配置文件不存在时不会创建。

新增测试 `TestHermesInstallDisabledRemovesManagedHooks`（`agent/internal/integration/integration_test.go`）：
启用安装 → 禁用安装后自有条目消失、用户 `pre_tool_call` 条目/`hooks.outbound`/provider
配置保留、状态文件为 discovery_only/missing、能力 runtime unsupported；重复禁用安装
不改写文件。

### 2. 目录外 `hook_event_name` 显式拒绝

`agent/internal/adapter/hermes/hook.go`

- 解析成功后先校验 `hook_event_name` 是否在受管 11 事件集合内（空名同样不受管）。
- 不受管事件：写一条固定原因的 coverage gap（reason = `事件不在 Hermes 受管目录`，
  `native_payload` 声明为 `not_collected`），不写事件名、不写观测事件、不输出决策，
  返回 nil（exit 0）。不会映射成任何正常事件。

新增测试 `TestHandleHookRejectsUnmanagedEvent`（`hook_test.go`）：未知事件
`pre_api_request` 与空事件名两条用例，断言 exit 0、stdout 为空、仅一条覆盖缺口、
原因正确、事件名与测试密钥不落盘。

契约文档 `docs/architecture/hermes-adapter-hooks.md` §6 增加对应失败语义条目。

### 3. 示例配置不再默认启用 Hermes

`configs/agent.yaml`：`integrations.hermes.enabled: false`，并注明 Backend Hermes
事件目录/会话支持（Task 9）落地前不得默认开启。

## Task 10 验收补充（VM，无 live model）

### 4. `hermes hooks list` consent 状态

新增 `TestE2EHermesCLIHooksListConsentStatus`（`e2e_test.go`）：

- 临时 HOME/HERMES_HOME，安装后不写 allowlist；
- 真实 `hermes hooks list` 输出中 11 个自有条目全部为 `✗ not allowlisted`，
  没有 `✓ allowed`，11 个事件键均出现；
- 安装器没有创建 `shell-hooks-allowlist.json`；
- 能力上报 `hook:consent=untrusted`。

结果：PASS（25.24s）。

### 5. fail-closed 故障注入

新增 `TestE2EHermesCLIFailClosedBlock`（`e2e_test.go`）：

- 以 `fail_closed: true` 安装（安装器只在 `pre_tool_call` 条目写 `fail_closed: true`）；
- 用超过 Axivow 1 MiB stdin 上限的 `--payload-file` 让 Axivow 命令确定性失败：
  hook 进程 exit 2；
- `hermes hooks test pre_tool_call` 输出 `exit=2` 与
  `{"action": "block", ...}`，message 来自 Axivow stderr（“Hook 输入超过 1 MiB 上限”）；
  覆盖缺口只写事件名与 `native_payload` 未收集，不含任何载荷；
- 对照组（Axivow 配置与条目均 `fail_closed=false`）：同样的失败为 exit 1 +
  `parsed: <none`（fail-open）。

结果：PASS（20.67s）。

> 实测修正：仅把 `--config` 指向不存在的文件**不会**触发阻断——hook 进程无法读取
> 配置时按 fail-open 处理（exit 0，无决策），Hermes 不会 block。因此故障注入改为在
> 配置可读的前提下制造真实内部错误（超过 1 MiB 输入），从而覆盖 Axivow 的 exit 2
> 映射与 Hermes 的 blocking 路径。

真实模型驱动的工具阻断/改写仍未验证（需要 live provider，且 Backend Task 9 未实现）。

## 低成本修复

6. `ManagedCommand` 删除无意义的 `failClosed` 参数（`hooksfile.go`），更新全部调用方
   （`hooksfile_test.go`、`capabilities_test.go`、`e2e_test.go`），并说明 fail_closed
   只写入条目字段、不进入命令行。
7. `runtime/catalog_test.go` redactable 负例补齐 `on_session_finalize`、
   `on_session_reset`、`subagent_stop`、`pre_verify`。
8. `hooksfile_test.go` `TestBackupMode0600` 增加 `runtime.GOOS == "windows"` skip。
9. `app/capabilities.go` 先类型断言 `CapabilitiesWithSettings`，仅在其缺失时回退
   `Capabilities(home)`，避免双重探测。
10. `adapter/hermes/capabilities.go` 配置不可读时 `hook:runtime` 改为 `unknown`
    （保留现有 reason）；`capabilities_test.go` 同步断言。
11. `app/commands_test.go` 把真实开发路径 `/Users/kye/.local/bin/hermes` 换成合成路径
    `/opt/axivow-test/bin/hermes`。
12. `docs/architecture/agent-distribution-and-hooks.md:196` 更新过时描述：Hermes 只读
    资产发现已由 `agent/internal/discovery/hermes` 实现。

## 验证（VM）

```bash
gofmt -l ./agent/                                  # 无输出
go test ./agent/internal/integration/ ./agent/internal/adapter/hermes/ \
  -run "TestHermesInstallDisabled|TestHandleHook|TestCapabilities|TestBackupMode|TestInstall|TestUninstall|TestVerify" -count=1
# ok  integration 0.591s；hermes 2.862s
go test ./agent/internal/adapter/hermes/ -run TestE2E -count=1 -v
# PASS：7 个顶层用例全部通过（含 6 个子用例），66.619s
#   TestE2EHermesCLIHooksTest            20.36s PASS
#   TestE2EHermesCLIHooksListConsentStatus 25.24s PASS
#   TestE2EHermesCLIFailClosedBlock      20.67s PASS
go test ./agent/... -count=1
# 全部 ok（hermes 包 75.198s）
.superpowers/sdd/2026-10-31-hermes-hook-adapter-implementation-plan/vm.sh verify
# 同步 + go test ./agent/... && go vet ./agent/... && go build ./agent/cmd/axivow-agent
# 退出码 0；hermes 包 67.320s，无 vet/build 错误
```

## 未处理（按指示 deferred）

文件拆分、端点 Kill Switch e2e、capability 默认 HooksEnabled、integrity 篡改模型、
helper 重复缺口、环境继承、全仓测试、MCP 非映射 brokenAsset。

## 关注点

- 禁用安装会调用 `UninstallHooks`，其 `installfile.Update` 会在配置目录不存在时创建
  目录并短暂创建锁文件；不会创建或改写 `config.yaml`（已有测试断言）。
- 禁用安装时若 `config.yaml` 损坏，`UninstallHooks` 返回 `ErrHooksConflict`，安装
  错误会上报而不是静默继续；此时能力上报保持 integrity/runtime unknown，不会声称
  已禁用或已生效。
- `hermes hooks list` / `hooks test` 首次在新 HERMES_HOME 下会触发 Hermes 自身依赖
  准备（约 10–20s），e2e 超时设为 10 分钟。
