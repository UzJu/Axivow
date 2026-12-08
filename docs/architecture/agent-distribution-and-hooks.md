# Agent 分发与 Claude Code 首批 adapter 设计

- 状态：主链路已实现（安装/升级/卸载/OS 探针/Hooks/Mods），Windows 与 Mods 运行时等项待专用 VM 实机验证；当前状态以代码和 [`agent/README.md`](../../agent/README.md) 的当前状态段为准，[`phase-1-implementation-status.md`](phase-1-implementation-status.md) 为 2026-10-31 历史快照，仅作参考
- 调研日期：2026-10-31
- 范围：Endpoint Agent 的系统兼容、安装/升级/卸载、Skill 内容上传和 Claude Code 扩展事件

## 结论摘要

1. 为覆盖尽可能广的 macOS/Windows/Linux 端点，Go 工具链基线选 **Go 1.26.10**。Go 1.27 将 macOS 最低要求提高到 macOS 13；Go 1.26 仍支持 macOS 12。Windows 和 Linux 的 Go 基线分别是 Windows 10/Windows Server 2016、Linux kernel 3.2，但这些是 Go 运行时下限，不是 Axivow Probe 的全功能支持承诺。
2. Agent 对 AI Agent **运行时事件**执行可见字段 DLP；发现 Skill 后由 Agent 将 Skill **完整原文**按平台授权独立上传给检测平台。两条数据路径分开，运行时脱敏不修改 Skill 资产。
3. 本阶段 Skill 内容直接存 PostgreSQL，不部署对象存储。使用独立内容版本表及 `BYTEA`/TOAST，元数据、内容、哈希与扫描状态关联；PostgreSQL 的单字段硬上限为 1 GB，应用需设置并验证更低的可配置上传上限。
4. AIOrion 已注册官方 Settings/command Hook 文档列出的全部 33 种事件，没有漏项。不过当前 Claude Code 官方还有 Mods 函数式扩展 API。`turn.step` 能在每次模型请求发出前介入，因此“全 Hook 覆盖”不能只按这 33 种 Settings Hook 定义。
5. Axivow Agent 同时支持 Go Settings/command Hook adapter 和 JS/TS Mods adapter。按 Claude Code 版本与运行表面逐项检测并启用能力；客户端不支持的事件标记为不可用，其他支持的事件照常工作，不要求先升级客户端。

## 1. Go 与 OS 最大兼容基线

### Go 版本

| Go 线 | macOS 工具链下限 | Windows 工具链下限 | Linux 工具链下限 | 结论 |
| --- | --- | --- | --- | --- |
| Go 1.26.10 | macOS 12 Monterey | Windows 10 / Server 2016 | kernel 3.2（官方明确的通用基线主要为 amd64） | 选定；在受支持且有安全补丁的 Go 线中覆盖更旧的 macOS |
| Go 1.27.3 | macOS 13 Ventura | Windows 10 / Server 2016 | kernel 3.2 | 更新，但放弃 macOS 12 端点覆盖 |

Go 官方每个主版本在出现两个更新主版本前持续获得关键修复。因此 Go 1.26 工具链应在 Go 1.28 发布时进入升级评估；不能为了 OS 覆盖而无限停留在停止安全维护的工具链。Go 1.26.10 是调研日最新补丁，不是永久固定版本；升级到 1.26 后续安全补丁不改变本方案的主版本选择。

### 推荐 OS/架构矩阵

| OS | Go 工具链下限 | 目标架构建议 | 限制 |
| --- | --- | --- | --- |
| macOS | 12 Monterey | `amd64`、`arm64` | Go 1.27 起要求 macOS 13。系统权限/Network Extension/Endpoint Security 等能力可能高于此下限；基础 Agent 不应依赖需额外系统扩展或内核扩展的功能。安装包需 Developer ID 签名并公证。 |
| Windows | Windows 10、Windows Server 2016 | `amd64`、`arm64` | 由传统服务管理器管理 Windows Service；发行安装包需签名。OS Probe API 与管理策略可能进一步抬高具体功能版本要求。 |
| Linux | kernel 3.2（amd64） | 首批正式目标 `amd64`；`arm64` 单列验证后支持 | Linux arm64 的官方最低内核版本在 Go 矩阵中未明确，不能从 amd64 的 3.2 直接推断。`CGO_ENABLED=0` 减少 libc 依赖；WSL 1 不支持。旧内核发行版即使可运行，也不等于仍受厂商安全维护。 |

使用最低指令集目标（amd64 v1、arm64 v8.0），避免因编译优化让旧 CPU 无法启动。优先使用纯 Go 构建；如果后续系统 API 必须使用 cgo，应重新核查各 OS/架构依赖和安装环境。

### 产品支持的表述规则

- `Go toolchain floor` 只表达 Go 二进制运行要求。
- `Axivow supported OS` 必须经过该 OS/架构的安装、服务管理、Agent 注册、Settings Hooks/Mods、Probe 采集、策略执行、升级/回滚和卸载全路径验收。
- 对无法使用某项系统 API 的端点，报告为能力不可用或只观察，不伪装成完整保护。
- 不把已停止安全维护的 OS 版本列为企业正式受支持平台，即使纯 Go 二进制在其上可启动。
- 为最大化 OS 覆盖，基础 Agent 保持用户态实现；如将来要以系统扩展/驱动提供强制网络或文件控制，单独列出 OS 最低版本和管理员授权要求。

## 2. Agent 安装、远程升级和完全卸载

### 安装体验

目标体验是控制台生成一次性或短时有效的组织注册信息，管理员可以：

- **macOS/Linux：**复制一条 `curl` 安装命令。命令下载组织自托管 Control Plane 提供的引导程序；引导程序识别 OS/架构、下载对应已签名包、校验签名/摘要、检查权限与系统版本，然后安装并注册服务。生产脚本需先下载并审阅也应可行，不能要求用户关闭 Gatekeeper、系统代码签名或安全策略。
- **Windows：**下载并运行已签名 MSI/EXE 安装包，使用管理员权限注册 Windows Service；也支持企业软件分发/Microsoft Intune 等方式批量安装。
- 安装后创建可查看的状态和诊断命令；配置只写入 Axivow 自有目录，Claude Code 设置采用有所有权标记的增量合并。
- 注册令牌短时、单次使用并限制组织/用途。不要把长期密钥写入命令行参数、安装日志或 URL 查询串；安装器可交互读取短期令牌，也可由企业软件分发系统安全注入。控制台的一键命令可选择把 15 分钟、单次、单设备的注册码作为 shell 参数以换取免粘贴体验；该码安装后立即失效，仍不得进入 URL、日志或 Agent 自身配置。

`curl | sh` 会直接执行远程脚本，风险高于下载后校验再运行。为了满足“一条命令安装”，引导程序必须固定可信 HTTPS 来源，校验签名元数据和安装包后才提权；界面同时提供逐步下载/校验/执行步骤。Windows 继续使用签名安装包，不要求 PowerShell 执行未校验远程文本。

| OS | 建议首选分发物 | 服务管理 |
| --- | --- | --- |
| macOS | 已签名/公证的 `.pkg`，由官方 bootstrap 命令下载 | `launchd` system daemon |
| Windows | 已签名 MSI；面向部署系统提供静默安装参数 | Windows Service Control Manager |
| Linux | 自托管安装器下载签名包；提供 `.deb`/`.rpm` 及可审阅通用包 | `systemd` service；非 systemd 发行版是否支持需单独列明 |

### macOS 代码签名与 TCC 授权稳定性

macOS 把完全磁盘访问等 TCC 授权绑定到二进制的代码签名指定要求（designated
requirement）。Go 对 darwin/arm64 默认只做 linker ad-hoc 签名，指定要求是
cdhash；每次重新构建都会改变 cdhash，升级替换二进制后已有授权不再匹配，用户
必须手动重新授权。这是探针升级后 FDA 失效的根本原因，与 launchd 重新注册或
配置文件无关。

darwin 制品必须在生成归档前用固定的代码签名身份重签：

- 身份来自 `AXIVOW_CODESIGN_IDENTITY`，可以是 `Developer ID Application`，也可以
  是自托管/离线部署自有的稳定证书；identifier 固定为 `com.axivow.agent`。
- 签名身份可放在专用 keychain 中，通过 `AXIVOW_CODESIGN_KEYCHAIN` 与
  `AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE`（0600）提供；构建脚本先解锁再签名，
  避免 codesign 在构建时弹出交互授权。
- 构建机不是 macOS 时（例如 Linux/ECS 发布机），可用 `rcodesign`
  （apple-codesign，验证基线 0.29.0）完成 Mach-O 签名：设置
  `AXIVOW_CODESIGN_TOOL=rcodesign`、`AXIVOW_CODESIGN_P12_FILE` 与
  `AXIVOW_CODESIGN_P12_PASSWORD_FILE`。它生成与 codesign 一致的证书型指定要求；
  Developer ID 身份走 Apple 时间戳服务，自管证书默认禁用时间戳。rcodesign
  需固定版本并校验发布包 SHA-256，最终仍应在 macOS/VM 上用 Apple 工具或 TCC
  跨升级实测确认。
- rcodesign 0.29.0 只能解密传统 PKCS#12 加密；OpenSSL 3 默认的 AES/PBES2
  导出会报 “incorrect password”。请用 `openssl pkcs12 -export -legacy ...`
  导出 p12。证书必须包含 `Extended Key Usage: Code Signing`，否则 macOS 的
  `codesign --verify` 会报 `Invalid Key Usage for policy`。
- hardened runtime 只对 Developer ID 启用；自管证书不要启用。实测 macOS 27
  上自签名证书 + hardened runtime 的二进制会被执行系统直接 SIGKILL
  （`codesign --verify` 通过但进程无法启动），脚本已按身份前缀区分。
- 自管证书方案：生成一张长期有效的**单证书自签名**代码签名证书（RSA 3072、
  EKU codeSigning、basicConstraints CA:false），用单证书 p12 在 ECS 上经
  rcodesign 签名。其指定要求为 `identifier "com.axivow.agent" and
  certificate root = H"<证书哈希>"`，与二进制内容无关。证书有效期需覆盖部署
  周期；到期或私钥泄露只能换新证书，届时所有端点必须重新授权一次。
- rcodesign 0.29.0 实测不能正确处理包含 CA 证书链的 p12（会产出 CMS 校验失败
  的签名），因此“内部 CA + 叶子轮换”目前不可用；如需避免换证重新授权，需要
  macOS codesign 签名机或后续版本另行验证。
- 重签后的指定要求由证书/团队与 identifier 决定，与二进制内容无关；同一身份
  签名的后续版本升级后，已授予的 TCC 权限继续有效。
- `scripts/package-agent.sh` 会执行 `codesign --verify --strict`，并检查指定要求
  不是 cdhash；发布流水线产出 ad-hoc 构建应视为发布缺陷。运维可用
  `codesign -d -r- /opt/axivow/axivow-agent` 核对。
- macOS 27 上禁止原地覆盖已签名可执行文件（同一 inode）：实测先用 `cp`
  覆盖再启动，进程会以 `OS_REASON_CODESIGNING` 被 SIGKILL。升级必须写入
  临时文件后用 `mv` 原子替换；Agent 自更新与安装脚本已按此实现。
- 从 ad-hoc 构建迁移到稳定身份签名时，已授权条目需要用户重新授权一次；之后的
  升级不再需要。Developer ID 身份配合 hardened runtime/时间戳为后续公证做准备；
  签名私钥必须与构建和自托管运行环境分离。

### 多用户批量安装（桌管无人值守）

桌管通常以 root/LocalSystem 无人值守执行，没有 `SUDO_USER`，也不能依赖员工手动运行 `install`。Agent 提供 `install --all-users --config <机器配置>` 作为机器服务入口：

- 遍历 `app.DiscoveryHomes` 的真实用户 home，跳过 symlink home 与未检测到产品的用户；Claude Code 通过 `PresenceChecker` 只在已安装/已使用该产品的用户 home 创建接入，不给不使用产品的员工生成 `~/.claude`。机器服务账户（root / SYSTEM 等）自身的 home 显式跳过；按进程身份识别（Unix `euid==0`、Windows 进程令牌 SID），不按 home 属主，因为 Windows 普通用户目录属主也可能是 SYSTEM。机器级 CLI 安装会让服务账户 home 也通过 presence 检查，但它没有交互会话，注册 per-user helper 必然失败。
- 每个用户生成独立的 `~/.axivow/agent.yaml`、spool 和 helper 状态；Hook 命令的 `--config` 指向该用户配置，不写机器凭证。root/SYSTEM 写入的用户文件在 Unix 上 chown、Windows 上补 DACL 给 home 属主。
- 每个已安装用户注册 per-user helper：macOS LaunchAgent、Linux systemd user unit、Windows `AxivowAgentHelper-<SID>` 交互式计划任务（`InteractiveToken`，不需要保存其他用户密码）。helper 以 `~/.axivow/helper.lock` 单实例互斥（Unix `flock`、Windows `LockFileEx`），计划任务与手动启动重复拉起时后启动进程退出 0。
- `integrations.install_all_users`（默认 false，安装器新装写 true）开启周期修复；`integrations.user_repair_interval_seconds`（默认 300）控制间隔。macOS/Windows 由机器服务子进程执行；Linux 因主服务 `ProtectHome=read-only`，由独立 `axivow-agent-users.timer/service` 执行，主服务权限不扩大。
- 修复 pass 只重装 Axivow 自有 Hook/helper/配置，不覆盖用户其他 Hook；缺失或失败以 `AxivowCoverageGap` 上报，事件 detail 只含产品、阶段与 home 哈希。
- 完整 per-user 能力上报（proto/Backend/Console）尚未落地；当前 Agent 对多个 home 按最差状态聚合并写明 N/M 用户已安装，不把单个用户的成功当成全部覆盖。WSL、容器、以及服务账户无法看到的 `CLAUDE_CONFIG_DIR` 自定义位置不在覆盖范围。

### 远程升级

远程升级由 Control Plane 策略控制、Agent 本机执行，不能把“收到升级命令”误报为“升级成功”：

1. 管理员选择目标版本、发布通道/设备组、升级时段和回滚策略；提供灰度、暂停、固定版本和升级审计。
2. Agent 拉取签名的版本清单与适配当前 OS/架构的安装包；先校验发布者签名、哈希、版本、目标平台和最低允许版本，再下载到暂存区。
3. 由独立、最小权限的 updater 完成服务停启和原子替换，保留一个已验证回退版本；重启后执行健康检查。
4. 健康检查成功才提交升级并报告版本；失败自动恢复上一个已知可用版本，报告失败阶段与结果。
5. 自托管/离线企业环境通过其 Control Plane 托管已签名更新包；不要求端点访问 Axivow 公网更新服务。

计划级灰度（波次、失败率阈值、时间窗口、暂停/中止、计划级回滚）的操作入口、只读核查
SQL 与演练清单见 [`docs/operations/agent-rollout.md`](../operations/agent-rollout.md)。

签名密钥应与构建和自托管运行环境分离，支持密钥轮换、过期/撤销处理和防降级版本检查。更新内容必须经过企业批准的发布流程；自托管环境可以控制发布时机，但不能因本地可配置就跳过包签名校验。

### 完全卸载

卸载要清理 Axivow 自己安装或生成的所有**本机**项目，并向平台报告卸载/撤销状态：

- 停止并删除 `launchd`/Windows Service/`systemd` 注册和安装的 updater。
- 删除 Agent 二进制、版本回退目录、配置、设备凭证/密钥、本地事件队列、缓存、诊断日志、临时文件和安装器创建的快捷方式/注册表项。
- 从 Agent 实际修改过的 Claude Code 设置范围中只移除带 Axivow 所有权标识的 Hook/Mod 配置；保留用户其他 Hook、Skills、MCP、Settings 和项目文件，不删除整个 `.claude` 目录。
- 删除只属于 Axivow 的设置备份和状态文件；不得用过期备份覆盖用户在安装后所做的更改。
- 卸载前或卸载时吊销本机 Agent 凭证，清理成功后向平台回报清理结果；平台按组织审计/保留策略保存历史设备和安全事件记录。
- 对 OS 不能由普通卸载程序撤销的授权（例如 MDM 下发配置或需要用户确认的系统授权）必须在安装前明确告知，并提供可验证的撤销/移除步骤；因此基础 Probe 应避免引入这些永久权限依赖。

“完全卸载”定义为：卸载器创建/管理的本机文件、服务、凭证和 Hook 集成全部移除；不删除用户原有数据，不删除 Control Plane 上依法/按企业策略保留的审计记录，也不承诺抹除系统自身安全审计、备份软件或终端管理软件复制的数据。

## 3. Skill 全量上传与运行时 DLP 的数据边界

```text
端点 Skill 发现 ──授权的资产采集/上传──> Skill 内容版本表（PostgreSQL）──> 静态/AI/沙箱检测

Claude Code Hook / OS Probe ──运行时事件 DLP──> 本机事件缓冲 ──> Runtime Event/Trace 表
```

- Skill 上传发送文件完整内容和原始哈希，供完整性追踪与平台扫描。上传前可做类型/体积/访问许可检查，但不能用运行时 DLP 规则替换、截断或静默脱敏内容。
- DLP 指 AI Agent 运行期间可见的用户提示、工具参数/结果、返回文本等 Hook/Probe 事件字段；按字段和接入路径尽力检测/脱敏，无法观察处标为未检查。经过 Gateway 的流量由 Gateway 进行完整模型请求/响应 DLP。
- 敏感数据识别规则由平台策略的 `spec.detectors` 下发（控制台「安全防护 → 敏感信息防护」配置，Backend 版本化保存并签名分发）：同一 `category` 覆盖 Agent 内置规则，`enabled: false` 关闭内置分类。Agent 二进制内的同名规则只是未收到策略时的兜底，不再拥有最终话语权；两端对分类名与正则的一致性由契约测试守护。
- 命中元数据写入 `normalized_fields._axivow_dlp`：`categories`、字段级 `detections`（字段路径、分类、次数）、`scrubbed` 与 `applied`。控制台据此展示命中字段和脱敏后的上下文片段。默认原始值在端点被不可逆替换，事件流不保留可还原明文；命中原文样本默认采集：未下发平台敏感策略时 Agent 用内置规则集并按产品默认保存每个“字段 + 分类”的首个原文样本（最多 512 字节），已发布策略显式 `captureOriginal: false` 且带检测器时以策略为准。样本随事件上报，控制台必须凭 `dlp:reveal` 权限经专用接口读取，并记录审计。宽泛规则必须排除日期、时间戳等常见误报（例如 `pii.phone` 不得匹配 `2026-10-31`）。
- Skill 原文是受控资产：单独进行上传授权、访问审计、加密、保留期和删除控制。检测结果引用内容哈希和版本，安全分析人员按角色访问原文。

### 数据库存储方式比较

| 方式 | 适用性 | 取舍 |
| --- | --- | --- |
| 独立表 `BYTEA`/TOAST（建议） | Skill 包预期小于 1 GB，内容与版本/租户/扫描记录绑定 | TOAST 自动处理页外存储，事务和普通行授权自然；数据库备份会包含内容。整字段读写会处理整份内容，不能把接近 1 GB 当成常规上传规模。 |
| PostgreSQL Large Objects | 单个内容超过 `BYTEA` 上限，或必须随机读取/写入大对象局部区间时再评估 | 支持流式访问、最高 4 TB，但使用单独 OID 和 Large Object API；需明确权限、事务、孤儿对象清理和备份恢复。对常见 Skill 文件集合增加复杂度。 |
| 外置对象存储 | 内容量或 PostgreSQL 备份/恢复指标证明数据库内存储不合适时再评估 | 需要独立服务/凭证/备份和跨存储一致性；本阶段不要求部署额外存储服务。 |

因此本阶段推荐 `BYTEA`/TOAST，限定单包体积，并让上传可重试/可恢复；若实际内容逼近应用上限或数据库备份窗口不满足要求，再用容量数据决定是否转 Large Objects 或外置存储。

## 4. Claude Code Hook 覆盖核查

### Settings/command Hooks：33 类，AIOrion 无遗漏

将 AIOrion `managedEvents`、测试 `TestAllDocumentedHookEventsAreRegistered` 与调研日 Claude Code 官方 Hook Reference 对照，名称一一匹配：

| 生命周期分组 | 官方事件 |
| --- | --- |
| 会话/初始化 | `SessionStart`、`Setup`、`SessionEnd` |
| Prompt/指令/展示 | `InstructionsLoaded`、`UserPromptSubmit`、`UserPromptExpansion`、`MessageDisplay` |
| 工具与权限 | `PreToolUse`、`PermissionRequest`、`PostToolUse`、`PostToolUseFailure`、`PostToolBatch`、`PermissionDenied` |
| 子 Agent/任务/回合 | `SubagentStart`、`SubagentStop`、`TaskCreated`、`TaskCompleted`、`Stop`、`StopFailure`、`TeammateIdle` |
| 配置/工作区/文件 | `ConfigChange`、`CwdChanged`、`DirectoryAdded`、`FileChanged`、`WorktreeCreate`、`WorktreeRemove` |
| 上下文/模型/MCP | `Notification`、`PreCompact`、`PostCompact`、`PreModelSwitch`、`PostModelSwitch`、`Elicitation`、`ElicitationResult` |

这里的“无遗漏”是事件名称注册层面的对齐。每类事件的数据字段、matcher、事件版本、同步/异步、输出 schema 和真实控制能力不同。需保留原始 JSON/未知字段并逐事件做版本能力表；无阻断决策的事件只观察，不能宣称可拦截。`PostToolUse`、`MessageDisplay` 等发生在动作之后，不能当作工具执行前门禁。

### Claude Code Mods：Agent 必须支持的函数式 Hook 系统

官方 Mods 是 Claude Code Plugin 的 JavaScript/TypeScript 函数式扩展，与 `settings.json` 里的 command Hooks 并行存在。插件必须按官方布局提供 `.claude-plugin/plugin.json`、`hooks/hooks.json`（`"modules": ["./register.js"]`）和导出 `register(on, options)` 的 hooks module；根目录 `plugin.json`、`main` 字段或自定义 `marker` 顶层字段不会被 Claude Code 识别。

**自动加载位置：** Axivow 安装到 `~/.claude/skills/axivow-mods/`。含 `.claude-plugin/plugin.json` 的 `~/.claude/skills/<name>/` 或项目 `.claude/skills/<name>/` 目录会被 Claude Code 作为 skills-dir 插件加载（origin 为 `@skills-dir`），不需要 `--plugin-dir`、`CLAUDE_CODE_PLUGIN_DIRS` 或 marketplace；`~/.claude/plugins/` 不会被扫描。依据：[Plugin loading reference](https://code.claude.com/docs/en/plugins/loading#find-where-a-plugin-came-from)、[Create a mod](https://code.claude.com/docs/en/plugins/mods/create)。管理员可用 `strictPluginOnlyCustomization`、`strictKnownMarketplaces` 或 `blockedMarketplaces` 跳过 skills-dir 插件，此时安装状态必须报告不可用，不能宣称已接入。

**最低版本：** Mods 需要终端/CLI `2.1.287+`、Desktop `2.1.286+`；VS Code 扩展保守取 `2.1.299+`。安装器按已安装表面选择门槛：Hook 进程内已识别为 Desktop/VS Code 时优先该运行表面，否则按 CLI → Desktop → VS Code 选择；版本也按表面读取（CLI 执行 `claude --version`，Desktop 读内置引擎目录，VS Code 读扩展 `package.json`）。Desktop 应用 bundle 的 Info.plist 版本只是桌面应用版本，记录为 `app_version`，不用于 Mods 门槛。版本未探测到、无法解析或低于门槛时返回 `unsupported`，不安装、不静默降级为“已可用”，并把结果写入 `<axivow-state-dir>/mods-install.json`（0600）。Hook 安装不因 Mods 失败而中断。

### Claude Desktop 采集与能力归属

Claude Desktop 的 Code 会话使用同一份 `~/.claude/settings.json`，因此 Axivow 的 Settings Hooks 对所有表面共享；Hook 进程按 `CLAUDE_CODE_ENTRYPOINT` 标记实际运行表面。为避免把“已安装”误报成“已验证”，能力按已检测到的安装表面分别上报：

- **安装版本：** Desktop 的 Claude Code 引擎位于 `<support>/claude-code/<version>/<hash>/`（macOS 为 `~/Library/Application Support/Claude[-3p]/claude-code`），只有找到对应可执行文件才采信版本；`/Applications/Claude.app` 的 Info.plist 版本作为 `app_version` 单独记录。
- **MCP：** 除 `~/.claude.json` 与项目 `.mcp.json` 外，发现层还解析 Claude Desktop 的 `claude_desktop_config.json`（macOS `~/Library/Application Support/Claude/`、Windows `%APPDATA%\Claude\`、Linux `~/.config/Claude/`），来源范围标记为 `desktop-mcp`，MCP 的 env/header 值仍只记录键名与存在性。
- **能力：** CLI、Desktop、VS Code 各自上报 `hook:<event>` 能力与表面版本；共享 settings 中未安装的 Hook 仍报告 unknown。Mods 能力只归到 `mods-install.json` 记录的安装表面，其他表面不继承其状态。
- **未覆盖：** Claude Desktop 的 3p 网关配置（`Claude-3p/configLibrary/`）与 CC Switch 的 `claude-desktop` 路由尚未纳入模型端点归属；Desktop Hook 的逐事件行为仍需专用 VM 实机验证。

官方 Mods 参考涵盖：

- 工具：`tool.call`、`tool.check`、`tool.describe`。
- Prompt：`prompt.submit`、`prompt.fill`、`prompt.suggest`、`prompt.edit`、`prompt.autocomplete`、`prompt.compose`、`prompt.section`、`prompt.context`、`prompt.attachment`、`prompt.mention`、`skill.prompt`、`attribution.text`。
- 命令/设置：`command.run`、`command.describe`、`config.set`、`config.describe`、`settings.read`。
- 模型/回合：`turn.start`、`turn.step`、`turn.complete`。`turn.step` 是经典 Settings Hook 没有的逐模型请求生命周期点。官方事件输入直接提供 turn/step/model/effort/messageCount 等元数据，不是原始 HTTP/API 请求体；Mods API 另有 `$.session.messages()`、prompt 相关事件和逐块模型响应流。逐请求检查、响应观察和部分内容控制因此成为可能，但官方类型定义没有据此承诺完整 wire payload、所有系统提示/附件或每种模型提供方内容均可见。不得把 `turn.step` 直接等同于 Gateway 的完整流量 DLP，须实测内容覆盖和重写控制边界。
- Session：`session.start`、`session.end`、`session.compact`、`session.receive`、`session.send`、`session.append`、`session.attach`、`session.detach`、`session.measure`。
- Agent：`agent.offer`、`agent.spawn`。
- UI：`ui.render`、`ui.resolve`、`ui.press`、`ui.input`、`ui.select`、`ui.focus`、`ui.scroll`、`ui.close`、`ui.message`、`ui.fault` 等。
- Mods 管理及遥测：`plugin.register`、`engine.create`、`telemetry.log`、`telemetry.mark`。Mods API 本身的方法调用也能成为事件。
- 通过 `classic.<Event>` 可从 Mod 订阅上述经典 33 类事件。

## 通用 Agent 接入与 Claude Code 首批双适配器设计

Axivow Agent 面向多种 AI Agent，通过 `agent/internal/adapter/` 中的产品无关契约隔离发现、能力协商、Session/事件标准化和策略调用。Claude Code 是首批 adapter；Codex CLI 与 Hermes Agent 同样按多产品接入，OpenClaw 等后续适配不能改变通用核心。Claude Code 内部的 Go Settings/command Hook adapter 与 JS/TS Mods adapter 是同一个产品集成的两条入口，不是二选一。经典 33 类 Settings Hook 默认由 Go 可执行文件响应；Mods adapter 作为 Claude Code 插件内的 ES module 运行，默认注册 107 个官方 Mods 事件与 Mods API 方法事件（工具、Prompt、命令/配置、turn、session、subagent、UI、其他 mod、telemetry，以及 59 个 API 方法事件，包括 `fs.*`、`store.*`、`env.*`、`state.*`、`clock.*`、`command.*`、`config.list`、`tool.*`、`agent.*`、`model.*`、`session.*`、`turn.abort`、`prompt.read`、`ui.*`、`mcp.call`/`mcp.connect`、`audio.*`）。`classic.<Event>` 共 33 个，仅在 `userConfig.classicFallback=true` 时注册，默认 `false`，避免同一个客户端事件在两条入口重复订阅。3 个名称保留 planned、不注册空 handler：`ui.ask` 未在官方类型中声明为可订阅事件，`plugin.name`、`plugin.root` 是属性而非方法/事件。两条入口映射到统一事件信封和策略决策接口，信封保留 `sessionId + sourceAdapter + sourceEvent + nativeEventId/sequence`，不能把来源或原始 schema 静默丢弃。

**Agent 内部职责：**

| 组件 | 职责 |
| --- | --- |
| `agent/internal/adapter/claudecode/` | 发现 Claude Code 安装和运行表面；解析版本/配置；维护事件能力表和 adapter 选择表；协调 Settings 与 Mods 安装状态；关联 Session 和 Agent 实例。 |
| Go Settings Hook handler | 接收命令 Hook stdin JSON；执行版本兼容解码、快速本地策略检查和结果编码；转入统一运行时事件管线。 |
| `agent/mods/claude-code/` | 官方布局的 JS/TS 插件源码与 manifest：`.claude-plugin/plugin.json`、`hooks/hooks.json`、`hooks/register.js`、TypeScript 源与 Axivow 打包元数据。只负责事件字段映射、会话上下文和提交结果；不保存策略、不持久化企业事件、不直接访问 Backend。 |
| Go Mods bridge | Agent 启动时暴露本机最小权限 IPC、认证 Mods adapter，并将观察事件写入同一有界 spool。IPC 只绑定 loopback 的系统分配端口（`127.0.0.1:0`），实际地址与每次启动轮换的 capability 写入 0600 state 文件；插件在 `session.start` 与 401 时重读。`Server.Stats()` 暴露 accepted、各类 rejected 与 queue-full 计数，供健康检查和日志采样；body 上限保持 1 MiB。 |
| Capability registry | 以 Claude Code 版本、产品表面、实际 Mods 类型/事件表和逐事件探测结果形成设备能力快照；记录 supported/unsupported/unknown、字段、控制语义和 adapter 版本。 |

**本地协议至少定义四类消息：**`AdapterHello`（客户端版本、运行表面、adapter 版本、已注册事件清单）；`RuntimeEvent`（事件 ID/序号、Session/Agent/工具关联 ID、来源 adapter/事件名、schema 版本、可见字段）；`PolicyDecision`（allow/deny/rewrite/observe、策略版本、原因码、变换字段）；`AdapterHealth`（Hook 注册、自检、超时、错误和覆盖缺口）。大内容先按 Agent 事件数据边界截断/过滤，回报明确的截断和未检查标志；事件不得带平台长期凭证。Settings 与 Mods 重复表达同一经典事件时以 adapter 选择表保证只启用一个主入口。

Mods 的 `turn.step` 是 async generator，adapter 需要按 Claude 定义的 iterator 契约在模型请求前执行策略，并保持响应块顺序及取消语义；不得把它降格成普通一次性回调。对 SDK/接口不能安全同步返回决策的事件只作观察，并将阻断能力报告为不支持。模型请求/响应实际字段以对应客户端类型定义和端到端实测为准。

Mods runtime 不等于在端点安装 Node.js。随 Agent 发布经审查的 JS/TS 插件制品及来源/哈希，安装时按 Claude Code 支持的插件配置方式登记；运行在 Claude Code 自带的受限环境。更新时 adapter 与 Go Agent 同批签名发布，可在能力兼容矩阵允许时独立灰度；卸载时只移除 Axivow 自己注册的插件/Hook。Agent 仍是设备身份、策略缓存、决策、事件 DLP、缓冲、传输、升级和审计的唯一权威。

Mods 提供 `$.http.fetch` 和 `$.process.run` 等受限 API，但官方没有定义 Axivow Agent IPC 协议。桥接按表面统一走 `$.http.fetch` 到 Agent 仅绑定 loopback 的系统分配端口；`$.process.run` 是 CLI-only，可作为 CLI 本地调用 Agent 子命令的回退，不得把它当成 Desktop/VS Code 通用通道。Agent 每次启动生成新 capability 并把实际 URL/capability 写入 0600 state 文件，插件在 `session.start` 与收到 401 时用 `$.fs.read` 重读；不使用固定端口或长期 capability。管理员策略可以禁用 Mods 的 HTTP/文件系统 API，因此不能假设 loopback 与 state 读取必然可用；需验证权限提示、API policy、端口绑定、凭据引导、消息体/时延、并行 Session 隔离、Agent 重启恢复和失败行为后锁定 IPC。没有可用安全 IPC 时，该版本上 Mods 报告“已发现但桥接不可用”，不伪称已接入；Go Settings Hooks 和其他可用能力继续工作。事件与决策不经公网转发。

- **模型地址阻断提示**：已发布的 egress 阻断规则命中会话当前模型地址（`ANTHROPIC_BASE_URL`，缺省 `api.anthropic.com`）时，Claude Code Go Hook 在 `UserPromptSubmit` 放行本次提问并输出 `systemMessage`，按策略实际启用的执行层如实提示：启用 IP 规则或本地代理层时使用策略配置的拦截文案；只启用 DNS/hosts 层时说明使用代理或自定义 DNS 的客户端仍可能访问；未启用任何作用于模型请求的执行层时明确告知请求不会被拦截。提示不改变提问决策；实际执行与证据仍按 egress 各层单独上报。

**逐项能力协商：**Agent 扫描 CLI/Desktop/VS Code 安装，读取客户端版本、该客户端生成/携带的 Mods 类型定义及插件校验结果。Agent 的能力目录必须覆盖 Mods reference 中列出的全部 Mods 事件、`classic.<Event>` 和 Mods API 方法事件；当前插件默认注册 107 个观察事件，`classic.<Event>` 33 个仅在 `classicFallback` 启用时注册，其余 3 个名称（`ui.ask` 等非可订阅方法和 `plugin.name`/`plugin.root` 属性）列在 planned，不得注册空 handler，也不得把 planned 事件报告为 supported。API 方法事件只上报脱敏元数据（路径、去掉 query/fragment 的 URL、方法、大小、header 名称），不采集 body、header 值、env 或 prompt 原文；用模块级 re-entry 守卫、`next.origin` 和 bridge URL/state 路径跳过自身调用，并按事件 1 秒节流/合并（下一次上报带 `coalesced`）。UI 事件始终 `return next(e)` 委托，不伪造元素树。按实际注册/自检状态报告事件、字段、可观察能力、可修改能力和可阻断语义；官方参考版本仅作能力快照。旧客户端能用哪些事件就接入哪些；新版本新增事件在兼容目录更新后开启；单个事件失败不能关闭其余事件。会话启动和定期检查刷新能力快照。

调研时本机 Claude Code 为 2.1.287；官方当前 Mods Reference 的清单注明 CLI/Desktop 文档版本 2.1.290、VS Code 扩展 2.1.299。安装门槛按官方 Mods 要求执行：终端/CLI `2.1.287+`、Desktop `2.1.286+`，VS Code 扩展保守取 `2.1.299+`；版本未知或低于门槛时安装器报告 `unsupported` 且不写入插件。基础事件（turn/session/tool/prompt）已在虚拟机实机触发并到达后端；其余新增事件与 API 方法事件尚未实机验证，能力报告仍须逐项标记 unknown/planned。能力目录应逐事件记录首次已知版本/表面、schema、同步/生成器语义、返回控制类型和 Mods API 依赖；设备上实际探测到的子集可用，缺项明确标记 unsupported/unknown。

Mods hook 有执行预算、API/schema 变化和 early access 风险；桥接调用不能访问 Backend 或执行长任务。同步决策需在 Claude Code 给出的剩余预算内完成，事件观察采取有界写入/异步上传。超时、异常、Agent 离线、被其他 Mod 覆盖/短路、版本字段缺失、插件禁用等都进入覆盖状态和诊断事件；是否 fail-open/fail-closed 由事件控制语义与平台策略明确配置，禁止统一伪报为成功阻断。DLP 仅承诺所取到且可改写的事件字段；Mods `turn.step` 虽在模型请求前触发，也不能据此声称取得线上原始 HTTP 请求体或完整 Gateway 等价检查。


## 5. 待实现验证的验收点

- 三平台 Go 工具链、主架构和系统下限的 CI 交叉构建与真机验收；OS Probe 的采集和阻断能力按平台逐项验证。
- 一条命令引导安装：从自托管平台取包、组织绑定、签名校验、权限升级、服务注册和注册成功均可观察。
- 远程升级支持灰度、暂停、签名校验、设备断网重试、崩溃恢复、失败回滚和平台侧结果状态。
- 完全卸载移除安装器拥有的服务、程序、配置、凭证、spool/log/cache、Claude Settings Hooks/Mods 插件；测试中确认不存在自有文件残留，也不会移除无关配置。
- Skill 上传的字节哈希与端点原始内容一致；运行时 DLP 只修改其定义范围内的事件字段；大包限制、上传续传和数据库备份恢复有明确结果。
- 对经典 33 个 Hook 事件及官方 Mods 事件/API 建立逐版本、逐 CLI/Desktop/VS Code 表面的能力清单；对客户端支持子集逐项验收安装、事件触发、决策和失败语义，不支持项显示不可用并保持其余项运行。

## 6. 多产品接入（Codex 与 Hermes 首期）

同一终端可以同时安装多个 AI Agent 产品，产品是资产、能力、策略和覆盖度的一等维度。首期在 Claude Code 之外接入 OpenAI Codex CLI（产品 ID `codex`）和 Hermes Agent（产品 ID `hermes`）；随后接入 Cursor，产品 ID 为 `cursor`，其 hook 契约见 [`cursor-adapter-hooks.md`](cursor-adapter-hooks.md)。

- **装配**：Agent 通过 `integration.Registry` 加载所有已知 adapter，按“产品 × home”分别执行发现并各自发送 `AssetSnapshot`；快照携带 `agent_product`，Backend 只在同一产品内做 complete 快照墓碑，避免一个产品的完整扫描删除另一个产品的观测。
- **资产身份**：Claude Code 现有 asset ID 保持不变；Codex 的 `source_scope` 使用 `codex-` 前缀、`source_key` 使用 `codex:` 前缀。跨工具共享的 `~/.agents/skills`、`AGENTS.md` 按各产品分别记录，不强行合并为同一资产；归属只认显式 `agent_product`，无产品标记的观测进入“未归属”，不按数量推断。
- **能力与策略**：能力报告按 `(产品, 表面)` 合并，不再整体覆盖；策略 `spec.scope.products` 真正参与决策，事件目录与同步控制点按产品注册。
- **Codex 采集面（P0，只读）**：CLI 安装与版本；`$CODEX_HOME/config.toml` 的 `mcp_servers`、`model_providers`（只记 base_url 与变量名）、plugins 启停与 hooks 存在性；`~/.agents/skills`、`$CODEX_HOME/skills`、项目 `.agents/skills` 的 `SKILL.md`；`AGENTS.md`/`AGENTS.override.md`；legacy `prompts/*.md`。凭证值、`auth.json`、sessions、history 不读取。
- **边界**：Codex hooks 运行时采集与阻断契约、P0 范围见 [`codex-adapter-hooks.md`](codex-adapter-hooks.md)。P0 只注册官方 12 个事件：`PreToolUse`、`PermissionRequest`、`UserPromptSubmit` 为同步控制点，`PreToolUse` 支持 `allow`+`updatedInput` 改写输入，其余事件仅 Observe；未文档化的 `PreModelRequest`/`PostModelRequest` 不注册，只出现在能力表并标 `unknown`。plugins 仅解析启停，不扫描插件缓存 manifest；Desktop/IDE 安装表面证据不足时标 unknown。
- **依赖**：Codex 配置为 TOML，新增 `github.com/BurntSushi/toml`（纯 Go、BSD-2-Clause）只读解析；不改变其他配置的 YAML 约定。
- **Cursor 接入（P0，beta）**：产品 ID 为 `cursor`，运行时采集、阻断与安装契约见 [`cursor-adapter-hooks.md`](cursor-adapter-hooks.md)。只注册官方 21 个 camelCase 事件；7 个同步控制点（`preToolUse`、`subagentStart`、`beforeShellExecution`、`beforeMCPExecution`、`beforeReadFile`、`beforeTabFileRead`、`beforeSubmitPrompt`）中，前 6 个权限类只输出 `deny`（`preToolUse` 额外支持 `permission:"allow"` + `updated_input` 改写），`beforeSubmitPrompt` 使用 `continue:false`，其余 14 个事件仅 Observe。安装同时覆盖项目级 `<workspace>/.cursor/hooks.json` 与用户级 `~/.cursor/hooks.json`；企业/Team 来源只检测报告，不写入。Cursor Hooks 仍为 beta，且不保证事件交付、重试或去重：没有收到事件不得解释为没有发生。项目级 hooks 仅在工作区受信时加载，能力表必须上报 `hook:workspace_trust`，未受信工作区不得宣称项目级 hooks 生效。三方导入默认开启，Claude Code hook handler 需按 stdin 形状拒绝 Cursor 事件，避免同一事件重复执行。版本门槛 `3.0.0`，低于门槛不写 `hooks.json`。
- **Hermes 采集面（首期，shell hooks）**：运行时通过 `~/.hermes/config.yaml`（路径解析依据 v0.20.5 `hermes_constants.py:53-119`；`HERMES_HOME` 可重定向）的 `hooks:` 接入 shell hooks，只注册 11 个事件：`pre_tool_call`、`post_tool_call`、`pre_llm_call`、`post_llm_call`、`on_session_start`、`on_session_end`、`on_session_finalize`、`on_session_reset`、`subagent_start`、`subagent_stop`、`pre_verify`。只读资产发现已由 `agent/internal/discovery/hermes` 实现：扫描 `~/.hermes/skills`、`optional-skills`、Plugins、Hooks、`cron/jobs.json`，并只解析 config.yaml 中 `mcp_servers` 的服务器键名（不读取 server 定义或任何值）；`auth.json`、`.env`、`SOUL.md`、会话 transcript 与任何凭证值不读取。
- **Hermes 控制点**：只有 `pre_tool_call` 同步可阻断/改写（`{"action":"block"}` 或 `{"action":"modify","args":...}`），其余 10 个事件仅 Observe；`pre_llm_call` 不注入 context。能力按版本（最低 0.20.5，向上按增量兼容）、consent 与重启状态上报；v0.20.5 的 Desktop/TUI/ACP 未注册 shell hooks，标 `unsupported`，不以 CLI 能力代替。`integrations.hermes.enabled` 默认 false（显式 opt-in）；在 Backend Hermes 事件目录与会话支持（Task 9）落地前不得默认开启。
- **Hermes 边界与安装**：事件目录、stdin/`extra` 字段、输出契约、exit 2、超时与 `fail_closed`、consent、版本与表面见 [`hermes-adapter-hooks.md`](hermes-adapter-hooks.md)。Axivow 只读 `~/.hermes/shell-hooks-allowlist.json` 与 `hooks_auto_accept`，绝不写入；安装器只增量管理带 `--managed-by axivow` 的条目，保留用户 hook、`hooks.outbound`、注释、顺序与未知键。
- **Hermes 依赖**：配置为 YAML，复用现有 `go.yaml.in/yaml/v3` 的 Node 级读写，不新增依赖。

### Cline（文件式 hook）

在 Codex 之后接入 Cline，产品 ID 为 `cline`。首批只接 **文件式 hook**（目录 + 文件名注册可执行脚本），不接 SDK 进程内插件 `AgentPlugin.hooks`；JetBrains 与 Desktop 只做发现，实测前能力标 `unknown`。

- **装配与资产**：与 Codex 使用同一 `integration.Registry`，按“产品 × home”发现并发送带 `agent_product = "cline"` 的 `AssetSnapshot`；`source_scope` 使用 `cline-` 前缀、`source_key` 使用 `cline:` 前缀。发现范围：扩展 / CLI / JetBrains / Desktop 安装与版本证据、规则文件、hooks 清单、MCP 配置存在性；不读取 `secrets.json`、`providers.json`、remote-config 中的密钥。
- **事件与同步点**：4.1.26 实际接线 6 个事件，注册 `TaskStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`TaskComplete`、`TaskCancel`；只有前三者作为同步控制点，`TaskStart` 同时作为 run 边界。`TaskResume`、`Notification`、`PreCompact` 声明但未接线，不注册，能力表标 `unknown`。
- **fail-open**：Cline 只在 hook 显式输出 `{"cancel":true}` 时阻断；非零退出、非法 JSON、超时、`hooksEnabled=false` 都视为“未执行”，能力表必须是 `unknown`/`unsupported` + 原因，不能当作安全通过。`PostToolUse` 的 `cancel` 只能事后终止整轮，不用于 DLP 改写。
- **不可改写**：文件式 hook 的 stdin 协议没有改写入参能力，也没有 `overrideInput`；Axivow 不登记 Cline 可改写点，未限定 `scope.products` 的 block+redact 策略继续可解析，Cline 运行时降级为 `would_redact` / `not_applied`。
- **安装载体**：默认写全局 `<Documents>/Cline/Hooks/<HookName>`（Unix 无扩展名、`0755`、shebang；Windows `<HookName>.ps1`）；`install_scope: workspace` 时才写 `<workspace>/.clinerules/hooks/`。脚本是调用 `axivow-agent hook --agent cline` 的薄壳，第 2 行带 `# axivow-managed-hook: cline/v1` 所有权标记，不含密钥。默认不修改用户 `hooksEnabled`。
- **供应链风险**：项目级 `.clinerules/hooks/` 是仓库内可提交目录，Cline 自动发现并执行脚本，继承用户完整权限、无沙箱；发现阶段只把它作为可执行资产标记（只读、不执行），供 AI BOM / 审计使用。
- **边界**：完整契约（版本门槛、stdin 字段、输出 schema、限额、多目录并行合并、表面推断）见 [`cline-adapter-hooks.md`](cline-adapter-hooks.md)。

## 7. 多产品接入（Kilo Code）

在 Claude Code、Codex 之外接入 Kilo Code，产品 ID 为 `kilocode`，生命周期为 `preview`。完整契约见 [`kilocode-adapter-hooks.md`](kilocode-adapter-hooks.md)。

- **交互模型**：Kilo 没有 shell-command/HTTP/MCP-tool/prompt hook；扩展点是进程内 JS/TS 插件。Axivow 只安装全局薄插件 `~/.config/kilo/plugin/axivow.js`（Windows 实际路径未验证，可由 YAML `plugin_dir` 覆盖），不改 Kilo 配置、不写项目目录。
- **能力边界**：唯一同步控制点是 `tool.execute.before`（只覆盖经过工具流水线的调用）；`tool.execute.after` 只能改写结果、不能阻止副作用；`chat.message`、`command.execute.before` 只观察；`event` 是 fire-and-forget、同 directory、不保证完整。`permission.ask` 在 7.3.0 起运行时无触发点，标 `unsupported`；fail-closed、用户 `!`、skill 模板 shell、PTY、prompt 附件读取和 Kilo 外部 MCP 客户端均为覆盖盲区。
- **诚实能力**：插件加载失败、`KILO_PURE`、删除插件、项目插件覆盖全局插件都可能导致无保护或改写被撤销；能力状态依赖心跳与版本，Kilo 不返回生效回执，统一使用 `emitted_deny`/`emitted_redact`，不声称 `enforced`。
- **验证状态**：VM 实测（mock provider，Kilo 7.8.18）已完成：第 1、2、3、5、6 项通过，第 4、8、9、10 项部分通过，第 7 项未测。`tool.execute.before` 的 throw/原地改写与 `tool.execute.after` 原地改写已验证；真实模型/provider、VS Code、Windows 与用户 `!`/skill 模板/PTY 绕过仍未验证。

### OpenClaw（已实现；能力状态以 `agent/README.md` 当前状态段与代码为准）

产品 ID 为 `openclaw`，adapter 通过 `agent/internal/integration` 注册。OpenClaw 没有 Claude Code 式的外部进程 hook；阻断能力只能由 Gateway 进程内的 TypeScript 桥接插件实现。因此采用双组件：Go adapter 负责发现、标准化、DLP、策略、spool 与上报，TS 插件只做事件转发与决策回传。

- **事件目录与桥接信封**：见 [`openclaw-adapter-hooks.md`](openclaw-adapter-hooks.md)。P0 同步控制点为 `before_tool_call`（block/params）与 `before_agent_run`（block）；其余 P0 事件只观察。
- **安装**：插件文件由 Axivow 托管，通过 `plugins.load.paths` 加载；配置通过 `openclaw config patch` 增量写入 `plugins.allow`、`plugins.load.paths`、`plugins.entries.axivow-security.*`。不使用 `plugins install` 作为默认路径（会重写配置并引入本地路径 owner 元数据限制）。
- **配置边界**：`~/.openclaw/openclaw.json` 是 OpenClaw 自身配置，不改用 Axivow YAML；Axivow 只写自有插件条目，应用前备份并记录补丁前片段。
- **权限门控**：`plugins.enabled`、`plugins.allow/deny`、`entries.<id>.hooks.allowConversationAccess`、`allowPromptInjection`、版本兼容性都必须进入能力上报；任一缺失时显示 blocked/unknown，不显示为安全。
- **未覆盖**：Kill Switch 不在本 adapter 范围；OpenClaw 单 Gateway 多会话，按进程终止会误杀其他会话。

## 参考

- [Go release history and support policy](https://go.dev/doc/devel/release)
- [Go minimum requirements](https://go.dev/wiki/MinimumRequirements)
- [Go on Linux architecture requirements](https://go.dev/wiki/Linux)
- [Go 1.26.10 downloads](https://go.dev/dl/)
- [Claude Code Hooks reference](https://code.claude.com/docs/en/hooks)
- [Claude Code plugin loading reference](https://code.claude.com/docs/en/plugins/loading)
- [Claude Code plugin manifest reference](https://code.claude.com/docs/en/plugins/manifest-reference)
- [Claude Code Mods: Create a mod](https://code.claude.com/docs/en/plugins/mods/create)
- [Claude Code Mods: React to events](https://code.claude.com/docs/en/plugins/mods/events)
- [Claude Code Mods reference](https://code.claude.com/docs/en/plugins/mods/reference)
- [Claude Code Mods TypeScript declarations](https://raw.githubusercontent.com/anthropics/claude-code/main/mods/types/claude-code.d.ts)
- [PostgreSQL 18 limits](https://www.postgresql.org/docs/18/limits.html)
- [PostgreSQL TOAST storage](https://www.postgresql.org/docs/18/storage-toast.html)
- [PostgreSQL large objects and streaming access](https://www.postgresql.org/docs/18/largeobjects.html)
- [Apple: Notarizing macOS software](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)
- [Microsoft: Windows app distribution paths](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/choose-distribution-path)
- [Microsoft: SignTool reference](https://learn.microsoft.com/en-us/windows/win32/seccrypto/signtool)
