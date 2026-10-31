# Task 3 详细设计：Endpoint Agent 生命周期

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 1 的 enrollment/control 协议以及 Task 2 的管理端点；覆盖安装、注册、升级、远程卸载和完整清理。
- 本文是 Task 3 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 3: Endpoint Agent 安装、注册、升级与卸载

**Files:**
- Create: `agent/internal/enrollment/{client,credentials}.go`
- Create: `agent/internal/update/{manifest,verify,apply,rollback}.go`
- Create: `agent/internal/platform/{darwin,windows,linux}/service.go`
- Create: `scripts/release-agent.*` and platform packaging metadata under `deployments/agent/`
- Modify: `agent/cmd/axivow-agent/main.go`, `agent/internal/app/app.go`, `agent/internal/config/config.go`, `configs/agent.yaml`, `Makefile`
- Create: platform-specific lifecycle tests under `agent/internal/{enrollment,update,platform}/`

**Interfaces:**
- Console exposes signed, versioned per-OS artifacts and a short-lived one-time enrollment bootstrap. macOS/Linux provide a copyable install command that fetches a verified installer then prompts for bootstrap input; Windows provides signed MSI/installer download.
- Agent enrollment returns installation ID, organization binding, a per-Agent device token and initial policy using TLS. Bootstrap tokens are one-use and expire; device tokens are stored in OS-protected storage or permission-restricted files and can be revoked (re-enrollment issues a new token; there is no certificate rotation).
- Update manifest binds version, OS, architecture, artifact digest, signature and minimum supported version. Agent verifies before replacement, retains rollback slot and reports result.
- Uninstall removes only Axivow-owned program/service, credentials, cache/spool/logs and Claude Code Hook/Mods entries; preserves unrelated user configuration and user data.

- [ ] Write `TestEnrollmentTokenSingleUseAndExpiry`, `TestUpdateRejectsBadSignature`, `TestUpdateRollbackRestoresPreviousVersion` and `TestInstallerDoesNotPersistBootstrapSecret`.
- [ ] Implement shared enrollment/update state machines; every operation is idempotent and reports explicit success/failure stage.
- [ ] Implement native service/package integration separately for macOS, Windows and Linux; publish supported OS and architecture matrix.
- [ ] Implement one-command macOS/Linux bootstrap and signed Windows package; installer never places enrollment secret in persistent YAML, URL, environment variable or ordinary log.
- [ ] Implement full uninstall including settings hook command and Mods registration cleanup, without deleting unrelated Claude Code settings.
- [ ] Build for each release target and run lifecycle tests on native platform runners/VMs; cross-compilation alone is insufficient.

## 功能实现设计

### 3. 探针交付、注册与生命周期

#### 3.1 安装包与下载

每个 Control Plane 发行版把本版本 Agent 安装物和 `release-index.yaml` 放入 Backend OCI 镜像只读目录 `/opt/axivow/agent-releases/`；不引入对象存储或额外发布服务。Release manifest 字段为 `version/os/arch/artifact/file_sha256/signing_identity/min_agent_version/mods_bundle_sha256/release_notes`。API 返回匹配 OS/架构的 manifest，浏览器在已登录会话下下载；服务端返回的 `Content-Disposition` 使用固定安全文件名。

macOS 包为 Developer ID 签名并公证的 `.pkg`，Linux 为签名校验的 tarball 加 systemd unit，Windows 为 Authenticode 签名 MSI。macOS/Linux 安装页的一行命令只下载 bootstrap 程序；程序在本地核验签名/摘要后运行，读取控制台传入的 15 分钟、单次有效 enrollment code（无参数时回退为隐藏回显的交互输入），不把 code 放入 URL、YAML 或 Agent 自身命令行。Windows MSI 使用交互式安装输入该 code；静默企业部署由 MDM 安全注入 stdin/file，不写普通 MSI log。

版本文件和签名私钥不放在 Docker 镜像构建机、运行容器或仓库；构建机签完包之后由发行流水线将公有制品、摘要、签名和 manifest 合并进发行镜像。升级发布 Backend 镜像时 Agent 版本索引一起更新；自托管离线环境只需分发签名 OCI 镜像。

#### 3.2 Enrollment：一次性代码换设备 Bearer 令牌

1. 具备 `endpoints:enroll` 的管理员在 Console 生成 enrollment code；Backend 用 `crypto/rand` 生成 256-bit 随机值，仅将 SHA-256 存入 `enrollment_tokens`，默认 15 分钟有效、最多注册一台设备，可在生成时选设备组和 OS 限制。
2. 安装器通过 TLS `POST /api/v1/agent/enroll` 把 code 放在 `X-Enrollment-Code` 请求头提交，正文只含 OS、架构、Agent 版本和主机名；code 不进入 URL、日志或命令行参数。
3. Backend 校验 token hash、时限、OS 和并发消费，在单事务中消费 token、创建 Endpoint/AgentInstallation，并用 `crypto/rand` 生成 32 字节随机 device token（hex），仅持久化其 SHA-256；Enrollment code 与完整 token 不写日志。
4. Agent 把 token 保存到受限目录（macOS `/Library/Application Support/Axivow/identity/`、Linux `/var/lib/axivow/identity/`、Windows `C:\ProgramData\Axivow\identity\`），由 root/SYSTEM 拥有并仅其可读，文件权限 0600（Windows 使用关闭继承的 DACL）。token 只返回一次，永不上传到客户端之外的位置。部署方以 FileVault/BitLocker/LUKS 等全盘加密保护关机/失窃设备数据。
5. Agent 后续每个 RPC 和 Skill 上传都以 `Authorization: Bearer <token>` 认证；gRPC `Connect` 的 `AgentHello.installation_id` 必须与 token 绑定的安装一致。撤销设备时服务端清空 token hash 并关闭现存 stream，Agent 收到 `Unauthenticated`/401 后必须重新注册；不提供客户端证书、CA 或续期端点。
6. 重复安装/注册使用新的 code 创建新的安装记录；同一 code 的并发请求只允许一个成功，重放返回 410 `enrollment_token_consumed`。

Enrollment API 必须经 TLS；控制台生成的一键命令可把本次 15 分钟、单次有效的 code 作为 shell 参数传入以支持免粘贴安装，但 code 仍不得进入 URL query、YAML、Agent 自身命令行或日志，安装成功后立即失效。无参数时安装器回退为隐藏回显的交互输入；企业批量部署可用 stdin/受控文件注入。

#### 3.3 心跳、状态和远程升级

Agent 每 30 秒心跳一次并加 0–10 秒随机抖动，消息含 installation ID、Agent 版本、OS/架构、Claude Code 表面/版本、能力摘要、当前策略版本、spool 深度和最近 ACK。连续 90 秒无成功心跳后 Backend 标记 `offline`，保留最后在线时间；启动、断网、恢复、权限缺失均形成状态变化审计/事件。

Endpoint 状态机：

```text
registered → online ↔ offline
      ├────→ degraded（本机服务可连，但配置/Hook/能力自检失败）
      ├────→ upgrade_pending → upgrading → online
      │                       └─失败→ rollback → online/degraded
      └────→ revoked（撤销设备令牌）
online/offline → uninstalling → uninstalled（卸载器回报）
```

远程升级过程：管理员选择 release + device group + rollout percentage；Backend 为每台设备建立 UpgradeJob 并按分组发 `UpgradeOffer`；Agent 下载包到私有 staging，验证签名、SHA-256、OS/arch、版本单调性及 Mod bundle 签名；由独立的高权限 Updater 停止/暂停 Agent Service 与用户 Helper，保留旧版本槽位并启动新版本，再执行 IPC/Hook/Mods 健康握手。Windows 上不能覆盖正在运行的 EXE，因此 Service/Updater 从版本槽位启动 Agent 子进程并切换受 ACL 保护的活动版本指针；不得让运行中的 Agent 自我覆盖。握手成功后提交版本并回报 `succeeded`，否则恢复旧槽位、重启并回报失败阶段。服务端仅在 Agent 明确回报后展示成功；offer 已发送不能冒充升级成功。离线端点保留待升级状态，过期策略由管理员取消。

本地卸载使用 MSI/PKG/卸载子命令清理 Agent 服务、updater、设备令牌、配置、spool、缓存、日志及带 Axivow 所有权 marker 的 Claude Code Hook/Mods 项。平台可下发独立签名且有时限的 `UninstallCommand`；Agent 在开始清理前验证 command ID/目标 installation/过期时间/签名，完成后先用现存令牌连接上报逐项结果，再销毁本地令牌。服务端只在收到成功结果后标 `uninstalled` 并撤销凭证。部分清理失败标 `uninstall_failed` 并保留可修复诊断信息；离线设备保持 pending。卸载不删除用户 Skills、MCP、settings 中其他扩展、项目代码或平台审计。`revoke` 是单独的紧急凭证撤销操作；一旦先撤销令牌，离线/失联 Agent 无法收到卸载命令。

#### 3.4 系统服务与 Claude Code 用户会话的边界

Claude Code 配置、Hook 和 Mods 是用户级资源；一个系统服务不能代替每个用户会话执行 Hook，也不能把共享设备令牌交给 Hook 进程。首阶段采用“机器级 Agent Service + 每个登录用户的低权限 Agent Helper”两层模型：Service 持有 Backend 设备令牌身份、升级器、策略分发和机器级 Probe；用户登录后由 Service 启动或唤起该用户 Helper，Helper 使用当前 OS 用户身份维护用户级 Claude 集成，并将用户/session 标识附到事件。Agent Helper 不持有 Backend 设备令牌。

| OS | 机器级 Service | 用户级 Helper / IPC |
| --- | --- | --- |
| macOS | LaunchDaemon，系统级身份材料放 System Keychain | 每个图形登录会话启动 LaunchAgent；用户范围 Hook 写入 `~/.claude/settings.json`，IPC 用该用户拥有的 Unix domain socket |
| Windows | Windows Service，以受限 service SID 运行 | 登录时由 Task Scheduler 启动该用户进程；用户级配置写入对应 Profile；IPC Named Pipe ACL 限定该用户 SID 与 Service SID |
| Linux | systemd system service | 登录时启动 systemd user service；用户范围 Hook 写入该用户 home；IPC Unix socket 放 `/run/user/<uid>/axivow/` 并设用户 ACL |

安装器只在已登录用户 Helper 内对用户 `settings.json` 执行 JSON AST merge，添加带 `AXIVOW_MANAGED_HOOK` marker 的绝对路径命令；不改项目配置和 managed settings。Mods 注册只针对其官方支持的用户 scope，并由能力报告写明安装位置。Agent service 验证 helper 的 OS 身份与本机 IPC peer credentials，再转发 Backend 策略快照；Hook 本地同步决策使用 Helper 当前缓存，网络不在同步路径内。用户 Helper 在 OS 登录时启动；受支持的无图形/CLI 会话可由签名 Hook bridge 按需启动 Helper。Hook 等待 IPC 有严格本地超时，helper 不可用时按当前策略的 failure mode 返回并记录 coverage gap，不能无限等待或伪报已阻断。无用户登录、helper 启动失败或企业 managed settings 禁止修改时，平台显示该用户的集成未就绪/不支持，不能把机器服务在线等同为 Claude Code Hook 在线。

系统级卸载必须枚举本机已知用户 Profile，并只移除配置 AST 中带 Axivow marker 的 Hook/Mods 引用；读取/写入失败逐用户报 `cleanup_incomplete`，不得删除整个 `settings.json`。各用户未登录也要由授权卸载器清理其用户配置；卸载器最后停止 Helper、Service 并删除机器身份。更新时 Service 与 Helper/Mods 使用同一 release manifest 版本，先暂存所有组件并验证摘要，再切换版本，避免新旧 IPC schema 不匹配。
