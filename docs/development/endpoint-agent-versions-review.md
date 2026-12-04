# 端点 Agent 版本改造独立验收

2026-12-05（UTC+8）｜基线 `c07c523`｜对象为本工作树的已跟踪差异及未跟踪实现文件。

## 0. 结论

真实 PostgreSQL 集成、前端类型检查和生产构建已通过定向验证。当前实现仍有三项影响版本结论的缺口：Claude Code 的已安装版本没有进入版本页，繁忙端点会丢掉已有的运行证据，发行缓存可能超过声明的 24 小时上限。建议修复后再验收。

## 1. 对象与不变量

- **安装版本**属于一个可识别的安装位置和分发方式。记录探测来源与时间。同机可存在多个版本。
- **运行版本**属于一条可归属到会话、运行和客户端实例的观测。进程证据需区分 PID 复用、原位更新和恢复会话。仅有安装证据或历史会话记录时，当前运行版本仍应标为未知。
- **Axivow Agent 版本、桥接协议版本、厂商发行版本**是独立字段。发行结果应保留渠道、最后尝试、最后确认及缓存状态。
- 组织和端点的限制适用于事件及会话联表。现有 API 调用方未请求新字段时应保留旧响应。

## 2. 缺陷

| 优先级 | 位置 | 证据与处理建议 |
|---|---|---|
| P1 | [Claude hook](../../agent/internal/adapter/claudecode/hook.go#L231)、[版本白名单](../../backend/internal/productversion/observation.go#L35)、[版本页](../../frontend/src/components/AIInventory/product-versions.tsx#L25) | Hook 已记录会话及产生 Hook 的 PID，事件却没有 Claude 版本证据，后端只接收 Codex、Cursor、Cline 的来源。版本页只有运行与发行表，漏掉资产清单已有的安装证据。先把每个安装位置的版本、来源和扫描时间接到版本页，再补可信的运行路径。资产页仍有安装记录，但 [产品摘要](../../backend/internal/storage/postgres/assets.go#L276) 按产品只选一条，[卡片模型](../../frontend/src/components/AIInventory/model.ts#L576) 又以该值覆盖逐安装位置列表。 |
| P1 | [运行查询](../../backend/internal/storage/postgres/product_versions.go#L27)、[版本页说明](../../frontend/src/components/AIInventory/product-versions.tsx#L36) | **真实库复现。** 同一运行先上报一次 Codex 启动版本，再上报 2,048 条无版本事件。全部仍在七天内，返回的一行却变为未知。100 行上限也可能让活跃产品挤掉其他实例。通过会话、运行、产品、入口、版本和协议聚合证据，按证据时间保留多版本。保留读取上限，并把截断与“没有证据”分开显示。可用有版本的独立索引查询或写入时维护有保留期限的版本观测表，避免每次扫七天原始事件。 |
| P2 | [发行缓存](../../backend/internal/productversion/channel.go#L145) | **本地 HTTP 夹具复现。** 确认后 23:59:30 刷新失败进入缓存，确认后 24:00:01 仍返回旧值。重试冷却分支先返回缓存，跳过最大缓存年龄检查。每次服务缓存时独立检查确认时间，并覆盖临界前后和上游恢复用例。 |
| P2 | [页签](../../frontend/src/components/AIInventory/index.tsx#L1302)、[资产卡片](../../frontend/src/components/AIInventory/index.tsx#L373) | 源文件中的字面量分别为 `Agent ??` 和 `?? <版本>`。组件测试直接渲染版本表，碰不到页签入口与资产卡片。修正文字，并从端点抽屉打开页签做一次验证。 |
| P2 | [共享 inventory 请求](../../frontend/src/pages/endpoints/service.ts#L102)、[后端发行查询](../../backend/internal/transport/http/endpoints.go#L139) | 所有共享客户端都强制请求版本，包括资产页、模型页、MCP 页和默认打开资产视图的端点抽屉。冷缓存时，普通资产读取也等待同步外部查询，单个上游截止时间为三秒。让共享客户端默认省略参数，由版本页签单独请求版本数据。 |
| 发布前核验 | [迁移 89](../../backend/migrations/00089_endpoint_product_versions.sql#L2) | 在运行事件表上使用事务内普通 `CREATE INDEX`。空库迁移已通过。有写入负载时需验证建索引期间的写入等待，并根据部署约束选择支持并发建索引的迁移方式或维护窗口。 |

去重键包含会话、运行、产品、入口、版本和协议，组织与端点对事件和会话表都生效。真实库用例确认同一端点的两实例、同一运行内的两个已知版本、拒绝旧 Kilo 插件版本及合成策略事件，同时保留协议 `v1`。异组织与同组织另一端点均返回空。API 新字段是增量，默认或显式 `false` 均不查询版本，显式 `true` 查询主体验证后的组织及端点，复查用例通过。当前七天窗口来自服务端，未提供分页、部分数据标记或运行证据陈旧判断。版本页已经显示观测时间，应继续以历史观测表述。

## 3. Claude Code 的可用证据和实施边界

| 本机检查 | 实际结果 | 允许展示的来源 |
|---|---|---|
| `Get-Command claude`，静态读取 npm shim 和包元数据 | `D:/npm-global/claude.ps1` 指向 `D:/npm-global/node_modules/@anthropic-ai/claude-code/bin/claude.exe`。相邻包名为 `@anthropic-ai/claude-code`，版本为 `2.1.329`。 | `claude-npm-manifest`，已安装版本 |
| `Get-AuthenticodeSignature`，读取同一 PE 的 `VersionInfo`，对已验签绝对路径执行 `--version` | Authenticode 为 `Valid`，签名者为 Anthropic, PBC。PE 的 `FileVersion` 与 `ProductVersion` 均为 `2.1.329.0`。命令输出 `2.1.329 (Claude Code)`。 | `claude-signed-pe`、`claude-trusted-cli-version`，已安装版本，保留原始四段 PE 值 |
| Windows `Win32_Process` 查询现存 `claude.exe` 的 PID、PPID、映像路径和启动时间 | PID `81144` 于 2026-12-05 01:05:12 启动，进程映像路径与上述签名文件一致，命令行未出现显式的会话 ID 或恢复 ID。 | 当前进程映像指向该安装版本的观测。未从该进程取得会话级绑定，也未核验启动时映像与当前磁盘文件的恒等性。 |
| 有界读取已有本地 Claude JSONL，筛出版本、会话 ID 和时间元数据 | 2026-11-12 的样本包含 `2.1.318` 和 `2.1.322`，2026-12-01 的样本包含 `2.1.329`。 | `claude-transcript-observation`，有观测时间的历史线索。文件开头不能代表恢复后的进程。 |

经典 Hook 契约提供 `session_id` 和异步写入的 `transcript_path`，未在公共输入字段表确认产品版本。Anthropic 的 Agent SDK TypeScript 文档明确把 `SDKSystemMessage` 的 `init.claude_code_version` 定义为运行该会话轮次的 Claude Code 进程版本，并注明该字段需要 Agent SDK v0.3.234 或以上。此次检查了官方契约，没有启动新 SDK 会话或附加现有进程。 [Claude Code Hooks Reference](https://code.claude.com/docs/en/hooks) · [Agent SDK TypeScript Reference](https://platform.claude.com/docs/en/agent-sdk/typescript#sdksystemmessage)

1. **安装。** 在现有 [Claude 安装探测](../../agent/internal/discovery/claudecode/install.go#L32) 中解析规范路径，静态读取同安装根目录的受支持包清单、PE 或平台包元数据。保留每个安装的来源、字符串及探测时间。已有探测值可以用原有探测来源标签展示。签名检查或元数据读取失败时保留其他已取得的安装证据及其来源。需要执行版本命令时使用已验证的绝对路径，限制时间和输出，以被探测用户权限执行。
2. **SDK。** 在托管实际 Claude 进程的 SDK 集成层消费该次会话的 `system/init` 消息，将版本与消息中的会话 ID 及本次运行身份一起上报为 `claude-sdk-init`。旧 SDK 缺字段时保留安装结果。
3. **经典 Hook。** 利用已有 [会话 PID 关联](../../agent/internal/runtime/sessionmap.go#L123) 及 [Windows 进程证据](../../agent/internal/platform/windows/process.go#L90)。从当前 Hook 的父链绑定同用户客户端，记录 PID、创建时间、规范映像路径与文件标识，验证受信任签名和映像身份后标为 `claude-session-process-image`。无法排除替换时，仅展示关联到的安装证据。现有会话 PID 缓存可跨恢复继续使用，扩展时须重新检查进程启动身份。把昂贵校验放在异步路径。仅上传版本、来源、观测时间与既有会话和运行标识。
4. **验收。** 同一机器同时运行 A、B，PATH 首项指向 A，Hook 由 B 产生。已安装表显示 A、B，运行表只给 B。恢复 A 建立的会话后，B 的新 SDK 或进程证据应显示 B。PID 复用、同路径升级、签名错误、无权限、历史首行和 SDK 缺字段都应有用例。旧版来源与协议字段继续可读。

## 4. 执行记录

使用 Go 1.26.10、现有 `C:/msys64/ucrt64/bin/gcc.exe` 和 `F:/tmp/pgsql/pgsql/bin` 中的 PostgreSQL 16.2。最初 CGO 因 GCC 无法处理用户临时目录的非 ASCII 名称而失败。设置 `CGO_ENABLED=1`、`CC=C:/msys64/ucrt64/bin/gcc.exe`、将该 bin 加入 PATH，并把 `TEMP`、`TMP`、`GOTMPDIR` 都指到 ASCII 临时路径后通过构建。

夹具固定连接 `127.0.0.1:5432/axivow_test` 并重建 `public`。先确认 5432 空闲，用 `initdb -D <新临时目录>/data -U postgres -A trust --encoding=UTF8 --locale=C` 建独立集群，再用 `pg_ctl -D <该目录>/data -l <该目录>/postgres.log -o "-h 127.0.0.1 -p 5432" -w start` 启动。核对监听 PID 等于该目录的 `postmaster.pid`、地址仅为 IPv4 回环后，创建夹具要求的角色和测试库。串行执行会重置 schema 的测试。结束后 `pg_ctl -m fast -w stop` 成功，5432 已无监听。WSL 无已安装发行版，未找到可用容器 CLI。

| 命令 | 结果 |
|---|---|
| `go test ./backend/internal/storage/postgres -run TestEndpointProductVersions -v -count=1` | **通过**。Goose 实际迁到 89，执行真实写入与查询。 |
| `go test ./backend/internal/storage/postgres -count=1` | 唯一报告的失败是 `TestEnrollmentTokenSingleUseAndExpiry`，错误为令牌绑定不同 OS。以 `git archive c07c523` 展开基线，复跑同用例，在迁移 88 得到同样错误。当前日志在 `F:/tmp/axivow-review-postgres.log`。 |
| `go test -overlay <overlay.json> ./backend/internal/storage/postgres -run TestReviewVersion -v -count=1` | 隔离、合成事件过滤和同运行多版本通过。2,048 条后续事件淘汰启动版本的回归检查失败。 |
| `go test -overlay <overlay.json> ./backend/internal/productversion -run TestReview -v -count=1` | 24 小时缓存临界检查失败。 |
| `go test ./backend/internal/transport/http -count=1` 与 `go test -overlay <overlay.json> ./backend/internal/transport/http -run TestReviewInventoryVersions -v -count=1` | 均通过。 |
| `go test ./backend/internal/productversion ./agent/internal/runtime -run 'TestChannel|TestObservation|TestCodexStartupVersion' -count=1` | 通过。单跑 `go test ./agent/internal/adapter/codex -run TestSessionStartupRecordsVersionButResumeDoesNot -v -count=1` 也通过。 |
| 定向运行 Codex、Cursor、Cline、OpenClaw、Kilo 的报告所列 adapter 用例 | 通过。宽范围运行时与 adapter 测试在 Windows 上出现权限、Windows 路径转义、POSIX 路径、shell 及自保护夹具失败。基线定向复现同类失败，代表用例包括 `TestSelfProtectionDecision`、`TestInstallModsUsesOfficialSkillsDirLayout`、`TestWriteRuntimeStateIsPrivateAndRoundTrips`、`TestDetectVersionFromCursorAgent`、`TestHooksDirUnderDocuments` 和 `TestInstallWritesOwnedPlugin`。未逐一复跑所有子用例。 |
| `go test ./agent/internal/app -run 'TestToProto|Test.*ProtoEvent' -count=1` | Windows 测试二进制因 [既有夹具](../../agent/internal/app/blockstate_test.go#L684) 使用 `syscall.Kill` 无法构建。 |
| 在 `frontend` 运行 `npm exec -- max setup`、`npm run tsc`、`npm run build` | 都通过。Umi 生成后类型错误消失，构建输出 194 个资产。 |
| 在 `frontend` 运行 `npm run test -- src/components/AIInventory/product-versions.test.tsx src/components/AIInventory/model.test.ts` | 2 个文件，16 项通过。Ant Design 针对新增组件的 lint 无问题。 |
| `git -c core.safecrlf=false diff --check c07c523` | 通过。 |

额外测试借助 Go overlay 写在工作树外，文件在 `F:/tmp/axivow-agent-version-review/`。仓库内只新增本验收报告。

## 5. 文件归属与剩余验证

- 根目录 `package.json` 和 `pnpm-lock.yaml` 在到场时均未跟踪，基线中不存在。前者是项目目录同名的空依赖脚手架，测试脚本只退出失败。后者只有空 importer。前端依赖、锁文件和 CI 安装分别由 `frontend/package.json`、`frontend/package-lock.json` 及 CI 的 `npm ci` 管理。本轮前端验证未使用根目录文件。提交时排除两者，文件作者未能确认。
- 建议把已复现的查询上限、缓存临界、组织和端点隔离、兼容性用例纳入仓库测试，并补端点抽屉到版本页的交互测试。待验证项包括旧 Agent 到新后端的完整遥测链路、Claude 经典 Hook 与 SDK 的真实会话绑定、各厂商在各平台的来源覆盖、繁忙运行表上的迁移影响。厂商发行值沿用实现报告中的带日期记录，本轮未重新请求发行渠道。
