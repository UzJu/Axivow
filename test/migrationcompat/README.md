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
