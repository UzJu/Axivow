# Endpoint Agent 手动验收指南

本指南用于**人工**验证 Agent 的原生生命周期。自动化测试覆盖纯逻辑、协议与 DB 持久化；
以下步骤涉及在本机安装/卸载、修改 `~/.claude/settings.json`、申请系统权限和
三平台探针行为，必须由人在目标机器上执行并记录结果。

> 不要在生产用户的真实账号上执行卸载与撤销测试；建议使用测试机或测试用户。

## 0. 前置条件

- 已部署 Control Plane（见 `deployments/docker/README.md`），并取得：
  - 管理 API 与 Agent HTTP 地址（同源，例如 `https://axivow.example.com`）
  - Agent gRPC 地址（例如 `api-host:9443`）
  - 若 gRPC 非回环部署：按部署拓扑准备代理或后端 `grpc_tls` 证书与 CA；Agent 侧 `backend.grpc_tls`
- 管理员在控制台「AI BOM → 终端 → 注册并安装 Agent」打开安装抽屉，抽屉会自动读取
  所选组织或部门的安装密钥并生成内嵌密钥的安装命令；安装密钥只交给目标机执行，不要
  写入工单或仓库。注意 `--install-key`/`-InstallKey` 会出现在命令行与 shell 历史中。
  高安全场景可用一次性注册码替代：当前控制台不提供生成入口，需由管理 API
  `POST /api/v1/enrollment-tokens` 创建，脚本会隐藏回显读取，或通过
  `--enrollment-code-file` 从 0400/0600 文件读取。

## 1. 安装（推荐：一条命令）

在控制台「AI BOM → 终端 → 注册并安装 Agent」复制安装命令后，在目标机执行：

```bash
curl -fsSL https://<control-plane>/api/v1/install/agent.sh | sudo sh -s -- --install-key <安装密钥>
```

Windows（管理员 PowerShell，以控制台抽屉显示的命令为准）：

```powershell
irm https://<control-plane>/api/v1/install/agent.ps1?download=1 -OutFile agent.ps1
powershell -ExecutionPolicy Bypass -File .\agent.ps1 -InstallKey <安装密钥>
```

Windows 脚本注册 SCM 服务 `AxivowAgent`。若已安装的服务需要更新，脚本用
`sc.exe config` 更新二进制路径而不是重新 `New-Service`；若二进制尚不支持服务模式
（旧版）或启动失败，安装**不会中断**，而是告警并注册开机回退任务
`AxivowAgentBoot`（SYSTEM 身份运行 `run --config`）。服务恢复可用后重新运行安装
脚本会删除该回退任务。

脚本自动完成：下载制品 → 校验 SHA-256 → 安装二进制与配置 → 安装系统服务 →
使用安装密钥（`--install-key` / `-InstallKey`）完成注册，未提供密钥时提示粘贴一次性
注册码 → 以机器服务身份执行 `install --all-users`，为每个检测到
Claude Code 的真实用户安装 Hook/Mods 并注册该用户的 helper（其余用户不创建目录）。

重跑安装脚本时，若本机已有身份，脚本先执行 `axivow-agent verify --config <path>`
校验令牌：有效则只做升级；被控制面拒绝（401）时要求重新提供安装密钥或一次性注册码，
把旧身份目录改名为 `identity.bak.<时间戳>` 备份后重新注册。需要应用新的部门安装密钥
范围时，即使旧令牌仍有效，也要显式加 `--re-enroll`（Windows 为 `-ReEnroll`）。
服务未注册或未处于 active 状态时脚本以非零退出码结束，不再打印“安装完成”。

**安装拓扑（人工核对重点）**：

- 机器服务配置 `/etc/axivow/agent.yaml`（macOS/Linux）写共享策略缓存
  `<state>/policy-cache.json`（0644），并配置 `state.event_spool_glob`
  与 `discovery.user_homes_glob`。
- 用户配置 `~/.axivow/agent.yaml`（0600）读取同一策略缓存，事件写入
  `~/.axivow/events.jsonl`；由机器服务生成，Hook 命令的 `--config` 指向它。
- 机器级 ledger `<state>/user-integrations.json`（0600）记录每个 home 的检测、
  安装与 helper 状态；`integrations.install_all_users=true` 时机器服务按
  `integrations.user_repair_interval_seconds` 周期修复（Linux 由独立
  `axivow-agent-users.timer` 执行）。
- 服务按 glob 汇总各用户事件；**不要**把机器服务配置当作用户 Hook 配置。

**人工验收重点**：安装密钥或一次性注册码只从控制台复制到目标机/从终端隐藏读取（安装密钥会出现在命令行参数与历史中，验收时注意脱敏）；服务启动后控制台显示 online；Hook 生效；
用户 spool 事件出现在 Session Trace。

### 手动安装（备选）

macOS/Linux 需自行放置二进制、写配置并注册 launchd/systemd；Windows 当前没有 MSI
制品，使用 `install/agent.ps1` 脚本安装，脚本注册 SCM 服务 `AxivowAgent`（旧版
二进制不支持服务模式时回退为开机计划任务）。安装后机器级服务（或回退任务）运行，
`axivow-agent version` 输出版本。

### Windows 手工验收清单

以下步骤需在 Windows 10/Server 2016+ 实机逐项执行并记录结果。**未实机验证的项
不得当作已确认能力**，检查不到时应记录为“未确认”，不能视为安全通过。

1. **安装**：管理员 PowerShell 执行控制台安装抽屉给出的命令（含 `-InstallKey`）：
   ```powershell
   irm https://<control-plane>/api/v1/install/agent.ps1?download=1 -OutFile agent.ps1
   powershell -ExecutionPolicy Bypass -File .\agent.ps1 -InstallKey <安装密钥>
   ```
   预期安装流程走完；二进制在 `C:\Program Files\Axivow`，机器级配置在
   `C:\ProgramData\Axivow\agent.yaml`（ACL 仅 SYSTEM/Administrators）。
2. **服务状态**：`Get-Service AxivowAgent` 与 `sc.exe query AxivowAgent`。
   新二进制应为 `Running`；旧二进制启动失败时安装不中断，并出现
   `AxivowAgentBoot` 开机回退任务（`Get-ScheduledTask AxivowAgentBoot`）。
3. **注册**：安装密钥通过 `-InstallKey` 传入；未提供密钥时按提示粘贴一次性注册码
   （`Read-Host` 隐藏回显；不要写入环境变量）。预期注册成功，
   `C:\ProgramData\Axivow\identity` 出现本机令牌，控制台不回显。
4. **心跳**：控制台端点页显示 `online`，最后心跳约每 30 秒更新；停止服务 90 秒后
   显示 `offline`（不是 `uninstalled`）。
5. **Hook 事件**：以当前用户运行一次 Claude Code 交互。预期
   `%USERPROFILE%\.axivow\events.jsonl` 增长，Session Trace 出现对应事件。
   Hook/Mods 在 Windows 上的实际控制点能力尚未实机验证，需如实记录。
6. **策略下发**：控制台发布观察（observe）策略。预期日志出现「已应用平台策略」；
   服务不可用、仅靠 `AxivowAgentBoot` 运行时的行为需实机确认。
7. **升级**：控制台下发升级任务。预期状态以实机结果为准；验证前不得显示或表述为
   `succeeded`。
8. **卸载**：管理员 PowerShell 执行
   `irm https://<control-plane>/api/v1/install/uninstall-agent.ps1 | iex`。
   预期服务、`AxivowAgentHelper-<SID>`/`AxivowAgentBoot`、所有已检测用户的
   Hook/Mods、身份与数据目录被清理，失败项汇总提示；运行中的 exe 需重启后删除。

## 2. 注册

```bash
# 手工/批量注册从 stdin 输入；注册码不要放进命令行参数、环境变量或 URL
read -r -s CODE
printf '%s' "$CODE" | sudo /opt/axivow/axivow-agent enroll \
  --config /etc/axivow/agent.yaml
```

**预期**：输出 `注册成功：endpoint_id=... installation_id=...`；身份目录出现
`agent_token`、`installation.id`、`policy_public_key.pem`，权限 0600。
令牌不出现在终端输出、日志或控制台。

校验既有令牌（无副作用，供安装脚本与排障使用）：

```bash
sudo /opt/axivow/axivow-agent verify --config /etc/axivow/agent.yaml
# 有效：退出码 0；令牌被撤销/过期/端点删除：退出码 1（HTTP 401）
```

## 3. 用户级 Claude Code 集成（每个登录用户）

### 3.1 机器服务批量安装（桌管/无人值守场景，优先验证）

安装器新装会把 `integrations.install_all_users` 写成 `true`。管理员也可手动以
root/SYSTEM 执行：

```bash
sudo /opt/axivow/axivow-agent install --all-users --config /etc/axivow/agent.yaml
```

**预期**：只为已检测到 Claude Code 的 home 生成 `~/.axivow/agent.yaml`、写入
`~/.claude/settings.json` 的 Axivow Hook，并注册该用户 helper（macOS LaunchAgent、
Linux systemd user unit、Windows `AxivowAgentHelper-<SID>` 计划任务）。未检测到产品
的用户目录不被创建。删除某用户的某个 Hook 或 helper 注册后，最多一个
`user_repair_interval_seconds` 内应被修复；覆盖缺口以 `AxivowCoverageGap` 上报
（detail 只含产品、阶段与 home 哈希）。

`--if-due` 只在上次执行已超过修复间隔时运行，供 timer 或服务循环调用；重复执行
`install --all-users` 必须幂等，不重复注册 helper、不改写未变化的用户配置。

### 3.2 单用户手动安装（调试/回退）

```bash
# 以该登录用户身份执行（不要 sudo）
axivow-agent install --config ~/.axivow/agent.yaml \
  --mods-state /Library/Application\ Support/Axivow/mods-bridge.json
# Linux: --mods-state /var/lib/axivow/mods-bridge.json
```

**预期**：`~/.claude/settings.json` 新增带 `AXIVOW_MANAGED_HOOK=1` 的 Hook；
`~/.claude/skills/axivow-mods/` 出现官方插件布局（`.claude-plugin/plugin.json`、`hooks/hooks.json`、`hooks/register.js`）且由 Claude Code 自动加载；其他设置保持不变。
若 `mods-bridge.json` 不存在，Hook 仍应安装成功并提示 Mods 未安装。

## 4. 在线状态、心跳与离线

| 字段 | 预期 |
| --- | --- |
| 状态 | `online` |
| 最后心跳 | 每 30 秒更新（可在 `runtime.heartbeat_seconds` 调整） |
| 心跳内容 | 版本、策略版本、spool 深度、ACK 序号 |
| 离线 | 停止服务 90 秒后控制台显示 `offline`，不是 `uninstalled` |
| 资产 | Skill/MCP/Plugin/Prompt/Hook/模型端点；多用户机器应出现各用户资产 |

## 5. 策略下发与本地执行边界

> 2026-12-05 现状：Agent 本地同步门禁只执行 always-on 自保护，不再评估平台策略中的通用规则；DLP 检测器仍用于事件脱敏。不要把“发布 block 策略”当作本地拦截证据。

1. 控制台创建策略 → 编辑 YAML → 发布 `observe`。
2. 在线 Agent 应在 5 秒轮询内应用新版本（日志出现「已应用平台策略 version=...」），
   无需重连。
3. 触发 DLP 检测（例如在 Prompt 中输入测试密钥形态字符串）。**预期**：Claude Code
   行为不变；上报事件中的命中字段已脱敏，并带 `_axivow_dlp` 命中元数据；本地规则
   不产生 `would_block` 决定。
4. **自保护拦截**：让 Claude 尝试修改或删除 Axivow 自有文件、Mods 插件或服务，
   预期 `PreToolUse` 被 `self-protection` 拒绝，与策略 mode 无关；其他事件不声称
   可阻断。改写或删除 `~/.claude/settings.json` / `settings.local.json` 只记录
   `would_block`（告警可见但不阻断），探针会按 ensure 周期补回 Hook。
5. **AI 研判拦截**（仅在已配置语义检测与模型时）：非 shadow、`effective_action=block`
   且 `enforceable` 的结论可在同步控制点拒绝；shadow 结论只记录，不阻断。未配置时
   明确记录该项未执行。
6. **策略签名/过期**：把策略 `expiresAt` 设为过去时间，Agent 必须拒绝该版本并保留
   当前缓存，不得显示为已应用。

## 6. 升级与回滚

1. 控制台对设备下发升级任务（需要已发布且带签名的 release）。
2. **预期**：任务先显示 `pending/sent`；Agent 验签、验摘要、验版本后替换二进制并
   主动重启；重启后 `ConsumePending` 确认版本一致才显示 `succeeded`。
3. 人工验证签名：篡改 release index 的 `file_sha256` 或 Offer 签名，Agent 必须拒绝
   并保留旧版本。
4. 人工验证回滚：人为让新版本启动失败（例如替换损坏二进制），重启后应恢复
   `.previous` 并回报 `rolled_back`。
5. Windows 升级下发需实机验证；在验证前不得把升级状态显示或表述为成功。
6. **macOS 完全磁盘访问权限跨升级保持**（专用 VM）：升级前在系统设置中为
   `/opt/axivow/axivow-agent` 授予完全磁盘访问权限，并确认日志出现
   `full_disk_access_granted`；升级后不做任何重新授权，日志仍应为 granted，
   `codesign -d -r- /opt/axivow/axivow-agent` 的指定要求应为证书/identifier
   而不是 cdhash。升级后出现 `full_disk_access_denied` 说明发布制品未用稳定
   身份签名，属于发布缺陷。

### Offer 载荷与拒绝路径（v1/v2/v3）

远程升级的成功判定以 target 达到 `verified` 为准，不能把 `pending`/`offered`/`sent`
当成成功。控制面按端点能力选择载荷：

- **v1 载荷**（默认）：绑定 `version`、`os`、`arch`、`artifact_sha256`、`deadline`、
  `job_id`。Agent 验签、验摘要、验平台后下载并原子替换。
- **v2 载荷**：端点上报 `agent:upgrade_offer_v2` 时使用，额外绑定
  `min_source_version`、`rollout_id`、`rollback`。签名载荷按固定字段顺序重算，新增字段
  一并受签名保护。
- **v3 载荷**：端点上报 `agent:upgrade_offer_v3`（本地同时有 installation/endpoint
  ID）时使用，在 v2 字段之后追加 `installation_id`、`endpoint_id`。Agent 用本地
  identity 重算并验签；ID 不符（例如把 offer 重放到另一端点）即拒绝。老 Agent 继续
  收 v1/v2，新 Agent 对旧控制面的 v2 签名仍可回退验签。

必须人工验证以下拒绝路径（保持旧版本并如实记录结果）：

- **`min_source_version` 拒绝**：offer 的 `min_source_version` 非空且端点当前版本更低，
  Agent 在下载前拒绝，错误码 `below_min_source_version`，不替换二进制。
- **非回滚降级拒绝**：`rollback=false` 且目标版本不高于当前版本时拒绝，错误码
  `downgrade_rejected`。
- **`rollback=true` 降级**：只有 v2 载荷能表达降级，Agent 仅在 `rollback=true` 时允许
  目标版本低于当前版本；未上报 v2 能力的端点在计划级回滚中**不会收到 offer**（控制面
  记录「回滚 offer 需要端点能力 `agent:upgrade_offer_v2`」），target 保持非终态。
- **失败候选的回滚**：让新版本启动失败（例如替换损坏二进制），重启后
  `ConsumePending` 发现运行版本与目标不一致，Agent 恢复 `.previous` 并回报失败
  （`FAILED`，原因 `upgrade_failed`），target 置 `failed`。
- **就绪超时回滚**：让新版本能替换但连不上控制面。`ReadinessTimeout`（90 秒）到期后
  Agent 必须先把 `.previous` 恢复为可执行文件并停止进程；服务管理器拉起旧版本后上报
  `FAILED`（`reason=health_check_failed`），target 置 `failed`。仅“停止进程、等同一
  新版本重启”不算通过。
- **手动单端点升级预检**：在「AI BOM → 终端」对不存在的版本、缺少 OS/架构制品、
  降级或低于 `min_source_version` 的情况点击「升级」时，必须提示预检失败并展示问题
  原因（不关闭弹窗）；通过后目标状态进入 pending/已下发，并带有效期。

以上升级、拒绝和回滚步骤**只能在专用测试 VM 上执行**，禁止在开发机安装 Agent、注册
服务或修改系统级配置。VM 地址与凭据维护在 `CLAUDE.local.md`，不写入本手册。

### 计划级灰度与回滚（P2）

以下步骤在控制台「AI BOM → Agent 发布」验证计划级灰度与回滚，页面入口、字段含义与
状态码见 [`agent-rollout.md`](agent-rollout.md)。每步记录页面显示的状态、错误提示与
时间，未验证项写「未确认」。

- [ ] 1. 控制台创建两波计划（10%/90%），关闭自动推进；第 3 步预检无问题，确认批次
      预览与实际终端一致。
- [ ] 2. 在详情页点击「启动」后第一波 target 从 `pending` → `offered`，Agent 重启后
      `restarted`，心跳版本匹配后 `verified`；未把 `offered` 当成功。
- [ ] 3. 第一波全部终态后点击「推进下一批」激活第二波；全部 `verified` 后计划
      `completed`。
- [ ] 4. 在测试发布目录把一台测试机对应平台的制品 SHA `file_sha256` 改错（注意发布
      索引条目按 OS/架构共享，会同时影响该平台所有目标终端，只用对应平台的一台测试机
      或收紧测试设备组范围），创建 `failure_threshold=0` 的**自动**计划：必须
      `auto_advance=true`、窗口覆盖当前时间（未启动的自动计划会在窗口开始后由 Worker
      自动启动），Worker 才会评估失败率；否则计划 no-op。该端点 `failed`（错误码
      `artifact_digest_mismatch`），计划自动 `paused(failure_threshold_exceeded)`，
      审计 `agent.rollout.pause` 与 WARN 日志存在。
- [ ] 5. 对已 `verified` 端点执行计划级回滚，原因必填；新反向计划为手动启动
      （`rollback=true`），在反向计划详情页点击「启动」后端点版本回到
      `rollback_version` 并再次 `verified`。只有上报
      `agent:upgrade_offer_v2=supported` 的端点会进入反向计划；未上报 v2 的端点会被
      排除（审计中记录排除数量），全部被排除时控制台提示没有可回滚的已验证端点。
- [ ] 5.1 验证 `window_elapsed` 恢复语义：让自动计划的 `window_end` 到期并自动
      `paused` 后，在详情页点击「恢复」；下一轮 Worker 扫描必须再次暂停。正确处置是
      新建覆盖有效时间窗口的计划，不要依赖「恢复」或「推进下一批」恢复自动推进。
- [ ] 6. VM 验收（升级前后各跑一次，记录报告路径与版本；主机/用户为占位符，实际值维护在
      `CLAUDE.local.md`，凭据只从 `AXIVOW_VM_PASSWORD`（配合 `sshpass`）或 SSH 密钥读取，
      不写入文档或仓库）。升级前只记录版本、不要带目标版本，否则断言会失败退出；升级后
      再断言目标版本：

```bash
export AXIVOW_VM_HOST="<vm-host>"
export AXIVOW_VM_USER="<vm-user>"

# 升级前
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent

# 升级后
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent \
  --expect-version 0.5.0
```

`vm-agent-verify.sh` 只支持 macOS（`--service-label`）与 Linux（`--service-unit`）；Windows
的服务检查记为 `unknown`，需按上方 Windows 手工验收清单单独验证。

## 7. Kill Switch

1. 在测试机启动一个可识别的 `claude` 进程（或测试替身），控制台下发 Kill Switch。
2. **预期**：Agent 枚举到进程，SIGTERM 后必要时 SIGKILL，回报 `succeeded` 与终止数量。
3. 无匹配进程时回报 `failed`；探针不可用时回报 `unsupported`。
4. 确认平台区分「已下发」「已确认」「已执行」，不把下发当成功。
5. Windows 需在实机确认 Toolhelp/iphlpapi 路径与权限。

## 8. Mods

1. 服务启动后确认共享目录出现 `mods-bridge.json`。
2. 安装插件后启动 Claude Code，触发 `turn.start`/`tool.call` 等事件。
3. **预期**：Session Trace 出现来源为 Mods 的事件；bridge 不可用时 Claude Code
   行为不变且平台显示覆盖缺口。
4. 真实 Mods runtime 未验证；需记录 ESM 加载、`$.http.fetch` 被禁用的表现。

## 9. 撤销

控制台撤销该设备的 Agent 令牌。

**预期**：Agent 的 gRPC 连接在 ≤30 秒内被拒绝，并持续退避重连；HTTP 返回 401。
撤销**不等于**远程卸载成功。

## 10. 卸载（完整清理）

```bash
# 远程卸载：控制台下发；等待 Agent 回报 succeeded 后再确认本机清理
# 本地完整卸载：
sudo /opt/axivow/axivow-agent purge --config /etc/axivow/agent.yaml
```

Windows 本机卸载（管理员 PowerShell）：

```powershell
irm https://<control-plane>/api/v1/install/uninstall-agent.ps1 | iex
```

脚本逐个处理服务、`AxivowAgentHelper-<SID>`/`AxivowAgentBoot` 计划任务、所有已检测
用户的 Hook/Mods 集成、`purge` 与安装/数据目录，单项失败不中断并汇总提示；不再要求
其他用户各自执行
`axivow-agent.exe uninstall --config "%USERPROFILE%\.axivow\agent.yaml"`。正在使用的
exe 若无法立即删除，按脚本说明重启后处理。

**预期**：服务、程序、令牌文件、spool、日志、Axivow 管理的 Hook/Mods 全部移除；
其他插件、MCP、用户 Skill 与项目代码不受影响。远程卸载在回报后清理身份/队列/
服务/二进制；Windows 运行中 exe 可能需重启后删除。

## 11. 清理测试环境

- 控制台撤销测试设备并删除测试用户。
- 删除测试机上的测试目录（如 `/tmp/axivow-*`）。
- 若测试过拦截（Block）策略，确认已回滚到观察（Observe）或删除策略。

## 已知限制（必须如实记录）

- Agent 认证使用每台 Agent 独立的随机 Bearer 令牌，无固定有效期；撤销后需重新注册。
- gRPC TLS 按地址推导：回环地址默认明文，非回环地址默认启用 TLS；非回环使用明文必须
  显式 `allow_insecure: true`。仓库 `configs/agent.yaml` 显式 `grpc_tls.enabled: false`
  仅用于本地联调。
- 运行时阻断依赖 Claude Code Hooks/Mods 的同步控制点；OS 层 Kill Switch 是端点级
  进程终止，不是会话级策略阻断。
- OS 探针为用户态采样：macOS 轮询而非 FSEvents，Linux inotify 无触发 PID，
  Windows 文件观察为轮询回退；均不承诺完整可见。
- AI 与沙箱检测未配置；相关评估显示 `inconclusive`，不得视为安全通过。
