# Axivow 卸载验收

卸载有三个独立事实。审批授权派发，人工报告记录观察，机器回报记录执行阶段。
输入是已派发动作、管理员报告或明确撤销请求。输出是动作状态、审计记录和凭据状态。
不变量是人工输入不推进机器清理状态，撤销只清除派发时绑定的凭据。
报告缺字段、错目标或过期时拒绝。连接中断、缺证据或待重启时保留实际阶段。

第三轮复验冻结于 `533da5a45eaa9639d35b3cb7e8571295c1e569e2`。[独立审阅](REVIEW.md) 指出旧终验路径的证据缺口。复杂技术顾问未给出裁定。本轮按总指挥在 `msg_4cd73b86ac15` 的决定实施。验证日期为 2026-12-05。

## 1. 本地权限与复现

`b7f2135` 的 `authorizeMachinePurge(true, ...)` 直接成功，且 `uninstall` 集成入口不同样检查密码。旧 Windows 下载脚本先停止、删除服务及任务，再调用 `purge`。在该基线的测试替身中，Linux 注销服务成功时，只要文件检查通过，进程退出前便能发送 `VERIFIED`。更早基线 `c07c523` 曾在服务移除失败前发送成功，保留了该反例的回归。在 `b7f2135` 的隔离副本（仅有下述 Windows 测试编译兼容补丁）运行 `go test ./agent/cmd/axivow-agent ./agent/internal/app -run 'TestMachineUninstallPrivilegeGate|TestRemoteUninstallUsesUnifiedPurge' -count=1 -v`，两条旧断言通过，分别证实已提权无需密码以及运行中的报告进程可以声称已核验。日志为 `$logs/baseline-uninstall.log`。

三个受支持 OS 的 `purge` 和 `uninstall` 都在任何清理前检查有效系统管理员权限，并要求在控制台输入当前有 `endpoints:revoke` 权限的平台管理员账号密码。控制台密码无回显。参数、环境变量、重定向 stdin、`yes`、已提权令牌和浏览器已有会话均不能授权。`purge --dry-run` 无删除权限要求。Windows 下载脚本只调用带 `--require-password` 的 `purge`，旧二进制会拒绝未知选项。机器配置使用安装脚本的固定路径，`--config` 只影响清理路径，无法选择认证服务器。

认证使用注册的 Agent Bearer 识别实际组织、端点和安装，用现有 bcrypt、角色权限和限速验证密码。已禁用、必须先改密的账户以及无卸载权限的账户不能授权。认证端点使用 HTTPS，CLI 拒绝跳转。默认只认后端 TLS。经专用代理终止 TLS 时，配置 `local_uninstall_trusted_tls_proxy_ips`，并确保代理覆盖 X-Forwarded-Proto、后端链路仅可由受信代理访问。服务器按连接对端精确地址匹配，拒绝伪造源或多值头。密码只用于此次 HTTPS 请求正文及进程内存，错误响应、进程参数和拒绝事件均不含密码。签发的 Ed25519 授权只有 30 秒有效期，绑定组织、安装、端点对应的安装令牌摘要、操作和随机挑战。Agent 以登记的策略公钥验证。每次 CLI 调用在一次交互后生成 32 字节随机挑战。耗尽、短读或读错会阻止凭据交换。服务端验密后原子登记 `(installation_id, nonce_bytes)`，登记成功后才签发。同一安装上的同一挑战只能签发一次，大小写变体也占同一个键。记录保留至安装记录删除，因为旧请求没有可信签发时间。客户端只在本次调用内验证和消费响应。签发响应丢失后重新交互生成新挑战，过期凭证和无新鲜认证的调用仍拒绝。持有正确密码与有效设备令牌的人可重新认证新挑战。

平台离线、纯离线安装、旧身份缺少组织或策略公钥、机器配置损坏、HTTPS 校验失败时，本地产品卸载拒绝。离线没有平台密码验证器。系统管理员仍能直接使用 OS 管理工具进行正常维护和卸载。远程批准后签名的卸载走独立命令通道，无需本地密码。补报或清理时，操作系统可以删除 Agent 和用户缓冲。本实现没有常驻的卸载验证进程。

## 2. 拒绝告警与补报

拒绝事件只带事件 ID、操作、固定原因和时间。升级后的机器 daemon 默认监听 `127.0.0.1:40331`，在安装身份目录内持久化自己的副本，随后通过既有事件队列与认证流上传。监听器无需 YAML 开关。Daemon 与平台断连时仍可接收本机事件。普通进程还写自己的 `~/.axivow/uninstall-denials.jsonl`，两份使用同一事件 ID。Daemon 离线或端口被占时，用户缓冲供恢复后补报。已有配置缺少 `event_spool_glob` 时，daemon 仍查找安装器默认用户目录（Windows 的 `C:\Users`、Linux 的 `/home`、macOS 的 `/Users`）。自定义用户目录依赖现有 `state.event_spool_glob`。历史普通 Hook 缓冲仍使用原有采集规则。已提权请求优先用受保护的安装身份目录作为本地缓冲。

Daemon 拒绝不符合固定结构的内容。读取用户缓冲限制在用户目录内，只提取拒绝字段。读失败保留游标并记录日志。写入失败返回错误，IPC 与本地副本均失败时 CLI 明确报错。连接恢复后的双份和重放按 `(installation_id,event_id)` 去重，对应告警只投影一次。用户可修改或删除自己的缓冲。回环入口限速，任一本地进程都可以产生同类拒绝遥测，该事件无法证明进程身份。系统管理员可删除受保护副本。两处都无法持久化或缓冲在恢复前被删除时，平台可能得不到事件。

## 3. 派发、观察和撤销

| 输入或事件 | 当前结果 |
| --- | --- |
| 端点页申请卸载 | `POST /endpoints/{id}/uninstall-jobs` 创建审批。端点状态保持原值。文中 API 路径均以 `/api/v1` 开头。 |
| 审批通过后签名派发 | gRPC 以认证连接的组织、端点、安装 ID 和 token 摘要绑定动作。已派发与端点确认收件分开记录。 |
| 收件、执行、错误或失联 | 端点回报进入对应阶段。心跳过期可产生失联状态，后续有效心跳可以恢复联机证据。 |
| Agent 自报成功、旧 `VERIFIED` 或等待重启 | 保留部分完成或待核验。等待重启随端点回报独立显示。 |
| 人工报告 | 旧的 `GET/POST /endpoints/{id}/uninstall-jobs/{action}/verification` 保留。提交写入动作时间线和安全审计，记录管理员、提交时间、组织、端点、动作、安装与报告内容。状态和凭据保持原值。 |
| 明确撤销派发凭据 | `POST /endpoints/{id}/uninstall-jobs/{action}/revoke` 提交 `installation_id`。按派发快照比较并清除凭据，和审计、时间线一起提交。原整端点身份撤销仍通过 `POST /endpoints/{id}/revoke` 操作。 |

旧反例在冻结版本的 HTTPS 夹具中复现。未调用 OS 采集器，管理员直接提交三个 `absent` 值且声称来源为 `operator_os_postcheck`。旧代码按该字符串接受来源，状态迁移事务将动作改为 `verified`、端点改为 `uninstalled`、清除 token。查询结果为 `verified | uninstalled | t | operator_os_postcheck`，详见 `baseline-http.log` 和 `baseline-http-state.log`。本轮用同形状 JSON 验证端点仍可凭派发 token 认证，动作仍为 `dispatched`。只有单独撤销才清除派发凭据。

采集器读取 systemd、launchd 或 SCM、进程和文件，操作者负责把结果交给平台。仓库现有平台通道没有能把脚本实际执行与结果提交绑定的独立机器采集者。即使脚本真实运行，平台也只知道有权限的账号提交了报告。脚本的 `absent`、`running`、`present` 和 `query_failed` 都是人工观察。观察后同一安装的有效心跳单独显示。不同安装心跳不归到旧派发。撤销期间已经打开的 gRPC 流仍按既有机制定期重验，心跳写入另在数据库内校验当前凭据。

报告和撤销均要求 `endpoints:revoke`、会话和 CSRF。报告须绑定组织、动作、端点、安装、OS、派发时间和状态版本，观察时间在派发之后且距平台当前时间不超过 15 分钟。同一操作者的相同提交在动作行锁下去重，状态版本已变化也能重试相同报告。不同的旧报告返回 409。撤销只匹配派发安装中的原凭据版本。已清除的凭据重试返回 `already_revoked`，安装不存在、未记录派发凭据或凭据已更换时拒绝。旧动作的撤销无法清除另一安装或重登记后的 token。终端已离线也可撤销，平台会阻止用旧凭据重新连接。

### 操作与最小反例

1. 在获准使用的测试 VM 上，从「响应动作 → 卸载动作详情」下载采集目标。通过登记时记录的测试终端和安装 ID 核对主机身份。复制 `test/uninstall/collect_evidence.py` 与目标 JSON 到 VM 的 Agent 安装目录之外。
2. 在独立管理员终端运行 `sudo python3 -B collect_evidence.py uninstall-target.json > evidence.json`，Windows 管理员 PowerShell 运行 `python -B collect_evidence.py uninstall-target.json | Set-Content -Encoding utf8 evidence.json`。对清单里的自定义安装路径重复传入 `--extra-path <绝对路径>`。代码检查安装器采用的服务、任务、进程名与默认路径。重命名进程、当前安装清单之外的文件和共享 Hook 条目需要现场另查。采集时必须能确认目标机身份。
3. 点击「提交人工报告」，粘贴 `evidence.json`。报告时间线显示操作人、观察结果与时间，仍在运行、查询失败和等待重启可以照实记录。脚本不会根据残留路径推断等待重启。Windows 重启安排以端点回报或管理员现场观察为依据。
4. 需要禁用旧凭据时，点击「撤销派发凭据」，核对安装 ID 并确认。详情页独立展示凭据状态与清理状态。

最小正常示例为 `TestLocalUninstallAuthorizationIsolatedPostgres` 中的已派发动作、人工报告、显式撤销顺序。最小反例为同一用例的人工全 `absent` 报告与缺字段变体。前者只能进审计，后者返回 400。补充测试覆盖错目标、过期、重复与并发。HTTP 测试验证同请求重复，密码挑战测试另模拟丢失响应后的重试。已提权无密码反例见 `TestLocalUninstallRequiresPasswordEvenWhenElevated`。

### 历史迁移

迁移 90 将没有独立机器证据的旧成功卸载重分类为 `partial` 和 `uninstall_unconfirmed`，保留原始结果，并添加动作事件及端点修订审计。详情时间线显示原状态和来源。历史上清除的凭据不重建，确认仍需管理的设备通过现有受控登记恢复。历史派发没有凭据快照时只能记录观察，不能用新接口撤销当前凭据。迁移回滚保留修正记录。卸载分支包含 89 和 90，版本分支的迁移编号 89 冲突由总指挥在本地集成处理，尚未合并验证。

隔离 PostgreSQL 中，迁移前复现的旧人工记录与先前夹具数据共 21 条旧 `verified` 动作。查询得到 21 条 `partial`、21 个修正事件、13 条端点修正审计。原凭据缺失仍保留，日志为 `round4-migration-state.log`。

## 4. 可复现验证

日志目录为 `F:/ocr/Axivow/uninstall-item6-round4`。工具为 Windows Go 1.26.10、UCRT GCC 16.2.0、PostgreSQL 16.2、Node 24.15.0、npm 11.12.1、Python 3.11.0、Playwright 1.64.1。

### Go、HTTPS 与 PostgreSQL

从仓库根目录在 PowerShell 运行。夹具只使用回环 55491，先核对没有其他监听或现有 PID 文件。已有专用目录可以按下列归属校验后重用。新目录由 PostgreSQL 建在受控位置。

~~~powershell
$logs = 'F:/ocr/Axivow/uninstall-item6-round4'
$pg = 'F:/tmp/pgsql/pgsql/bin'
$data = 'F:/ocr/Axivow/uninstall-item6-pg/data'
if ((Test-Path "$data/postmaster.pid") -or (Get-NetTCPConnection -LocalPort 55491 -State Listen -ErrorAction SilentlyContinue)) { throw 'fixture in use' }
if (!(Test-Path "$data/PG_VERSION")) {
  & "$pg/initdb.exe" -D $data -U postgres -A trust --encoding=SQL_ASCII --no-locale
}
& "$pg/pg_ctl.exe" -D $data -l "$logs/postgres-round4.log" -o '-p 55491 -h 127.0.0.1' -w start
$dbPid = [int](Get-Content "$data/postmaster.pid" -TotalCount 1)
if ((Get-NetTCPConnection -LocalPort 55491 -State Listen).OwningProcess -ne $dbPid) { throw 'fixture ownership mismatch' }
(Get-Process -Id $dbPid).Path
$env:CGO_ENABLED = '1'
$env:CC = 'C:/msys64/ucrt64/bin/gcc.exe'
$env:Path = 'C:/msys64/ucrt64/bin;' + $env:Path
$env:TEMP = $env:TMP = $env:GOTMPDIR = $logs
$env:AXIVOW_UNINSTALL_FIXTURE_PORT = '55491'
go test ./agent/cmd/axivow-agent ./agent/internal/app ./agent/internal/platform ./backend/internal/runtime ./backend/internal/transport/agentgrpc ./backend/internal/transport/http ./backend/internal/storage/postgres ./internal/uninstallauth -run 'Uninstall|Purge' -count=3 -v
go test ./agent/cmd/axivow-agent ./agent/internal/platform ./backend/internal/runtime ./backend/internal/transport/agentgrpc ./backend/internal/transport/http ./internal/uninstallauth -count=1
python -B -m unittest discover -s test/uninstall -p test_collect_evidence.py -v
if ((Get-NetTCPConnection -LocalPort 55491 -State Listen).OwningProcess -ne $dbPid) { throw 'fixture changed' }
& "$pg/pg_ctl.exe" -D $data -m fast -w stop
~~~

| 范围 | 退出码与结果 | 日志 |
| --- | --- | --- |
| 上述定向 Go 测试 | 0，三次。含密码挑战并发与重试、TLS 代理信任、普通请求拒绝及补报去重、人工报告与凭据撤销。Windows chmod 故障注入和默认 5432 的非卸载测试跳过。 | `round4-go-final.log` |
| 上述六个 Go 包 | 0。覆盖原生 Windows 编译、隔离 HTTPS 和 PostgreSQL。 | `round4-packages.log` |
| `go test ./agent/internal/app ./agent/internal/runtime ./backend/internal/config -count=1` | 当前与冻结版本均为 1。21 条失败项含子用例，名称相同。出错范围是 Windows 路径、权限、事件身份、文件并发和自保护。 | `round4-full-selected.log`、`round4-frozen-selected.log` |
| 上述 Python 单元测试 | 0，两条。覆盖运行中的服务与进程、查询失败、残留路径及目标字段。 | `round4-collector.log` |
| `go build -o <隔离绝对输出> ./agent/cmd/axivow-agent` | 0，`CGO_ENABLED=0` 下 `windows/amd64`、`linux/amd64`、`darwin/arm64` 各一次。 | `round4-target-exits.log` |

全包对照通过 `git archive --format=tar -o <隔离 tar> 533da5a agent api backend internal configs go.mod go.sum` 导出冻结版本，在相同环境和临时目录运行，未开启 5432 通用夹具。

### 前端

从 `frontend` 运行。重建依赖用 `npm ci --no-audit --no-fund`。本轮使用既有锁文件安装结果。

~~~powershell
npx --no-install max setup
npm run biome:lint
npm run tsc
npm run build
python -m http.server 8000 --bind 127.0.0.1 --directory dist
~~~

确认 `127.0.0.1:8000/runtime/actions/` 由专用 Python 进程返回 200，再从另一终端运行 `npm run e2e -- uninstall.spec.ts --workers=1 --output=F:/ocr/Axivow/uninstall-item6-round4/playwright-results`，结束后停止该静态服务器。本轮使用日志目录的 `run_browser.py` 启动与关闭其子进程，直连回环就绪检查排除了系统代理。生成类型、lint、完整类型检查、构建和 Playwright 均退出 0。Lint 有 5 条既有警告。Chromium 三条用例通过，覆盖端点状态、申请权限、详情页人工报告、后续心跳与单独撤销。浏览器使用模拟 API，API 事务由实际 HTTPS/PostgreSQL 夹具覆盖。见 `round4-frontend-exits.log`、`round4-frontend-ready.log`、`round4-playwright.log` 和 `round4-frontend-stop.log`。

根目录未跟踪的 `package.json` 与 `pnpm-lock.yaml` 在前轮已存在。Git 无法证明来源，保持原样。`REVIEW.md` 由 reviewer 维护。

## 5. 原生环境与未验证项

| 平台 | 本轮实际覆盖 | 所需原生验证 |
| --- | --- | --- |
| Windows | 原生编译、替身服务与临时路径、回环 TLS 和隔离 PostgreSQL。主机无可确认的可处置来宾环境。 | SCM 禁用、删除、服务退出和重启后延迟目录删除。管理员真实控制台确认密码无回显与错误输入拒绝。 |
| Linux | 目标构建及 systemd 替身。WSL 命令退出 0 且无已登记实例。 | 检查结果回报与 `systemctl --no-block stop` 的实际顺序、服务 cgroup 退出、unit 清除和待核验状态。 |
| macOS | 目标构建。没有可确认的来宾环境。 | launchd `bootout`、服务进程退出、文件清理和独立管理员报告。 |

未找到 Docker、Podman、Hyper-V `Get-VM`、VirtualBox、VMware 或 Windows Sandbox 的可用入口。`vmcompute` 运行仅说明服务存在。`hcsdiag list` 退出 `-2143878885`。详见 `native-discovery.log`。原生服务和真实控制台交互尚未证明。

在单独登记的测试 VM 上运行 `sudo /opt/axivow/axivow-agent purge --require-password --config /etc/axivow/agent.yaml`，Windows 管理员 PowerShell 运行 `& 'C:\Program Files\Axivow\axivow-agent.exe' purge --require-password --config 'C:\ProgramData\Axivow\agent.yaml'`。macOS 使用安装器实际目录。用同一已提权终端验证合法密码、错误密码和取消，再用无终端进程验证拒绝。断开测试平台后尝试拒绝路径，恢复连接后查验唯一告警。远程正例从重新安装的测试实例发起独立审批，查看派发、确认、结束回报，随后从 OS 管理终端采集服务、进程和文件。另跑一次断连与必要的获准重启，查看动作保持实际阶段。测试只使用隔离实例与一次性测试账号。

本地冻结 SHA 和文件清单由提交回报提供。
