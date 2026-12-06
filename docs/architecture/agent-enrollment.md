# Agent 注册与安装密钥设计

- 状态：已实现首版（2026-12-05）；Windows 实机复验、克隆镜像冲突确认与丢失身份后的旧端点清理待补
- 范围：Claude Code Agent 及后续 Agent adapter 的端点注册、重装与批量安装
- 相关：`docs/architecture/agent-distribution-and-hooks.md`、`backend/internal/transport/http/enrollment.go`

## 1. 目标

1. 管理员打开控制台的安装抽屉即可看到可直接执行的部署命令，不需要生成、复制或输入注册码。
2. 同一条部署命令可用于批量安装，不受设备台数限制。
3. 同一台设备重复安装、升级、令牌失效后重装，都不在控制台产生重复设备记录。
4. 注册凭据可轮换、可吊销、可审计；密钥不进入日志和审计正文。
5. 高安全场景仍保留一次性注册码作为高级选项。

## 2. 当前问题

- 一次性注册码 15 分钟有效、单设备，交互输入；批量安装无法无人值守。
- 安装脚本在 Linux 上优先读 `/dev/tty`，有终端时会忽略非交互输入。
- 令牌失效后重新注册时，后端每次 `INSERT` 新 endpoint，同一台机器会留下多条设备记录。
- 控制台把“生成注册码”作为显式步骤，与“复制部署命令即可安装”的产品体验冲突。

## 3. 核心模型

### 3.1 安装密钥（Install Key）

- 每个组织一条**永久安装密钥**（可扩展为按设备组多条）。
- 用途：仅用于端点首次注册和重装注册；不能用于管理 API。
- 不限设备台数；可随时轮换和吊销；轮换不影响已注册设备的设备令牌。
- 密钥前缀可展示（如 `axik_xxxx`），完整密钥仅返回给有 `endpoints:enroll` 权限的管理员（生成部署命令需要）；轮换/吊销只授予 platform_admin。
- 数据库保存加密后的密钥（允许控制台再次展示）以及 SHA-256 哈希（注册时查找）；加密密钥来自独立的 32 字节 `install_key_secret`（0600，首次启动生成），避免数据库泄露直接得到可用安装密钥。
- 审计记录创建、轮换、吊销、最近使用和注册次数，不记录密钥原文。

### 3.2 设备身份（Installation ID）

- Agent 首次安装时生成并持久化一个 UUID（`installation_id`），保存在身份目录（0600）。
- 注册请求携带该 ID；后端按 `(organization_id, installation_id)` 做 upsert：
  - 不存在：创建 endpoint + installation + 设备令牌；
  - 已存在：复用原 endpoint，更新 hostname/os/architecture/agent_version、刷新设备令牌、状态置为 registered。
- 重装/升级流程：
  1. 脚本先校验既有设备令牌；
  2. 有效：只升级二进制，不注册；
  3. 失效：备份旧身份（含 installation_id），用同一 ID 重新注册，后端复用同一 endpoint。
- 磁盘重装或镜像克隆会丢失/复制 installation_id：
  - 丢失：视为新设备，旧 endpoint 由离线策略或管理员清理；
  - 克隆：同一 ID 出现在两台机器时，后注册者接管 endpoint，控制台标记 hostname 变化，需要管理员确认；文档明确不要直接克隆已注册镜像。

### 3.3 设备令牌

- 注册成功后签发的每设备 Bearer 令牌；只保存哈希，Agent 本地保存原文（0600）。
- 管理操作、事件上报、策略接收均使用设备令牌，与安装密钥无关。

## 4. 流程

### 4.1 首次安装

1. 管理员打开安装抽屉：控制台读取组织安装密钥并渲染部署命令，密钥内嵌，无需点击生成。
2. 在目标机器执行部署命令（Linux/macOS）：

   ```sh
   curl -fsSL https://console/api/v1/install/agent.sh | sudo sh -s -- --install-key <KEY>
   ```

   Windows：

   ```powershell
   irm https://console/api/v1/install/agent.ps1 -OutFile agent.ps1
   powershell -ExecutionPolicy Bypass -File .\agent.ps1 -InstallKey <KEY>
   ```

3. 脚本安装二进制/服务，生成 installation_id，用安装密钥注册，获得设备令牌。
4. 设备上线，出现在终端列表。

### 4.2 重装与升级

- 令牌有效：跳过注册，仅升级。
- 令牌失效：复用 installation_id 重新注册；同一 endpoint 更新，不新增设备。
- 安装密钥失效（轮换/吊销）：安装失败并提示管理员更新部署命令；不自动生成新密钥。

### 4.3 批量安装

- 所有设备使用同一条部署命令和同一个安装密钥；每台设备生成各自的 installation_id 与设备令牌。
- 桌管以 root / LocalSystem 无人值守执行时，安装脚本在注册后调用机器级
  `install --all-users`：遍历真实用户 home，只为检测到 Claude Code 的用户安装
  Hook/Mods 并注册该用户的 helper。未登录用户在下一次登录时由 LaunchAgent/systemd
  user unit/计划任务拉起 helper；机器服务按修复间隔补装缺失接入。测试前不得假设
  所有用户已验证，需在专用 VM 上逐个用户核对 Hook 与事件上报。
- 安装密钥不限制台数；注册接口按密钥和来源 IP 限流，防止滥用。
- 失败重试幂等：同一 installation_id 重复注册只刷新令牌，不新增设备。

### 4.4 控制面重置

- 数据库清空后安装密钥、endpoint 均不存在；管理员重新初始化后，控制台展示新的安装密钥。
- 端点重装时用新密钥 + 原 installation_id 注册，重建 endpoint。

### 4.5 轮换与吊销

- 轮换：生成新密钥，旧密钥立即失效；已注册设备不受影响。
- 吊销：停用当前密钥；之后的新注册/重装全部失败，需重新生成。
- 控制台展示密钥最近使用时间、注册设备数，并支持紧急吊销。

## 5. 数据与接口

### 5.1 数据表

新增 `install_keys`（实现说明：当前版本未新建独立表，而是复用 `enrollment_tokens`，以 `kind='install'` 标识并增加 `name`/`prefix`/`secret_ciphertext`/`last_used_at` 列，注册查找继续使用既有 `token_hash`；见 §11 与迁移 00110）：

| 字段 | 说明 |
| --- | --- |
| id | UUID |
| organization_id | 组织 |
| name | 展示名称 |
| prefix | 可展示前缀 |
| token_hash | SHA-256，用于注册查找 |
| secret_ciphertext | 加密后的完整密钥（控制台展示用） |
| created_by / created_at | 创建信息 |
| rotated_at / revoked_at | 轮换/吊销 |
| last_used_at | 最近注册时间 |

`endpoints` 增加唯一约束 `(organization_id, installation_id)`，或由 `agent_installations` 保证；注册事务内按 installation_id 查找并复用 endpoint。

### 5.2 接口

- `GET /api/v1/install-settings`（`endpoints:enroll`）：返回组织安装密钥和部署命令所需地址；有 `endpoints:enroll` 权限的管理员即可读取完整值（安装命令本身需要它）。
- `POST /api/v1/install-keys/rotate`、`POST /api/v1/install-keys/revoke`（`install_keys:write`，默认仅 platform_admin）。
- `POST /api/v1/agent/enroll`：新增 `installation_id` 字段；`X-Enrollment-Code` 语义扩展为安装密钥或一次性注册码。
- 现有一次性注册码接口保留为高级选项。

### 5.3 审计

- `agent.install_key.create/rotate/revoke/use`：记录操作者、前缀、时间；不记录密钥。
- `agent.enroll`：记录 installation_id、hostname、os、是否复用 endpoint。

## 6. 控制台交互

- 安装抽屉：
  - 打开即调用 `/install-settings`，自动展示带密钥的部署命令；
  - 不出现“生成注册码”按钮，不展示需要用户输入的注册码；
  - 提供“刷新密钥”（轮换）入口，仅 platform_admin 可见；
  - 命令复制使用 HTTPS 下的剪贴板 API，HTTP 局域网下自动选中命令并提示快捷键。
- 新增“安装密钥”管理区：前缀、创建人、最近使用、注册设备数、轮换/吊销。
- 一次性注册码收进“高级”折叠，供高安全场景使用。

## 7. 安全分析

- 永久安装密钥是长期凭据：泄露后攻击者可注册伪造端点。
  - 缓解：仅 platform_admin 可见；加密存储；审计和注册告警；按密钥/IP 限流；支持秒级轮换/吊销；可绑定设备组和可选 IP 允许列表。
  - 残留风险：部署命令会进入 shell 历史、CI 日志或截图；严格环境使用 `--install-key-file`（0600）或一次性注册码。
- installation_id 是设备身份，不是秘密；它决定 endpoint 复用。克隆镜像会复制该身份，需要运维规范或后续引入硬件指纹。
- 注册接口必须继续执行服务端校验：密钥有效性、组织、可选设备组、OS 匹配、限流；不得因为密钥长期有效而跳过审计。

## 8. 兼容与迁移

- 已有部署：启动时若组织没有安装密钥，自动生成一条默认密钥（仅 platform_admin 可见）。
- 已有设备：沿用现有 installation_id（身份目录已有）；重装时读取并携带。
- 一次性注册码保留，现有 API 不删除。
- 刚加入的“批量生成注册码”界面和接口在实现此设计时移除，只保留一次性注册码高级入口。

## 9. 实施阶段

1. 后端：install_keys 表、加密存储、安装密钥 API、enroll 按 installation_id upsert。
2. Agent/脚本：生成并持久化 installation_id；重装读取并携带；`--install-key`/`-InstallKey` 支持。
3. 控制台：抽屉自动展示部署命令；密钥管理区；移除批量生成注册码 UI。
4. 测试：首次安装、重装复用、令牌失效、密钥轮换/吊销、批量、控制面重置。
5. 文档与迁移说明。

## 10. 已确认决策

1. 组织级单条永久安装密钥。
2. 使用独立 0600 封装密钥文件加密保存在 `installer.secret_file`；容器部署放在可写卷。
3. 首版不提供 IP 允许列表。
4. 克隆镜像导致 installation_id 冲突时，当前按“后注册者接管 endpoint”处理；后续增加人工确认。

## 11. 实现状态（2026-12-05）

已实现：

- 迁移 00110：`enrollment_tokens` 增加 `kind/name/prefix/secret_ciphertext/last_used_at`，并新增 `install_keys:write` 权限（platform_admin）。
- 安装密钥：首次读取时自动创建；完整值 AES-GCM 加密存储；`GET /api/v1/install-settings`（`endpoints:enroll`），`POST /api/v1/install-keys/rotate|revoke`（`install_keys:write`）。封装密钥来自 `installer.secret_file`，容器部署使用 `install_state` 卷，首次启动生成 32 字节 0600 文件。
- 设备复用：Agent 生成并持久化 `installation_id` 并在 enroll 请求中携带；后端按 `(organization_id, installation_id)` upsert endpoint。已验证同一 ID 多次注册返回同一 endpoint，数据库只有一条设备记录。
- 安装脚本：新增 `--install-key` / `-InstallKey`；重装时复制旧 `installation.id`；一次性注册码文件入口保留。
- 控制台：打开抽屉自动加载安装密钥并生成内嵌命令，不再有“生成注册码/批量生成”；platform_admin 可轮换密钥。
- Windows Helper 改为 wscript 隐藏启动，不再弹出控制台窗口。

待补：克隆镜像冲突的人工确认、身份丢失后的旧端点自动清理、Windows 实机复验。

