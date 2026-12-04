# Axivow 卸载验收

本轮以 `b7f2135` 为基线，复核 [独立审阅](REVIEW.md)。验证日期为 2026-12-05。Windows 主机只使用临时文件、替身服务管理器、模拟浏览器 API 和隔离回环数据库。验证记录不涉及真实端点或线上状态。

## 1. 本地权限与复现

`b7f2135` 的 `authorizeMachinePurge(true, ...)` 直接成功，且 `uninstall` 集成入口不同样检查密码。旧 Windows 下载脚本先停止、删除服务及任务，再调用 `purge`。在该基线的测试替身中，Linux 注销服务成功时，只要文件检查通过，进程退出前便能发送 `VERIFIED`。更早基线 `c07c523` 曾在服务移除失败前发送成功，保留了该反例的回归。在 `b7f2135` 的隔离副本（仅有下述 Windows 测试编译兼容补丁）运行 `go test ./agent/cmd/axivow-agent ./agent/internal/app -run 'TestMachineUninstallPrivilegeGate|TestRemoteUninstallUsesUnifiedPurge' -count=1 -v`，两条旧断言通过，分别证实已提权无需密码以及运行中的报告进程可以声称已核验。日志为 `$logs/baseline-uninstall.log`。

三个受支持 OS 的 `purge` 和 `uninstall` 都在任何清理前检查有效系统管理员权限，并要求在控制台输入当前有 `endpoints:revoke` 权限的平台管理员账号密码。控制台密码无回显。参数、环境变量、重定向 stdin、`yes`、已提权令牌和浏览器已有会话均不能授权。`purge --dry-run` 无删除权限要求。Windows 下载脚本只调用带 `--require-password` 的 `purge`，旧二进制会拒绝未知选项。机器配置使用安装脚本的固定路径，`--config` 只影响清理路径，无法选择认证服务器。

认证使用注册的 Agent Bearer 识别实际组织、端点和安装，用现有 bcrypt、角色权限和限速验证密码。已禁用、必须先改密的账户以及无卸载权限的账户不能授权。认证端点使用 HTTPS，CLI 拒绝跳转。部署需在受信 TLS 入口传递协议，后端 HTTP 监听应保持私有。密码只用于此次 HTTPS 请求正文及进程内存，错误响应、进程参数和拒绝事件均不含密码。签发的 Ed25519 授权只有 30 秒有效期，绑定组织、安装、端点对应的安装令牌摘要、操作和随机挑战。Agent 以登记的策略公钥验证。每次调用只产生并消费一个新挑战，不接受外部传入或保存过的授权。

平台离线、纯离线安装、旧身份缺少组织或策略公钥、机器配置损坏、HTTPS 校验失败时，本地产品卸载拒绝。离线没有平台密码验证器。系统管理员仍能直接使用 OS 管理工具进行正常维护和卸载。远程批准后签名的卸载走独立命令通道，无需本地密码。补报或清理时，操作系统可以删除 Agent 和用户缓冲。本实现没有常驻的卸载验证进程。

## 2. 拒绝告警与补报

拒绝事件只带事件 ID、操作、固定原因和时间。升级后的机器 daemon 默认监听 `127.0.0.1:40331`，在安装身份目录内持久化自己的副本，随后通过既有事件队列与认证流上传。监听器无需 YAML 开关。Daemon 与平台断连时仍可接收本机事件。普通进程还写自己的 `~/.axivow/uninstall-denials.jsonl`，两份使用同一事件 ID。Daemon 离线或端口被占时，用户缓冲供恢复后补报。已有配置缺少 `event_spool_glob` 时，daemon 仍查找安装器默认用户目录（Windows 的 `C:\Users`、Linux 的 `/home`、macOS 的 `/Users`）。自定义用户目录依赖现有 `state.event_spool_glob`。历史普通 Hook 缓冲仍使用原有采集规则。已提权请求优先用受保护的安装身份目录作为本地缓冲。

Daemon 拒绝不符合固定结构的内容。读取用户缓冲限制在用户目录内，只提取拒绝字段。读失败保留游标并记录日志。写入失败返回错误，IPC 与本地副本均失败时 CLI 明确报错。连接恢复后的双份和重放按 `(installation_id,event_id)` 去重，对应告警只投影一次。用户可修改或删除自己的缓冲。回环入口限速，任一本地进程都可以产生同类拒绝遥测，该事件无法证明进程身份。系统管理员可删除受保护副本。两处都无法持久化或缓冲在恢复前被删除时，平台可能得不到事件。

## 3. 远程完成状态与验收入口

| 事件 | 平台解释 |
| --- | --- |
| HTTP 创建动作 | 请求等待审批。端点状态不变 |
| 有效审批、签名并投递 | 动作记录派发。确认收件后端点进入卸载中 |
| 服务注销失败 | 卸载失败，保留诊断原因 |
| Agent 完成现阶段清理 | `PARTIAL`。仍需验证服务和进程退出，平台保留安装令牌 |
| 旧式成功或端点自己回报 `VERIFIED` | 归为待核验。旧进程无法证明自己的退出 |
| 确认收件后最后回报丢失 | 心跳超时显示失联。无成功证据 |
| 独立证据 | 保留既有已核验状态与令牌清理事务。本轮没有独立采集和自动状态转换入口 |

Linux 的 systemd unit 文件消失只能证明文件清理。Windows SCM 删除可能等待服务进程退出或重启，macOS 的 `bootout` 在回报后执行，两者保留未完成状态。以下是授权测试 VM 中的退出后只读核验入口，须分别确认服务、进程和安装文件，记录动作 ID、观测时间与原始结果。命令出错或证据有缺项时，仍保留待核验。

- Linux 使用 `systemctl show axivow-agent.service -p LoadState -p ActiveState -p MainPID`，检查 unit 不存在、无活动 PID，并以 `pgrep -af 'axivow-agent|axivow-launch'` 和安装目录检查复核进程、二进制。
- macOS 使用 `sudo launchctl print system/com.axivow.agent` 检查系统服务，退出后用 `pgrep -af 'axivow-agent|axivow-launch'` 及安装目录检查复核进程、二进制。
- Windows 在退出或按需重启后运行 `sc.exe query AxivowAgent`（不存在为 1060）、`Get-Process axivow-agent -ErrorAction SilentlyContinue`、`Get-ScheduledTask -TaskName 'AxivowAgent*'`、`Test-Path 'C:\Program Files\Axivow\axivow-agent.exe'`。

## 4. 可复现验证

### Windows Go 与 PostgreSQL

Windows amd64，Go `1.26.10`，MSYS2 UCRT GCC `16.2.0`，PostgreSQL `16.2`。使用独立的 PostgreSQL 数据目录和回环端口。PG 在此 Windows 主机以 `SQL_ASCII` 初始化，`UTF8` 在先前尝试中受本机用户名编码影响。下列命令从仓库根目录运行，夹具目录用于全新测试实例或本轮已停止的专用实例。使用前通过 `Get-NetTCPConnection -LocalPort 55491 -State Listen` 确认端口无监听。实例启动后，监听 PID 应与夹具的 `data/postmaster.pid` 第一行相同。

```powershell
$pg = Join-Path $env:LOCALAPPDATA 'Programs/pgsql-embed/bin'
$fixture = 'F:/ocr/Axivow/uninstall-item6-pg'
$logs = 'F:/ocr/Axivow/uninstall-item6-go'
New-Item -ItemType Directory -Path $fixture,$logs -Force | Out-Null
$env:TMP = $logs
$env:TEMP = $logs
$env:GOTMPDIR = $logs
$env:CC = 'C:/msys64/ucrt64/bin/gcc.exe'
$env:PATH = 'C:\msys64\ucrt64\bin;' + $env:PATH
$env:CGO_ENABLED = '1'
$env:AXIVOW_UNINSTALL_FIXTURE_PORT = '55491'
if (-not (Test-Path "$fixture/data/PG_VERSION")) {
  & "$pg/initdb.exe" -D "$fixture/data" -U postgres -A trust --no-locale -E SQL_ASCII
  if ($LASTEXITCODE) { throw 'initdb failed' }
}
& "$pg/pg_ctl.exe" -D "$fixture/data" -l "$fixture/postgres.log" -o '-p 55491 -h 127.0.0.1' -w start
if ($LASTEXITCODE) { throw 'fixture start failed' }
try {
  go test ./agent/cmd/axivow-agent ./agent/internal/platform ./backend/internal/transport/http ./backend/internal/transport/agentgrpc ./backend/internal/runtime ./internal/uninstallauth -count=1 2>&1 | Tee-Object "$logs/packages-final.log"
  if ($LASTEXITCODE) { throw 'Go package test failed' }
  go test ./agent/internal/app ./agent/internal/runtime -run 'Uninstall|TestEventSpoolPathsIncludesGlob|Purge' -count=1 -v 2>&1 | Tee-Object "$logs/uninstall-targeted.log"
  if ($LASTEXITCODE) { throw 'Targeted uninstall test failed' }
  go test ./backend/internal/storage/postgres -run '^TestIsolatedUninstallLifecycleAndOfflineDenialReplay$' -count=1 -v 2>&1 | Tee-Object "$logs/postgres-test.log"
  if ($LASTEXITCODE) { throw 'PostgreSQL test failed' }
} finally {
  & "$pg/pg_ctl.exe" -D "$fixture/data" -m fast -w stop
}
```

- 通过。`TestLocalUninstallAuthorizationIsolatedPostgres` 向本地 TLS HTTP 入口发送测试凭据，检查真实登记令牌、bcrypt 拒绝错误密码和成功签发目标绑定授权。`TestLocalUninstallRequiresPasswordEvenWhenElevated` 检查两个 CLI 入口的有效提权与有效密码是独立条件，覆盖缺失、错误、取消、超时、重放、错误组织、错误安装或端点令牌、错误操作。`TestUninstallCredentialPromptRejectsRedirectedInput` 使用真实管道验证非交互输入不进入密码流程。
- 通过。远程签名命令在无审批 ID 时拒绝，附批准 ID 后到达统一 purge 替身。组合的 gRPC 用例验证只有有效批准才投递。清理延迟、服务移除失败、失联、旧成功回报及晚到回执均有状态回归。PostgreSQL 生命周期用例实际写入并回读动作、端点和告警，验证离线事件重放只生成一次告警，内部明确核验的事务同时清除令牌。该事务用例直接提供核验证据，不代表 Agent 已能独立核验自己退出。
- 通过。回环入口及本地缓冲覆盖接收、失败回退和缓存读写失败，数据库验证重复事件去重。卸载筛选测试在 Windows 跳过用 `chmod` 制造拒绝的既有用例。默认需要 `5432` 的通用 PostgreSQL 夹具没有启动。上述两个显式测试真实使用 `55491`。
- 全量 `go test ./agent/internal/app ./agent/internal/runtime -count=1` 有已存在的 Windows 失败。本轮修复阻塞编译的 `syscall.Kill` 用法。在同环境从 `git archive --format=tar -o <绝对路径> b7f2135 agent api go.mod go.sum configs` 解包，先用原样基线重现编译失败，再仅在基线的测试文件应用同一行兼容补丁运行同一命令。两边均报告权限模式、Hook/Mods 实例标识、Windows 文件共享冲突及自保护用例失败，参见 `packages.log`、`baseline-original.log` 和 `baseline-compat.log`。
- 通过。分别设 `CGO_ENABLED=0`，设置 `GOOS/GOARCH` 为 `windows/amd64`、`linux/amd64`、`darwin/arm64`，运行 `go build -o <独立绝对输出路径> ./agent/cmd/axivow-agent`。三份可执行文件位于 `$logs`。交叉构建不执行 Unix 服务管理器。

### 前端

Node `24.15.0`、npm `11.12.1`、Playwright `1.64.1`。在 `frontend` 运行 `npm ci --no-audit --no-fund`（使用已跟踪锁文件）、`npx --no-install max setup`、`npm run tsc`、`npm run build`，均通过。运行 `npx playwright install chromium`，开启 `python -m http.server 8000 --bind 127.0.0.1 --directory dist`，随后在另一终端运行 `npm run e2e -- uninstall.spec.ts --workers=1`。浏览器的 API 流量全由用例模拟，外部请求被阻断。两条用例通过，验证各清理状态、授权账号提交后等待审批及只读账号没有卸载按钮。日志为 `$logs/frontend-build.log`、`$logs/tsc.log` 与 `$logs/playwright.log`。首次浏览器试跑缺统计接口的模拟字段，补齐后复跑通过。

根目录未跟踪 `package.json` 和 `pnpm-lock.yaml` 均早于本轮，文件时间为 `2026-12-05 00:48:38`。Git 无法证明来源，前端安装使用 `frontend/package-lock.json`。两个根文件原样留在工作树，未纳入提交。审阅报告内容保持原样。

## 5. 最小示例与验证边界

正例为上面的 `go test ./backend/internal/transport/http -run '^TestLocalUninstallAuthorizationIsolatedPostgres$' -count=1 -v`，需要启动隔离 PostgreSQL。测试在回环 TLS 上接受有效平台密码，并校验一次性授权绑定的目标。最小反例为 `go test ./agent/cmd/axivow-agent -run 'TestLocalUninstallRequiresPasswordEvenWhenElevated/elevated_missing_password|TestUninstallCredentialPromptRejectsRedirectedInput' -count=1 -v`。已提权标志为真时，缺密码仍在调用卸载前终止。请求重放、跨组织与跨端点在同组测试中拒绝。

仅在新建测试 VM 上执行真实正例。在 Linux 或 macOS 运行 `sudo /opt/axivow/axivow-agent purge --require-password --config /etc/axivow/agent.yaml`，在管理员 PowerShell 运行 `& 'C:\Program Files\Axivow\axivow-agent.exe' purge --require-password --config 'C:\ProgramData\Axivow\agent.yaml'`。用登记的隔离 HTTPS 平台和测试管理员密码验证。反例在同一提权终端给错密码或取消，观察退出码非零、Agent 未清理和拒绝告警。macOS 安装路径以安装器实际 `INSTALL_DIR` 为准。

未执行原生 UAC/sudo/无回显交互、Windows SCM 和重启后文件删除、macOS launchd、Linux systemd 实机卸载，或跨真实网络的 daemon 补报。完整控制通路由隔离 HTTP/PostgreSQL 测试、Agent/服务替身、队列回归及浏览器应用测试分段覆盖。历史端点状态未回填。发布、部署及线上操作不在此验收范围。
