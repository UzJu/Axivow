# 卸载与版本联合验收

输入是空库或三个冻结提交实际生成的 PostgreSQL schema 与迁移历史。
Goose 只记录迁移号，两个输入分支的 89 对应不同 DDL。
联合版本继续使用卸载分支的 89/90，91 补齐另一种历史缺失的卸载对象，92 建版本索引。
四种输入应得到相同的目标表结构、约束和有效索引。
原迁移记录、历史证据与凭据保持可核对。已清除的凭据保持空值。
迁移失败后应可重试。缺表、缺列、无效索引或重复审计均判为失败。

## 输入和结果

联合候选的父提交为卸载 `36ca20148b9635c01cad9a041a68908b4fa95280`、版本 `1a5350a93956b1c6778edb02334c25adce2b1e20`。独立复验若产生新的冻结提交，应重新运行本表与应用回归。版本旧库夹具使用曾包含版本 89 的 `18423f70ac3ef77f634b42bf2c62b13a51d01c37`，只读取冻结迁移。工作树位于 `F:/ocr/Axivow/axivow-integration-compat`，日志目录为 `F:/ocr/Axivow/integration-compat-logs`。

| 起点 | 历史与实际结构 | 联合迁移和重复启动 |
| --- | --- | --- |
| 空库 | 无 Goose 表，无目标对象 | 92，通过 |
| 共同基线 `c07c5232f9ee97a19b06488195b19af71a9060a0` | 至 88，无两分支的后续对象 | 92，通过 |
| 卸载 `36ca201` | 至 90，有挑战表、派发安装、派发凭据摘要和安装心跳列 | 92，通过 |
| 版本旧库 `18423f7` | 至 89，只有两个版本索引 | 92，通过 |

`TestMigrationCompatibility` 用生产 `Migrate` 跑所有迁移。检查 Goose 历史前缀、目标表的列与默认值、挑战约束、事件表的索引定义和有效性。升级前后比较已撤销凭据空值、两个现存安装的凭据、派发安装与凭据绑定、心跳、已消费挑战、包含版本的原始事件、人工报告和审计。共同基线和版本旧库各产生一次 90 的历史纠正。卸载旧库已有纠正，迁移不重复写入。第二次启动逐项验证记录保持一致。日志包含冻结输入及升级前后目录查询。

最小反例是把 `AXIVOW_MIGRATION_COMPAT_FINAL_DIR` 指向从 `36ca201` 提取的 `backend/migrations` 再运行同一测试。实际退出 1，见 `uninstall-only-negative.log`。检查元组依次表示挑战表、派发安装列、90 的两列、版本索引和活动索引。版本旧库输出 `f,f,t,t,t`，其余三库输出 `t,t,t,f,f`。正确输出均为 `t,t,t,t,t`。

91 保留共享对象作为 Down 的语义。92 对已存在的索引也按受锁保护的迁移流程进行并发重建，因此版本旧库升级期间查询可能暂时失去相关索引。取消索引创建后，92 尚未登记且可能留下无效索引。重试会重建。并发用例实测取消后的重试、两个迁移者竞争同一 advisory lock、业务写入及 6003 条事件保留。局部 Down 可供同文件集的测试使用。切回任一旧二进制的迁移历史不具备可逆映射，90 的审计纠正也不会反向恢复凭据。降级需要按起点保留的数据库备份另行验证。

## 复跑数据库和应用回归

在仓库根目录运行。实测 PostgreSQL 16.2，Go 1.26.10，MSYS2 UCRT GCC 16.2.0。新建独立目录并使用空闲的回环端口。下列 fixture 以 trust 认证运行，应只供本机短期测试。退出时只关闭通过 PID 与目录核对的实例。

```powershell
$pg = 'F:/tmp/pgsql/pgsql/bin'
$logs = 'F:/ocr/Axivow/integration-compat-logs'
$data = "$logs/pgdata"
$port = 55523
if ((Test-Path $data) -or (Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue)) { throw 'Choose an unused fixture directory and port' }
New-Item -ItemType Directory -Force -Path "$logs/tmp" | Out-Null
& "$pg/initdb.exe" -D $data -U postgres -A trust --encoding=UTF8 *> "$logs/initdb.log"
if ($LASTEXITCODE) { throw 'initdb failed' }
Add-Content "$data/postgresql.conf" "`nlisten_addresses = '127.0.0.1'`nport = $port"
& "$pg/pg_ctl.exe" -D $data -l "$logs/postgres.log" -w start
if ($LASTEXITCODE) { throw 'pg_ctl start failed' }
$pidFile = Get-Content "$data/postmaster.pid"
$pgOwner = [int]$pidFile[0]
$listener = Get-NetTCPConnection -State Listen -LocalAddress 127.0.0.1 -LocalPort $port
$pgProcess = Get-Process -Id $pgOwner
if ($listener.OwningProcess -ne $pgOwner -or $pidFile[1] -ne $data -or $pgProcess.Path -ne "$pg/postgres.exe".Replace('/','\')) { throw 'PostgreSQL ownership check failed' }
& "$pg/createdb.exe" -h 127.0.0.1 -p $port -U postgres compat_versions_cases
if ($LASTEXITCODE) { throw 'createdb failed' }
$env:CGO_ENABLED = '1'
$env:CC = 'C:/msys64/ucrt64/bin/gcc.exe'
$env:PATH = 'C:\msys64\ucrt64\bin;' + $env:PATH
$env:TEMP = "$logs/tmp"
$env:TMP = $env:TEMP
$env:GOTMPDIR = $env:TEMP
$env:AXIVOW_MIGRATION_COMPAT_PORT = "$port"
$env:AXIVOW_MIGRATION_COMPAT_DATA = $data
$env:AXIVOW_UNINSTALL_FIXTURE_PORT = "$port"
go test -v -count=1 -p 1 ./backend/internal/storage/postgres ./backend/internal/transport/http ./backend/internal/transport/agentgrpc ./backend/internal/productversion ./backend/internal/inventory ./agent/cmd/axivow-agent ./agent/internal/app ./agent/internal/adapter/codex ./agent/internal/adapter/claudecode -run 'MigrationCompatibility|ProductVersion|EndpointProducts|InventoryVersions|VersionBinding|StartupRecordsVersion|PerAdapterVersion|AssetSnapshotDerivesVersion|Uninstall|Purge' *> "$logs/final-go.log"
$LASTEXITCODE
```

反例的复现命令如下。测试会在自有实例内为每种起点建立带进程号的新库，保留供查询。

```powershell
$prior = "$logs/uninstall-frozen"
New-Item -ItemType Directory -Path $prior | Out-Null
git archive -o "$prior/migrations.tar" 36ca20148b9635c01cad9a041a68908b4fa95280 backend/migrations
tar -xf "$prior/migrations.tar" -C $prior
$env:AXIVOW_MIGRATION_COMPAT_FINAL_DIR = "$prior/backend/migrations"
go test -v -count=1 ./backend/internal/storage/postgres -run '^TestMigrationCompatibility$'
$LASTEXITCODE
Remove-Item Env:AXIVOW_MIGRATION_COMPAT_FINAL_DIR
```

结束前重新核对本机监听进程、`postmaster.pid` 与数据目录，再运行 `& "$pg/pg_ctl.exe" -D $data -m fast -w stop`。本次关闭退出 0，监听已释放，见 `postgres-stop.log`。

联合 Go 回归退出 0，见 `final-go.log` 和 `final-exits.log`。`TestPurgeReportsPartialFailures` 的 Unix 权限反例在 Windows 跳过。额外运行 `go test -count=1 ./backend/internal/productversion ./backend/internal/inventory`，退出 0，见 `version-domain.log`。版本路径分别覆盖 Codex 启动事件、Claude 版本与运行关联、gRPC 安装资产版本、PostgreSQL 聚合和端点 HTTP 分页与组织隔离。卸载路径覆盖回环 HTTPS 管理员密码挑战、可信代理、PostgreSQL 授权与重复挑战、带审批签名的远程卸载、机器步骤失败及待重启、离线告警回补、人工报告与明确撤销。首轮联合 Go 回归在新库因 HTTP 夹具遗漏 viewer 角色而失败，见 `first-integration.log`。补齐夹具与生产启动一致的角色后重新执行通过。

## 前端

在 `frontend` 用 Node 24.15.0、npm 11.12.1 运行下列命令。锁文件安装、类型生成、完整类型检查、Vitest 和生产构建均退出 0。AIInventory 共 19 条测试通过，涵盖版本列、来源、明细与聚合数据。分别运行的 Agent、HTTP 和页面测试覆盖数据链各段。

```powershell
npm ci --no-audit --no-fund
npx --no-install max setup
npm run tsc
npm test -- src/components/AIInventory
npm run build
```

在同目录启动 `python -m http.server 8000 --bind 127.0.0.1 --directory dist`。核对 `127.0.0.1:8000/runtime/actions/` 返回 200 且进程属于该静态服务器。运行 `npm run e2e -- uninstall.spec.ts --workers=1 --output=<隔离日志目录>/playwright-results`，结束后关闭该进程。实测三条 Chromium 用例通过，浏览器使用夹具 API，覆盖卸载申请权限、人工报告、派发凭据撤销与机器状态分离。日志在 `merged-frontend-ready.log`、`merged-playwright.log`、`merged-frontend-stop.log`、`merged-vitest.log` 和 `frontend-exits.log`。

## 可处置来宾

WSL 2.7.3.0 可导入并启动本任务的 Alpine 3.22.8 来宾，使用内核 `6.6.114.1-microsoft-standard-WSL2`。来宾关闭宿主磁盘自动挂载和 Windows 互操作。独立 Linux PTY 用已提权的 UID 0 运行当前 Agent 二进制，测试密码经 PTY 输入。程序同时检查终端 ECHO 标志和输出内容。合法密码与错误密码分别获得夹具的签名授权与 403。Ctrl+C 和非交互重定向无 HTTPS 请求。密码后端的实际权限检查另由 Go HTTPS/PostgreSQL 用例验证。该来宾无真实受管 Agent 服务。

| Linux PTY 用例 | 实测退出码 | 授权请求数 |
| --- | --- | --- |
| 错误密码 | 1 | 1 |
| Ctrl+C 取消 | 1 | 0 |
| 正确密码 `uninstall --agent codex` | 0 | 1 |
| 重定向 stdin 发起 `purge` | 1 | 0 |

使用来自 Alpine 发布目录的 `alpine-minirootfs-3.22.8-x86_64.tar.gz`。本次文件 SHA256 为 `2D7F46AF9B7E86AD64EBEBA3FE9B75B62DD5B259E708AFB2AB21268F627696E5`。在仓库根目录用 PowerShell 复跑，选择新的来宾名与安装目录。检查每步退出码。两条 `go build` 的目标均为 Linux amd64。

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go build -o "$logs/axivow-agent" ./agent/cmd/axivow-agent
go build -o "$logs/guest-console" ./test/migrationcompat/guest_console.go
Get-FileHash "$logs/alpine-minirootfs-3.22.8-x86_64.tar.gz" -Algorithm SHA256
python test/migrationcompat/prepare_guest.py $logs
wsl --import AxivowCompatConsole "$logs/guest-console" "$logs/guest-console-rootfs.tar" --version 2
wsl -d AxivowCompatConsole -u root -- /axivow-console-fixture/guest-console
wsl --unregister AxivowCompatConsole
```

实际来宾的 PID 1 为 WSL `init`。候选 Ubuntu systemd 镜像在 150 秒后超时，只接收 1261568/356739129 字节。未找到可用的 Windows 或 macOS 来宾和 Docker、Podman、VirtualBox 或 `Get-VM`。`hcsdiag list` 退出 `-2143878885`，Windows 功能查询要求提升权限。已经注销本任务导入的两个 Alpine 来宾，注销命令均退出 0。详见 `guest-discovery.log`、`wsl-guest-boot.log`、`wsl-console.log` 和两份 `*-unregister.log`。

原生远程服务退出、来宾重启后的清理和对应平台状态仍待验证。取得可处置的 systemd、Windows SCM 或 macOS launchd 来宾后，在独立的本地平台登记该实例，保留安装清单和测试管理员。先运行密码交互及断线拒绝告警，对照恢复连接后的告警。再登记新的派发安装，通过有审批权限的独立管理员批准卸载。记录控制动作 ID、安装 ID、已派发、收件和结果阶段。从宿主管理终端在来宾重启前后分别调用来宾 OS 的服务管理器和 `test/uninstall/collect_evidence.py`，保存退出码、进程清单、服务及文件状态。按 `test/uninstall/README.md` 中的人工报告与另行撤销流程提交，核对平台分别显示机器阶段、观察及凭据结果。现有采集通道只把通过此入口提交的观察归给管理员。服务替身的断言和 PTY 实测不包含本段的生命周期检查。

## 05d1500 联合复跑与官方 Linux 服务卸载

集成提交 `3dc4a2a8b95449d1dfbfb0249ee592a319ecc262` 合并 `8ddfea8d0bbad543ec886bfd9c3a50505a673c2b` 与 `05d15005dbf60fe47a6f2de738872cff44e176b0`。其后的本地提交修复官方 systemd 安装的远程卸载。上面的四种迁移起点仍使用同样的冻结输入。新日志位于 `F:/ocr/Axivow/integration-compat-logs/merge-05d150`。

官方服务开启 `ProtectSystem=strict`。旧 Agent 在该命名空间中禁用自启动后无法删除 unit 文件。当前 Agent 在固定的 `axivow-agent.service` cgroup 中收到批准的卸载动作后，通过系统 systemd 启动一次性清理进程。清理入口从 stdin 读取有大小上限的签名命令，在固定机器配置下检查签名、有效期、组织、派发安装、审批标识和已持久化的本机收件记录。旧身份记录缺少端点 ID，服务端签名的组织和安装约束目标。安装身份目录内以独占创建消费命令。清理进程执行现有 `Purge`，自定义目录下只删除实际运行的 Agent 和安装器写入的包装器。常驻服务转发步骤结果，再请求 systemd 停止原服务。平台等待独立观察，凭据撤销仍是单独操作。

既有官方安装只需升级二进制并重启 Agent，当前单元和安装身份可以保留。需要可调用系统 manager 的 root 服务、`/usr/bin/systemd-run` 支持 `--pipe`、`--wait` 和 `--collect`、可读的机器配置与原有签名密钥。缺少这些前提时返回失败。有代理失联或结果传输失败时，平台保留实际收件阶段。系统管理员仍可直接管理本机的文件和服务。

### 联合回归

按前文命令创建 PostgreSQL 实例。本轮使用独立 Windows PostgreSQL 16.2，回环 `55529`，数据目录为新日志根下的 `pgdata`。原 WSL 复验和版本复验使用各自资源。首次和修复后的 Go 命令都退出 0，修复后运行前文命令并在包列表追加 `./agent/internal/runtime`、在正则追加 `|Launch`。具体结果见 `final-go.log` 和 `exits.txt`。四种迁移起点、并发索引、授权和一次性挑战、拒绝补报、版本聚合和 HTTP 分页通过。`TestSystemdUninstallConsumesApprovedAcknowledgment` 验证伪造签名、缺本机收件、无审批、目标组织或安装不一致、过期、并发及重放。Unix 文件权限反例在 Windows 跳过。

前端 `max setup`、完整类型检查、构建、19 条资产版本 Vitest 和 3 条 Chromium 卸载用例均退出 0，见 `frontend-exits.txt`。Chromium 使用夹具 API。`GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -o <日志目录>/claude.test ./agent/internal/adapter/claudecode` 生成测试二进制，在 Ubuntu 来宾内运行 `./claude.test -test.v -test.run '^TestUnixLiveClaudeHook$'` 退出 0。该用例用真实 Linux 进程和 `/proc` 检查启动和恢复、不同实例的证据 ID、同字节替换后的拒绝。macOS arm64 的 Agent 和同包测试通过交叉构建，尚无原生执行结果。

### 可处置来宾证据

在独占的 `AxivowIntegration05d` WSL2 来宾运行 Ubuntu 24.04.4 基础镜像。镜像 SHA256 `C1E67EF7B17A6300E136118BD1DC04725009CB376C1AAD10ABCF8CD453628D58` 与发布校验文件一致。来宾禁用宿主磁盘自动挂载和 Windows 互操作，安装 systemd 255、PostgreSQL 16.15 和 nftables 1.0.9。真实平台使用该来宾回环 HTTPS `28446`、TLS gRPC `29446` 和 PostgreSQL `55596`。本机和其他任务的实例保持独立。

从真实平台下载官方脚本，经 PTY 登记并安装原 `8ddfea8` Agent。以原 unit 和身份替换二进制并重启。比对旧二进制、当前二进制、官方 unit 的哈希及安装 ID，日志为 `guest-remote-retry.py.log`。随后用同一端点和安装运行以下检查。

| 操作 | 观察 |
| --- | --- |
| root 下将 stdin 重定向至 `/dev/null` 后执行 `purge` | 退出 1，主 PID 和文件不变，平台收到 `credentials_missing` 对应告警 |
| root 直接调用一次性内部入口 | 退出 1，文件和进程不变，平台在同一安装的去重键下收到另一条拒绝证据 |
| `systemctl mask --runtime axivow-agent-uninstall.service`，由两个独立管理员审批 | 动作经 `approved`、`dispatched`、`acknowledged` 到 `failed`，端点 `uninstall_failed`，原 PID、文件、自启动和派发凭据均保留 |
| 解开屏蔽，再创建并审批新动作 | 动作 `partial`，端点 `uninstall_partial`，服务 `not-found/inactive`，`MainPID=0`，unit、自启动链接、两个可执行文件、机器配置、状态、身份和运行目录缺失 |
| 宿主明确终止并重启这一发行版 | PID 1 启动 ticks 从 `73001` 变为 `100786`，复查服务、进程和清单文件仍不存在。API 仍为 `partial`，派发凭据 `active` |

测试脚本和完整命令记录保存在日志目录。`prepare-ubuntu.py` 生成带隔离配置的镜像，`guest-apt.sh` 安装基础依赖，`guest-nft.sh` 安装 nftables，`stage-guest.py`、`guest-build.sh`、`guest-platform.sh`、`guest-ready.sh` 构建并启动本地平台。`run-guest.py guest-remote-retry.py` 使用本轮已有测试账户跑失效和正例，`restart-evidence.py` 从宿主复查。最终证据在 `guest-remote-retry.py.log`、`owned-distro-restart.stdout`、`owned-distro-api.stdout` 和 `guest-uninstall-journal.log`。最早的来宾未装 nftables，应用如实报网络还原失败。该轮确实停止服务并清理了文件，补齐依赖后重新登记跑完整流程，正例脚本退出 0。

实测范围为 Ubuntu 24.04 WSL2 上的 systemd 255 和该测试安装清单。Windows SCM、macOS launchd、其他 systemd 版本及完整虚拟机重启还需原生复验。当前平台尚无自动独立核验通道。重启后观察由宿主测试脚本采集，平台继续标记待核验。
