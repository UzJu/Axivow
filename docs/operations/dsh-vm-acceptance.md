# DeepSeek Harness 三平台验收（E3）

本文件是执行清单，不是通过证据。当前仓库只有 E0/E1/E2 证据；在专用 VM 上按本文件跑完并记录结果之前，不得声称阻断、安装或三平台兼容已实机通过。

> 2026-12-05 注：2026-11-03 的 [E3 报告](../superpowers/reports/2026-11-03-dsh-capability-completion.md) 记录过三平台托管 runner 的安装、真实会话与自保护门禁；其中规则级 deny 与 `RulesUnverified` 已随提交 `bce2394` 退役。由于本地同步门禁和 Skill 发现已变化，仍需按本清单在当前版本重新执行并留档。

前置（缺一不可）：

- 专用测试 VM：Windows 10/11、macOS 12+、Linux（amd64 或 arm64）各一台；不得使用开发机或真实用户环境。
- 可连接的测试 Control Plane（Backend API + Agent gRPC）与一次性注册码。
- 目标 DSH 制品及版本（CLI 或 Desktop），记录下载 URL、文件哈希与 `dsh --version`。
- 可用模型测试入口（仅用于发一轮真实会话）。
- 记录表：每个入口、每个结果单独一行；未执行写 `not_run`，不得用别的入口代表。

## 1. 环境取证

```bash
uname -a                     # Windows: systeminfo
dsh --version                # 记录完整输出
ls ~/.dsh/profiles           # 记录实际 profile
```

若 `dsh` 不在 PATH、但 Desktop 自带运行时：先记录实际可执行入口，不得据此断言“未安装”。

## 2. 脚本注册（真实发布制品）

1. 从控制台生成安装命令，使用**发布下载的 Agent 制品**，不要用开发目录二进制替换。
2. 执行脚本，记录：
   - 设备是否注册成功；
   - 服务是否启动；
   - Claude Code / DeepSeek Harness 逐产品结果；
   - 首个事件时间。
3. 仅在 DSH Desktop 的机器上重复一次，确认页面显示“发现”而不是消失。

通过标准：没有任何支持产品时设备仍注册成功；DSH 未启用时显示未启用，不显示已保护。

## 3. 启用与首事件

1. 在用户 YAML 写 `integrations.deepseek_harness.enabled: true` 与真实 profile（如 `desktop`）。
2. 重新运行该用户的 `axivow-agent install --config <user yaml>`。
3. 启动 DSH，发一轮包含一个工具调用的会话。
4. 记录：
   - bundle 目录与 `bridge.json`（含 `inventoryEnabled`）；
   - `dsh plugin` 注册输出；
   - 端点 spool 首个事件的 `event_id`、`native_session_id`、`run_id`；
   - 后端 Session/Trace 页是否出现同一事件。

## 4. 观察与自保护拦截对照

> 2026-12-05 现状：本地同步门禁只执行 always-on 自保护，不读取平台策略或内置规则；平台策略的 deny/redact 不会在本机产生 would_block 或阻断。不得用“发布一条 deny 策略”作为 DSH 拦截验证。

1. 观察（Observe）：确认工具执行，并在 spool 中看到对应 `tool/call`、`tool/result` 观察事件；平台策略不参与本地判定。
2. 自保护拦截：对 `tools/pre-execute` 构造一次篡改 Axivow 自有 bundle/状态目录的写入或 shell 调用（测试用临时文件，不修改真实安装）：
   - 先跑 allow 对照，确认标记文件出现；
   - 再跑自保护目标，确认被 deny、标记文件不出现，且宿主正常结束。
3. 分别制造：helper 失败、CLI 失败、两者同时失败、`fail_closed` 开/关。
4. 记录每次实际执行次数、标记文件状态与 spool 覆盖缺口。

注意：`tools/pre-execute` 与 `agent/pre-step` 在真实 Harness 验证前保持 `pending_review`；`RulesUnverified` 与规则执行链已随提交 `bce2394` 删除。不能通过改代码把平台策略变成本地 deny 来声称已验证阻断。

## 5. 资产与运行时观察

1. 在 profile 下放置一个测试 Skill（目录包）与一个 flat `.md`，确认两者都出现且哈希一致。
2. 配置一个 mcp-client 行（stdio，命令只做 `--help`），确认只采集命令与 env 键名，不出现 env 值。
3. 在 DSH 中触发 `tools/change` / `skills/change`，确认 inventory cache 生成且发现页合并。
4. 删除一个 Skill 后重新扫描：静态资产消失；运行时可见性按新一代更新，不误删其他根资产。

## 6. 卸载与升级

1. 正常卸载：bundle 目录、状态文件与自有条目被清理；用户其他 plugin 不变。
2. 升级：复装后不产生重复端点/bundle；历史事件仍可读。
3. 强杀进程：记录尾部事件丢失情况，确认不会伪造正常结束。

## 7. 单 Session 取消（本地协议）

1. 启动两个并发会话 A/B，记录各自的 `session_id` 与 `run_id`。
2. 对 A 提交取消：
   ```bash
   axivow-agent control --config ~/.axivow/agent.yaml      --session <A-session> --run <A-run> --command-id cancel-A-1 --reason vm-check
   ```
3. 确认：A 停止、B 继续、共享 Host 存活；`AxivowControlResult` 的 status 为 `idle`/`timeout`，不能把 timeout 写成已停止。
4. 恢复 A 产生新 run 后，旧 run 的取消命令不得影响新 run。
5. 后台 job 与外部 subagent 单独记录，不在当前停止保证内。
6. 该协议尚未在真实 Harness 验证；在 VM 通过前 `kill:session` 保持 `pending_review`。

## 8. 结果记录模板

```
入口：Windows Desktop / Windows CLI / macOS CLI / Linux CLI / headless
DSH 版本：            制品 hash：
profile：
注册：pass/fail        首事件：时间 / event_id
安装：pass/fail        页面状态：发现 / 未启用 / 已保护
观察：pass/fail         自保护拦截对照：allow 标记 / deny 标记
资产：Skill 数 / MCP 数 / 指令数 / 模型端点
卸载：pass/fail        残留：
未执行项与原因：
```

全部入口跑完后，把结果汇总回 `docs/superpowers/reports/`，再决定是否提升能力等级。任何 `not_run` 都不算通过。
