# Axivow 卸载验收

本轮以 `b7f2135` 为基线，复核 [独立审阅](REVIEW.md)。验证日期为 2026-12-05。Windows 主机只使用临时文件、替身服务管理器、模拟浏览器 API 和隔离回环数据库。验证记录不涉及真实端点或线上状态。

## 1. 本地权限与复现

`b7f2135` 的 `authorizeMachinePurge(true, ...)` 直接成功，且 `uninstall` 集成入口不同样检查密码。旧 Windows 下载脚本先停止、删除服务及任务，再调用 `purge`。在该基线的测试替身中，Linux 注销服务成功时，只要文件检查通过，进程退出前便能发送 `VERIFIED`。更早基线 `c07c523` 曾在服务移除失败前发送成功，保留了该反例的回归。在 `b7f2135` 的隔离副本（仅有下述 Windows 测试编译兼容补丁）运行 `go test ./agent/cmd/axivow-agent ./agent/internal/app -run 'TestMachineUninstallPrivilegeGate|TestRemoteUninstallUsesUnifiedPurge' -count=1 -v`，两条旧断言通过，分别证实已提权无需密码以及运行中的报告进程可以声称已核验。日志为 `$logs/baseline-uninstall.log`。

三个受支持 OS 的 `purge` 和 `uninstall` 都在任何清理前检查有效系统管理员权限，并要求在控制台输入当前有 `endpoints:revoke` 权限的平台管理员账号密码。控制台密码无回显。参数、环境变量、重定向 stdin、`yes`、已提权令牌和浏览器已有会话均不能授权。`purge --dry-run` 无删除权限要求。Windows 下载脚本只调用带 `--require-password` 的 `purge`，旧二进制会拒绝未知选项。机器配置使用安装脚本的固定路径，`--config` 只影响清理路径，无法选择认证服务器。

认证使用注册的 Agent Bearer 识别实际组织、端点和安装，用现有 bcrypt、角色权限和限速验证密码。已禁用、必须先改密的账户以及无卸载权限的账户不能授权。认证端点使用 HTTPS，CLI 拒绝跳转。默认只认后端 TLS。经专用代理终止 TLS 时，配置 `local_uninstall_trusted_tls_proxy_ips`，并确保代理覆盖 X-Forwarded-Proto、后端链路仅可由受信代理访问。服务器按连接对端精确地址匹配，拒绝伪造源或多值头。密码只用于此次 HTTPS 请求正文及进程内存，错误响应、进程参数和拒绝事件均不含密码。签发的 Ed25519 授权只有 30 秒有效期，绑定组织、安装、端点对应的安装令牌摘要、操作和随机挑战。Agent 以登记的策略公钥验证。每次 CLI 调用在一次交互后生成 32 字节随机挑战。耗尽、短读或读错会阻止凭据交换。服务端验密后原子登记 `(installation_id, nonce_bytes)`，登记成功后才签发。同一安装上的同一挑战只能签发一次，大小写变体也占同一个键。记录保留至安装记录删除，因为旧请求没有可信签发时间。客户端只在本次调用内验证和消费响应。签发响应丢失后重新交互生成新挑战，过期凭证和无新鲜认证的调用仍拒绝。持有正确密码与有效设备令牌的人可重新认证新挑战。

平台离线、纯离线安装、旧身份缺少组织或策略公钥、机器配置损坏、HTTPS 校验失败时，本地产品卸载拒绝。离线没有平台密码验证器。系统管理员仍能直接使用 OS 管理工具进行正常维护和卸载。远程批准后签名的卸载走独立命令通道，无需本地密码。补报或清理时，操作系统可以删除 Agent 和用户缓冲。本实现没有常驻的卸载验证进程。

## 2. 拒绝告警与补报

拒绝事件只带事件 ID、操作、固定原因和时间。升级后的机器 daemon 默认监听 `127.0.0.1:40331`，在安装身份目录内持久化自己的副本，随后通过既有事件队列与认证流上传。监听器无需 YAML 开关。Daemon 与平台断连时仍可接收本机事件。普通进程还写自己的 `~/.axivow/uninstall-denials.jsonl`，两份使用同一事件 ID。Daemon 离线或端口被占时，用户缓冲供恢复后补报。已有配置缺少 `event_spool_glob` 时，daemon 仍查找安装器默认用户目录（Windows 的 `C:\Users`、Linux 的 `/home`、macOS 的 `/Users`）。自定义用户目录依赖现有 `state.event_spool_glob`。历史普通 Hook 缓冲仍使用原有采集规则。已提权请求优先用受保护的安装身份目录作为本地缓冲。

Daemon 拒绝不符合固定结构的内容。读取用户缓冲限制在用户目录内，只提取拒绝字段。读失败保留游标并记录日志。写入失败返回错误，IPC 与本地副本均失败时 CLI 明确报错。连接恢复后的双份和重放按 `(installation_id,event_id)` 去重，对应告警只投影一次。用户可修改或删除自己的缓冲。回环入口限速，任一本地进程都可以产生同类拒绝遥测，该事件无法证明进程身份。系统管理员可删除受保护副本。两处都无法持久化或缓冲在恢复前被删除时，平台可能得不到事件。

## 3. 远程状态与独立终验

| 事件 | 平台状态与意义 |
| --- | --- |
| HTTP 创建动作 | 请求等待审批，端点状态不变 |
| 有效审批后发出绑定安装的签名帧 | 动作记录已派发，区别于端点确认收件 |
| 端点确认收件 | 端点进入卸载中 |
| 服务注销或清理失败 | 保留失败原因与已有清理结果 |
| Agent 完成现阶段清理 | `PARTIAL`，保留安装令牌。Windows 已登记重启后删除时附有 `pending_reboot` |
| 旧式成功或 Agent 自报 `VERIFIED` | 归为待核验 |
| 收件后失去心跳和最终回报 | 显示失联，仍须独立核验 |
| 合格的独立终验 | 动作、证据、审计与该安装令牌撤销同事务提交。同一端点还有有效安装时保留其端点状态和令牌 |

Linux 在发送清理结果后以 `systemctl --no-block stop axivow-agent.service` 排队停止。进程仍在 unit 的 cgroup 内，等待自己的停止作业可能死锁。终验另外要求 systemd 观察到 `LoadState=not-found`、`ActiveState=inactive`、`MainPID=0`。macOS 在回报后 `bootout`，Windows 先禁用并登记 SCM 删除，服务处理器退出后由 SCM 完成。仍运行、服务查询失败或安装路径仍存在时保留待核验。Windows 延迟删除需要在获准重启后重新采集。

### 在授权的隔离 VM 上提交终验

1. 平台管理员在动作页取得已派发的卸载动作 ID 和端点 ID。在发命令前通过受信资产清单或测试 VM 控制台核对目标机器与安装 ID。卸载后身份文件可能消失，核对依赖已有设备映射。
2. 在已登录平台的同源浏览器控制台读取派发记录，保存为 `target.json`。所用会话需有 `endpoints:revoke` 权限。

~~~js
const path = '/api/v1/endpoints/<endpoint-id>/uninstall-jobs/<action-id>/verification';
const response = await fetch(path);
if (!response.ok) throw Error(String(response.status));
console.log(JSON.stringify(await response.json()));
~~~

3. 从受信工作站把收集器与目标 JSON 复制到 VM 中 Agent 安装目录之外。用独立 OS 管理员进程采集。收集器枚举系统服务、进程和默认安装文件。对实际安装清单中的自定义二进制、配置、状态和其他 Axivow 专有残留路径，重复传入 `--extra-path <绝对路径>`。共享的 Hook 配置等需按实际使用者复核 Axivow 条目，配置文件本身可合法保留。任一检查发现残留、权限不足、查询失败或目标与机器无法核对时，停止提交。以下命令只读取系统状态。

~~~sh
sudo python3 -B collect_evidence.py target.json > evidence.json
~~~

~~~powershell
python -B collect_evidence.py target.json | Set-Content -Encoding utf8 evidence.json
~~~

4. 由平台管理员复核目标和输出后，在观测后 15 分钟内用同源会话提交。服务器以动作组织、端点、安装、派发时间及当前状态版本核对报告。出于时钟校验，隔离 VM 和平台需使用同步时钟。状态竞争返回 409，重新读取派发记录并重新采集。

~~~js
// 在第 2 步同一个已登录且可信的浏览器控制台执行。
const evidence = /* 粘贴 evidence.json 对象 */ {};
const me = await fetch('/api/v1/auth/me');
if (!me.ok) throw Error(String(me.status));
const { csrf_token } = await me.json();
const result = await fetch(path, {
  method: 'POST',
  headers: {'Content-Type': 'application/json', 'X-CSRF-Token': csrf_token},
  body: JSON.stringify(evidence),
});
console.log(result.status, await result.json());
~~~

终验采用授权管理员的独立现场证明。服务器能核对权限、证据字段、目标和状态版本，不能验证证明人实际所在的主机或防止授权证明人作假。收集器没有自动回传或硬件证明。进程扫描覆盖 Axivow 安装器所用名称，重命名进程和清单外文件需人工检查。浏览器只提供已存在的卸载请求页面，终验从该 API 操作。

### 历史记录核对范围

迁移 89 不重写旧动作，不推断旧派发究竟使用哪个安装，也不重建曾被清掉的摘要。需要复核的历史候选为 `type='uninstall' AND uninstall_installation_id IS NULL` 的旧 `verified` 或 `succeeded` 动作，以及同类动作对应的 `uninstalled` 端点。只读核对示例适用于负责人核准的副本。

~~~sql
SELECT c.id, c.organization_id, e.id AS endpoint_id, e.status,
       c.status AS action_status, a.installation_id, a.token_hash IS NULL AS token_missing
FROM control_actions c
JOIN endpoints e ON e.id::text = c.target_id AND e.organization_id = c.organization_id
LEFT JOIN agent_installations a ON a.endpoint_id = e.id AND a.organization_id = e.organization_id
WHERE c.type = 'uninstall' AND c.target_type = 'endpoint'
  AND c.uninstall_installation_id IS NULL
  AND (c.status IN ('verified', 'succeeded') OR e.status = 'uninstalled');
~~~

逐项比对动作事件、受信设备清单和现场检查。失去令牌且确认应继续管理的设备，走既有受控重新登记流程。旧动作原始审计保留，旧记录不能从本终验接口补造派发绑定。已发出但缺绑定的未结束旧动作同样需要人工核对，必要时由负责人重新发起审批。

## 4. 可复现验证

### Windows Go 与 PostgreSQL

本轮基于 `b05aae3`。Go 1.26.10、MSYS2 UCRT GCC 16.2.0、PostgreSQL 16.2。以下从仓库根目录运行。使用专用数据目录和回环地址。Windows 用户名编码曾使 UTF8 初始化失败，因此专用夹具使用 SQL_ASCII。

~~~powershell
$pg = 'F:/tmp/pgsql/pgsql/bin'
$fixture = 'F:/ocr/Axivow/uninstall-item6-pg'
$logs = 'F:/ocr/Axivow/uninstall-item6-round3'
New-Item -ItemType Directory -Path $fixture,$logs -Force | Out-Null
$env:TMP = $env:TEMP = $env:GOTMPDIR = $logs
$env:CC = 'C:/msys64/ucrt64/bin/gcc.exe'
$env:PATH = 'C:\msys64\ucrt64\bin;' + $env:PATH
$env:CGO_ENABLED = '1'
$env:AXIVOW_UNINSTALL_FIXTURE_PORT = '55491'
if ((Get-NetTCPConnection -LocalPort 55491 -State Listen -ErrorAction SilentlyContinue) -or
    (Test-Path "$fixture/data/postmaster.pid")) { throw 'fixture must be stopped' }
if (-not (Test-Path "$fixture/data/PG_VERSION")) {
  & "$pg/initdb.exe" -D "$fixture/data" -U postgres -A trust --no-locale -E SQL_ASCII
  if ($LASTEXITCODE) { throw 'initdb failed' }
}
& "$pg/pg_ctl.exe" -D "$fixture/data" -l "$fixture/round3-postgres.log" -o '-p 55491 -h 127.0.0.1' -w start
if ($LASTEXITCODE) { throw 'start failed' }
$fixturePID = [int](Get-Content "$fixture/data/postmaster.pid" -TotalCount 1)
$listener = Get-NetTCPConnection -LocalPort 55491 -State Listen
if ($listener.LocalAddress -ne '127.0.0.1' -or $listener.OwningProcess -ne $fixturePID) { throw 'listener ownership mismatch' }
try {
  go test ./backend/internal/transport/http ./backend/internal/storage/postgres ./backend/internal/transport/agentgrpc ./backend/internal/runtime ./agent/cmd/axivow-agent ./agent/internal/platform ./agent/internal/app ./agent/internal/runtime ./internal/uninstallauth -run 'Uninstall|TestEventSpoolPathsIncludesGlob|Purge|Denial' -count=1 -v
  if ($LASTEXITCODE) { throw 'targeted Go tests failed' }
  go test ./backend/internal/storage/postgres -run '^TestIsolatedUninstallLifecycleAndOfflineDenialReplay$' -count=3 -v
  if ($LASTEXITCODE) { throw 'isolated PostgreSQL tests failed' }
} finally {
  & "$pg/pg_ctl.exe" -D "$fixture/data" -m fast -w stop
}
~~~

本轮夹具 PID 为 119872，监听与 `postmaster.pid` 一致。迁移到 89。5432 的共享通用 PostgreSQL 套件未运行。

| 命令或范围 | 本轮结果 | 日志（在 `$logs` 下） |
| --- | --- | --- |
| 上述卸载定向测试 | 通过。Windows 的 chmod 失败注入跳过，通用会话存储夹具未配置 | `targeted-final.log` |
| 上述 PostgreSQL 生命周期 | 通过三次。独立证据只提交一次，不影响同端点另一个安装的令牌。拒绝密码事件补报去重 | `postgres-replay-final.log` |
| `go test ./agent/cmd/axivow-agent ./agent/internal/platform ./backend/internal/transport/http ./backend/internal/transport/agentgrpc ./backend/internal/runtime ./internal/uninstallauth -count=1` | 通过。真实回环 HTTPS、bcrypt、PG 挑战并发及后端重开、HTTP 断连、权限与 CSRF 均在本轮执行 | `packages.log`、`packages-final.log`、`targeted-final.log` |
| `go test ./backend/internal/config -count=1` | 失败。Windows 混用路径分隔符使 `TestGatewayScopedTokenFilesResolve` 失败，基线相同 | `packages-final.log`、`baseline-config.log` |
| `go test ./agent/internal/app ./agent/internal/runtime -count=1` | 失败。当前及基线报告相同八组失败，覆盖权限、事件身份、Windows 文件占用及自保护 | `full-agent.log`、`baseline-full-agent.log` |
| `python -B -m unittest discover -s test/uninstall -p test_collect_evidence.py -v` | 两条通过。临时路径与系统查询替身覆盖运行中、残留文件及无读取权限 | `collector.log` |
| `go build -o <隔离绝对输出> ./agent/cmd/axivow-agent` | `CGO_ENABLED=0` 下，`windows/amd64`、`linux/amd64`、`darwin/arm64` 均通过 | `build-windows-amd64.log` 等 |

基线使用 `git archive --format=tar -o <隔离 tar> b05aae3 agent api internal configs go.mod go.sum`，再单独解包 `b05aae3 backend`，使用同一 Go/GCC 路径与临时目录运行对应全包命令。新 HTTP 用例同时检查目标无最终回报时的独立核验，验证匿名、只读角色、缺 CSRF、重放拒绝及最后端点状态。文件仍在、进程运行、证据过早或跨目标时，状态和令牌保持原值。

### 前端

Node 24.15.0、npm 11.12.1、Playwright 1.64.1、Python 3.11.0。本轮复用前轮由已跟踪 `frontend/package-lock.json` 安装的依赖。重建时在 `frontend` 按顺序运行以下命令。

~~~powershell
npm ci --no-audit --no-fund
npx --no-install max setup
npm run lint
npm run tsc
npm run build
python -m http.server 8000 --bind 127.0.0.1 --directory dist
~~~

确认监听属于启动的 Python 进程，并且 `Invoke-WebRequest -UseBasicParsing http://127.0.0.1:8000/inventory/endpoints/` 返回 200。在另一终端执行 `npm run e2e -- uninstall.spec.ts --workers=1 --output=F:/ocr/Axivow/uninstall-item6-round3/playwright-final-results`，再用 Ctrl+C 停止专用服务器。类型生成、完整类型检查、构建均通过。Lint 保留 5 条已有 warning。两条 Chromium 用例在本轮最后一次运行通过，日志见 `frontend-setup.log`、`frontend-lint.log`、`frontend-tsc.log`、`frontend-build.log`、`frontend-ready-final.log` 和 `playwright-final.log`。浏览器用例模拟 API，验证卸载状态和请求权限。终验 HTTP 由 Go/PG 用例验证。

根目录未跟踪 `package.json` 和 `pnpm-lock.yaml` 早于本轮，文件时间为 2026-12-05 00:48:38。Git 无法证明其来源。两文件原样保留。二审报告保留在工作树。

## 5. 最小示例与验证边界

正例为上面的 `go test ./backend/internal/transport/http -run '^TestLocalUninstallAuthorizationIsolatedPostgres$' -count=1 -v`，需要启动隔离 PostgreSQL。测试在回环 TLS 上接受有效平台密码，并校验一次性授权绑定的目标。最小反例为 `go test ./agent/cmd/axivow-agent -run 'TestLocalUninstallRequiresPasswordEvenWhenElevated/elevated_missing_password|TestUninstallCredentialPromptRejectsRedirectedInput' -count=1 -v`。已提权标志为真时，缺密码仍在调用卸载前终止。请求重放、跨组织与跨端点在同组测试中拒绝。

仅在新建测试 VM 上执行真实正例。在 Linux 或 macOS 运行 `sudo /opt/axivow/axivow-agent purge --require-password --config /etc/axivow/agent.yaml`，在管理员 PowerShell 运行 `& 'C:\Program Files\Axivow\axivow-agent.exe' purge --require-password --config 'C:\ProgramData\Axivow\agent.yaml'`。用登记的隔离 HTTPS 平台和测试管理员密码验证。反例在同一提权终端给错密码或取消，观察退出码非零、Agent 未清理和拒绝告警。macOS 安装路径以安装器实际 `INSTALL_DIR` 为准。

未执行原生 UAC/sudo/无回显交互、Windows SCM 和重启后文件删除、macOS launchd、Linux systemd 实机卸载，或跨真实网络的 daemon 补报。完整控制通路由隔离 HTTP/PostgreSQL 测试、Agent/服务替身、队列回归及浏览器应用测试分段覆盖。历史端点状态未回填。发布、部署及线上操作不在此验收范围。
