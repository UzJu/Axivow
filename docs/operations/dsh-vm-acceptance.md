# DeepSeek Harness 三平台验收（E3）

本文件是执行清单，不是通过证据。当前仓库只有 E0/E1/E2 证据；在专用 VM 上按本文件跑完并记录结果之前，不得声称阻断、安装或三平台兼容已实机通过。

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

## 4. 观察与阻断对照

1. 观察（Observe）：策略为 observe，确认工具执行且记录 would_block（若有命中）。
2. 拦截（Block）：只对 `tools/pre-execute` 配置 deny，使用**会产生副作用**的测试命令（例如写入沙箱标记文件）：
   - 先跑 allow 对照，确认标记文件出现；
   - 再跑 deny，确认标记文件不出现，且宿主正常结束。
3. 分别制造：helper 失败、CLI 失败、两者同时失败、`fail_closed` 开/关。
4. 记录每次实际执行次数、标记文件状态与 spool 覆盖缺口。

注意：当前代码在未验证控制点只输出 would_block。若现场必须验证真实 deny，需要先完成本文件的 E3 并把 `RulesUnverified` 的放开作为独立变更评审，不能直接改代码后声称已验证。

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
观察：pass/fail         拦截对照：allow 标记 / deny 标记
资产：Skill 数 / MCP 数 / 指令数 / 模型端点
卸载：pass/fail        残留：
未执行项与原因：
```

全部入口跑完后，把结果汇总回 `docs/superpowers/reports/`，再决定是否提升能力等级。任何 `not_run` 都不算通过。
