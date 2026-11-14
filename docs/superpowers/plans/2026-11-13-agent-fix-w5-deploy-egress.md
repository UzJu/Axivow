# Axivow Agent 生产部署、卸载与网络出口修复方案（W5）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking。

**Goal:** 修复 Endpoint Agent 在生产部署、升级、卸载与主机网络出口上的 P0/P1 缺陷：控制流默认加密且非回环明文 fail fast；安装/升级真正生效并可迁移；卸载（本地 purge 与远程 uninstall）在任何路径下把 hosts/DNS/代理/防火墙恢复到安装前状态；YAML 出口规则与平台模型出口策略不再互相覆盖；systemd 单元权限与 Agent 实际写入一致。

**Architecture:** Agent 侧统一“配置校验 → 单一出口协调器 → 平台执行器”的分层：gRPC 凭据由 `config` 的显式 TLS 语义驱动；nft/pf/netsh 由一个 `egress.Coordinator` 独占一张 Axivow 表（Linux 单表多链），YAML 规则与平台策略作为两个 source 合并渲染；卸载由 `app.Purge` 单实现驱动，CLI `purge` 与远程 `scheduleRemoteCleanup` 共用，先停服务再恢复网络再删文件并逐项报告。安装脚本改为“TLS 默认 + 升级重启 + 加固单元”，删除过期脚本。

**Tech Stack:** Go 1.26.10（根 `go.mod` `go 1.26.0` + `toolchain go1.26.10`）、严格 YAML（`go.yaml.in/yaml/v3`、无环境变量）、`google.golang.org/grpc`、Linux nftables + systemd/systemd-resolved、macOS launchd + pf + networksetup、Windows SCM + netsh + schtasks、sh/plist/unit 文本断言测试。

**Spec:** [Agent 分发与 Hooks](../../architecture/agent-distribution-and-hooks.md)、[首阶段实现细节](../../architecture/phase-1-implementation-details.md)、[部署架构](../../architecture/deployment.md)、[开发协作约定](../../architecture/development-workflow.md)、[Agent 手动验收](../../operations/agent-manual-test.md)。

## Global Constraints

- Agent 为原生安装（Linux 生产首要目标，其次 macOS；Windows 保持既有 SCM/计划任务路径），不进入 Control Plane Compose。
- 配置只来自严格校验的 YAML；禁止环境变量、dotenv、`${VAR}` 插值。CLI 只提供配置文件路径或一次性操作。
- 优先标准库；不新增第三方依赖。Darwin peer credential 使用已在 `go.mod` 的 `golang.org/x/sys`。
- Go 代码 `gofmt`；常规验证 `go test ./...`、`go vet ./...`、目标构建；Linux 改动必须 `GOOS=linux GOARCH=amd64 go build ./agent/...`。
- 禁止 `git worktree`；全部改动在当前工作目录完成。
- 用户可见文本、日志、文档默认中文；协议字段、代码标识符、产品名保留原文。
- 所有涉及真实 systemd/nft/launchd/DNS/代理的验证必须标注“需 VM 验证”，不得在开发机本地安装系统服务。
- 不把“已下发/已写入/已启动”表述为“已生效”；卸载步骤逐项报告 OK/Skipped/Failed，失败不得静默。
- 遵守文件所有权：`go.mod`、根级配置、`api/` 不由本方案修改；跨模块配置增删（`backend/internal/config`）需与配置整合负责人协调后再落地。

## 与相邻任务的边界

| 相邻任务 | 本方案负责 | 本方案不负责 |
| --- | --- | --- |
| W2（Hook/Latency） | 卸载时清理 Hook 使用 `integration.Adapter.Uninstall` 现有接口 | Hook 决策路径、超时、spool 写入格式 |
| W4（Transport 重连） | 提供 `buildGRPCTransportCredentials` 与启动 fail-fast；每次重连重新构建凭据（含 CA 重读） | 重连退避、流重建、心跳、ACK 语义 |
| W6（配置整合） | 仅新增/收紧 `backend.grpc_tls.*`、`runtime.egress.*` 的语义与校验 | 其他字段重命名/合并、配置项总表整理 |
| 配置整合（Backend） | 提出 `agent_install.allow_insecure_grpc` / `grpc_ca_file` 契约 | Backend 其他新配置的归属与命名 |

## 1. 已确认问题（代码基线）

| 编号 | 级别 | 现状与证据 |
| --- | --- | --- |
| P0-1 | P0 | `agent/internal/app/app.go:280-315`：`dial` 默认 `insecure.NewCredentials()`；`install_script_sh.go:145-158` 生成的 `/etc/axivow/agent.yaml` 不写 `grpc_tls`；`agent/internal/config/config.go:597-609` 只校验 HTTP endpoint 的 `allow_plaintext`，不拒绝“非回环 gRPC + TLS 关闭”。设备 Bearer 令牌在明文连接上传输。Backend 侧已实现 gRPC TLS（`backend/internal/app/api.go:542-551`，配置 `grpc_tls`），缺的是 Agent 与安装脚本闭环。 |
| P0-2 | P0 | 仓库残留过期脚本 `backend/internal/transport/http/assets/install.sh`：调用不存在的 `enroll --ca-file`、写 0644 配置、`systemctl enable --now`，与当前 `install_script_sh.go` 冲突，且未被 router 引用（`router.go:265` 只暴露生成的 `agent.sh`）。 |
| P1-1 | P1 | `install_script_sh.go:222-242` 单元：`ProtectSystem=strict`、`ProtectHome=read-only`、`ReadWritePaths=/var/lib/axivow $INSTALL_DIR /etc/axivow`。因此：`app.writeUserModBridgeStates`（`mods_userstate.go:15-37`）与 `writeUserJudgeBridgeStates`（`app.go:453-464`）写 `~/.axivow/*` 被拒；`egress.ApplyHosts` 写 `/etc/hosts` 被拒；Linux `SetSystemDNS` 写 `/etc/resolv.conf` 被拒（`systemdns_linux.go:28-36`）。表现为“服务 enabled，但功能 failed”。 |
| P1-2 | P1 | `purge`（`main.go:959-1052`）不清 hosts / 系统代理 / DNS / nft / pf；不删每用户 helper 的 LaunchAgent/systemd 用户单元（`platform.RemoveHelperTask` 在 darwin/linux 均为 no-op，`service_linux.go:8`、`service_darwin.go:8`）；`~/.axivow/{quarantine,actions,judgment-risk.json,mods-bridge.json,helper.json,blocked-targets.json}` 不在清理清单（`userdata.go:13-21` 只列 4 项）。`RemoveService` 吞掉所有错误（`service_linux.go:19-24`、`service_darwin.go:20-24`、`service_windows.go:24-28`）。 |
| P1-3 | P1 | `purge` 依赖 `config.Load`（`main.go:970-974`），配置损坏即完全无法卸载；删除文件前未停服务，远程清理 `scheduleRemoteCleanup`（`commands.go:787-823`）先删二进制再停服务，且不恢复网络。 |
| P1-4 | P1 | 两套 egress 共用 `axivow_egress` 表：YAML 路径 `platform/egress/apply_linux.go:14-44` 与平台 model-egress `egress/iprules.go:96-118` 都调用同一 `ApplyEgress`/`DeleteEgress` 整表替换，运行中互相清除。`egressManager.Revert` 在停机/卸载时无调用点：`model_egress.go:90-141` 只在无策略与策略过期时 revert；`App.Run` 只 defer YAML 层 `restoreEgress`（`app.go:220-223`）。 |
| P2-1 | P2 | 重跑安装脚本不重启服务：`install_script_sh.go:242` 的 `systemctl enable --now` 对已运行单元无效，升级后仍跑旧二进制；macOS 分支 `bootout` + `bootstrap` 会重启，行为不一致。 |
| P2-2 | P2 | 单元 `Restart=always` + `RestartSec=5`，无 `StartLimitIntervalSec/StartLimitBurst`，配置错误永久 5s 循环；无 `MemoryMax`。 |

## 2. 设计决策

### 2.1 控制流 TLS（P0-1）

**备选**

- A. 只加告警：保持默认明文，启动 warn。不能接受，令牌明文。
- B. 默认强制 TLS、无例外：回环开发环境也必须配证书，破坏本地开发与离线调试。
- C. **默认按地址推导 + 显式 opt-out（推荐）**：非回环默认要求 TLS；回环默认明文；明文非回环必须显式 `allow_insecure: true` 才允许启动，并在日志、能力上报、安装输出中标记为不安全。

**推荐 C**，配置结构（`agent/internal/config/config.go`）：

```go
// GRPCTLSConfig 是 gRPC 控制流的客户端 TLS 设置。
// Enabled 用指针区分“未写”与“显式 false”。
type GRPCTLSConfig struct {
    Enabled       *bool  `yaml:"enabled"`
    AllowInsecure bool   `yaml:"allow_insecure"`
    CAFile        string `yaml:"ca_file"`
    ServerName    string `yaml:"server_name"`
}

// EffectiveEnabled 按 grpc_addr 推导默认值：回环默认关闭，非回环默认开启。
func (t GRPCTLSConfig) EffectiveEnabled(grpcAddr string) bool
// Validate 拒绝“非回环 + 未启用 TLS + 未显式 allow_insecure”等组合。
func (t GRPCTLSConfig) Validate(grpcAddr string) error
```

校验规则（`Config.Validate` 内调用）：

1. `grpc_addr` 非回环且 `EffectiveEnabled=false` 且 `AllowInsecure=false` → 启动失败：
   `backend.grpc_addr 非回环时必须启用 backend.grpc_tls；实验环境可显式设置 allow_insecure: true（设备令牌会明文传输）`。
2. `Enabled=true` 且 `AllowInsecure=true` → 配置矛盾，启动失败。
3. `Enabled=true` 且 `CAFile` 非空 → 文件必须存在、可解析出至少一张证书（复用 `dial` 现有 PEM 校验逻辑，校验前移）。
4. `ServerName` 为空且 `grpc_addr` 主机为域名 → 默认使用该域名；为 IP 时不自动填充，留待证书 SAN 校验（错误信息需提示配置 `server_name`）。
5. 回环 + 未写 `enabled` → 明文（保持本地开发体验）。

**凭据构建**（`agent/internal/app/grpc_tls.go`，新增）：

```go
// buildGRPCTransportCredentials 每次调用重新读取 CA 文件，
// 供 dial 与 W4 的重连路径复用，实现 CA 轮换后无需重启。
func buildGRPCTransportCredentials(cfg config.GRPCTLSConfig, grpcAddr string) (credentials.TransportCredentials, error)
```

`App.Run` 启动时对 `EffectiveEnabled=false && !AllowInsecure && !isLoopback` 再断言一次（防御配置绕过），并记录 `Error` 级日志。

**安装脚本生成**（`install_script_sh.go`，模板参数从 5 个扩到 8 个）：

- 新增模板参数：`GRPC_TLS_MODE`（`tls|insecure`）、`GRPC_TLS_CA_PEM`（可空）、`GRPC_TLS_SERVER_NAME`。
- Backend 侧取值（`installer.go` + 新增 `agent_install` 配置，需与配置整合负责人协调）：
  - `backend.grpc_tls.enabled=true` → `tls`，CA 取 `agent_install.grpc_ca_file`，为空则取 `grpc_tls.cert_file`（公共证书链）；`server_name` 取 grpc 主机。
  - `grpc_tls.enabled=false` 且 `agent_install.allow_insecure_grpc=true` → `insecure`，脚本打印 Error 级警告并写入 `allow_insecure: true`。
  - `grpc_tls.enabled=false` 且未允许 → 脚本在下载制品前 `die`，提示运维先启用 gRPC TLS。**默认不再产出明文安装。**
- 脚本写 `/etc/axivow/grpc-ca.pem`（0644，仅当 PEM 非空），配置块：

```yaml
backend:
  endpoint: "$AGENT_BASE"
  grpc_addr: "$GRPC_ADDR"
  grpc_tls:
    enabled: true
    server_name: "$GRPC_TLS_SERVER_NAME"
    ca_file: "/etc/axivow/grpc-ca.pem"
```

**过渡策略**：已有部署在 Backend 开启 `grpc_tls` 之前，Agent 旧二进制仍按明文运行；新安装脚本检测“既有配置 + 非回环 + 无 TLS”时拒绝覆盖式升级（见 2.5），由 runbook 引导在维护窗口内先改配置再切 Backend TLS。

**证书轮换**：服务端证书同一 CA 续签 → Agent 无需变更（重连时重新握手）；CA 轮换 → 运维替换 Backend `agent_install.grpc_ca_file` 后重跑安装脚本更新 `/etc/axivow/grpc-ca.pem`，Agent 下一次重连（W4 的退避重连）重新读取 CA 文件生效。

### 2.2 egress 编排（P1-4）

**备选**

- A. 保持共用表，约定谁最后写谁生效：无法防止互相清除，不可接受。
- B. 两套独立表（`axivow_yaml_egress` / `axivow_model_egress`）：删除互不影响，但 nft 中同一 hook 的多张 base chain 语义是“任一 drop 即阻断、accept 不终止其他表”，两套都做 default-deny 时会变成规则交集，且双份保护/默认规则难以解释。
- C. **单表多链 + 单一协调器（推荐）**：保留表名 `axivow_egress`（升级时原子替换旧单链表），表内两条 base chain：`yaml_out`、`model_out`；由 `egress.Coordinator` 独占写入，两个来源只提供规则集。仅 `yaml` 来源允许 `default_action=deny`（默认拒绝规则写进 `yaml_out`），`model` 来源只允许显式 deny 规则（现状即如此），避免默认拒绝叠加。

**推荐 C**。核心接口（`agent/internal/egress/coordinator.go`，新增）：

```go
type Source string

const (
    SourceYAML  Source = "yaml"
    SourceModel Source = "model"
)

type RuleSet struct {
    Source        Source
    DefaultAction platformegress.Action // 仅 SourceYAML 允许 deny
    Rules         []platformegress.CompiledRule
    Revision      string
}

type Coordinator struct{ /* mu, exec, sets map[Source]RuleSet, statePath */ }

func NewCoordinator(exec platformegress.Executor, statePath string) *Coordinator
func (c *Coordinator) Apply(ctx context.Context, set RuleSet) (platformegress.Result, error)
func (c *Coordinator) Revert(ctx context.Context, source Source) error
func (c *Coordinator) RevertAll(ctx context.Context) error
func (c *Coordinator) Reconcile(ctx context.Context) error
func (c *Coordinator) Status() CoordinatorStatus
```

平台执行器（`agent/internal/platform/egress/exec.go`，新增）：

```go
type Chain struct {
    Name  string             // yaml_out | model_out
    Rules []CompiledRule
}

type Executor interface {
    Apply(ctx context.Context, table string, chains []Chain) (Result, error)
    Delete(ctx context.Context, table string) error
    List(ctx context.Context, table string) (string, error)
}
```

- Linux：`linux.RenderNFTMultiChain(table string, chains []linux.Chain)` 生成单个原子 nft 事务（`add table` → `delete table` → 重建两条 chain），复用现有 `ValidTableName`、`requireRoot`、`ApplyEgress` 的校验与错误分类。
- Darwin：coordinator 表名映射到两个 pf anchor：`com.axivow.egress/yaml_out`、`com.axivow.egress/model_out`，`Delete` 清空两个 anchor。
- Windows：每条 chain 对应一个 netsh 规则组（`AxivowEgressYaml` / `AxivowEgressModel`），`default_action=deny` 继续返回 `ErrUnsupported`。

**状态文件**（`<policy cache 目录>/egress-state.json`，0600）：

```json
{
  "version": 1,
  "table": "axivow_egress",
  "sources": {
    "yaml":  {"active": true, "revision": "local-yaml-v1", "rules_hash": "sha256:…", "default_action": "deny", "applied_at": "2026-11-13T10:00:00Z"},
    "model": {"active": true, "revision": "policy-rev-42",   "rules_hash": "sha256:…", "default_action": "allow", "applied_at": "2026-11-13T10:00:00Z"}
  }
}
```

- 只存 hash 与元数据，不存规则正文；规则在启动后由 YAML 与已验签策略重新推导。
- **启动自愈**：`Reconcile` 先执行既有 hosts/DNS/代理 restore；若 nft 表存在但状态文件缺失/损坏 → 删除该表（仅 `axivow_egress`），记录 warning；若状态标记 `active=false` 但表存在 → 删除表。随后等待首个 `Apply`。
- **最终 Revert 责任**：`App` 持有唯一 coordinator；`App.Run` 退出时 `shutdownEgress()` 调用 `RevertAll`（超时 15s）。YAML 层 restore 改为 `Revert(SourceYAML)`；`Manager.Revert` 改为 `Revert(SourceModel)`；`purge` 直接调用 `RevertAll`。三方不再直接调用 `platformegress.Restore`。

### 2.3 卸载闭环（P1-2、P1-3）

**推荐**：新增 `app.Purge`，把 `runPurgeCommand` 与 `scheduleRemoteCleanup` 统一为同一实现，固定顺序、逐步记录、永不提前返回、幂等。

```go
// agent/internal/app/purge.go（新增）
type PurgeOptions struct {
    ConfigPath string   // 可空；损坏时不阻断
    StateDir   string   // 配置可读时取 policy cache 目录，否则平台默认
    InstallDir string
    Homes      []string // 配置可读时取 DiscoveryHomes，否则按平台默认 glob
    ExePath    string
    DryRun     bool
    Prefix     string   // 测试注入的临时根目录（模拟 /etc、/home、unit 目录）
}

type PurgeStatus string

const (
    PurgeOK      PurgeStatus = "ok"
    PurgeSkipped PurgeStatus = "skipped"
    PurgeFailed  PurgeStatus = "failed"
)

type PurgeStepResult struct {
    Name      string
    Status    PurgeStatus
    Err       error
    Artifacts []string // 实际删除/恢复的路径
}

type PurgeReport struct{ Steps []PurgeStepResult }
func (r PurgeReport) Failures() int

func Purge(ctx context.Context, opts PurgeOptions) PurgeReport
```

执行顺序（每步失败只记录，继续后续步骤）：

1. **停服务并禁用自启**：`platform.RemoveService()`（三平台返回真实错误）。
2. **恢复主机网络**：`egress.RestoreMachineNetwork(ctx, RestoreOptions{StateDir, ResolvConfPath, HostsPath})` —— 依次 `Coordinator.RevertAll`（nft/pf/netsh）→ `RestoreSystemProxy`/`RestoreSystemPAC` → `RestoreSystemDNS`（含 resolved drop-in）→ `RevertHosts`。全部基于状态文件，不依赖活动 Manager。
3. **撤销配置准入**：`egress.RevertConfigFromState` 与 `egress.RevertProductConfigFromState`（新增离线恢复入口，复用现有 state 文件）。
4. **删除每用户 helper 单元**：`platform.RemoveHelperTasks(homes)`（Linux systemd user unit、macOS LaunchAgent、Windows 计划任务）。
5. **删除每用户 Axivow 自有文件**：扩展 `userdata.go` 白名单（见 2.4/任务 9），仅在用户目录存在 Axivow 标记文件时删除 `agent.yaml`；不删除 `.axivow` 目录本身（留未知文件）。
6. **删除机器级状态**：identity、queue、policy cache、spool、bridge state、egress state、blocked-targets、配置文件（先备份到内存用于报告，不额外留档）。
7. **删除二进制与安装目录**：Unix unlink 当前进程二进制；Windows 走 `PurgeInstallDir` 的延迟删除。
8. **校验并汇总**：`systemctl is-active` / `launchctl print` / `sc query` 确认服务消失；`nft list table inet axivow_egress` / `pfctl -a` 为空；`resolv.conf` 与备份内容一致；进程表无 `axivow-agent`；打印 `FAILED` 明细并以退出码 1 结束。

**配置损坏的最小路径**：`Purge` 不先 `config.Load`；尝试加载失败时使用 `platform.DefaultStateDir()`、`platform.DefaultInstallDir()`、`platform.DefaultHomes()`（新增，Windows 复用 `C:\ProgramData\Axivow` 等常量），在报告首行标记 `配置不可读，使用默认路径：…`。`--config` 仅作为路径提示。

### 2.4 systemd 加固（P1-1、P2-2）

**备选**

- A. 放宽 `ProtectHome=read-write`：等于把整台机器的用户数据交给服务写，不可接受。
- B. `ReadWritePaths=/home/*/.axivow`：systemd 不保证通配语义跨版本一致，且用户目录可能被替换为符号链接。
- C. **改变实现 + 精确放行（推荐）**：
  - 每用户 bridge 状态改由 **helper（以用户身份运行）自己写入** `~/.axivow`，daemon 不再跨用户 home 写文件。daemon 在 `/run/axivow/userstate.sock` 上用 peer credential（Linux `SO_PEERCRED`、Darwin `LOCAL_PEERCRED`，`golang.org/x/sys`）识别请求 uid，只返回该 uid 对应 home 的 `mods-bridge.json`、`judge-bridge.json`、`blocked-targets.json` 内容；helper 启动时与每 30s 拉取并原子写入。
  - egress 的 hosts 层：显式放行 `/etc/hosts`（有备份与 marker 区间，可逆）。
  - egress 的 DNS 层：Linux 优先写 `/etc/systemd/resolved.conf.d/axivow-egress.conf` 并 `systemctl restart systemd-resolved`；无 systemd-resolved 时仅当 `/etc/resolv.conf` 是普通文件才直写并备份，否则明确返回 `ErrUnsupported`，层状态报 `unsupported`，绝不声称已接管 DNS。

**推荐单元字段**（`install_script_sh.go` 生成）：

```ini
[Unit]
Description=Axivow Endpoint Agent
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=300
StartLimitBurst=10

[Service]
ExecStart=/opt/axivow/axivow-agent run --config /etc/axivow/agent.yaml
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
RuntimeDirectory=axivow
RuntimeDirectoryMode=0750
ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts /etc/resolv.conf /etc/systemd/resolved.conf.d /opt/axivow
MemoryMax=1G

[Install]
WantedBy=multi-user.target
```

理由：保留最小写面；`$INSTALL_DIR` 必须可写（远程升级在同目录 rename 替换二进制，`update` 安装器）；`RuntimeDirectory` 提供 `/run/axivow` 且不污染其他目录；`MemoryMax` 给主机侧兜底；`StartLimit*` 属于 `[Unit]` 段。

### 2.5 升级（P2-1）

- Linux：`systemctl daemon-reload` → `systemctl enable axivow-agent.service` → `systemctl restart axivow-agent.service`（对未运行单元等价启动，对已运行单元真正重启）→ `systemctl is-active --quiet` 失败则告警（不静默成功）。
- macOS：保留 `bootout` + `bootstrap` 重试；已注册且仅二进制变化时追加 `launchctl kickstart -k system/com.axivow.agent` 作为兜底。
- 配置处理：
  - `/etc/axivow/agent.yaml` **归安装器所有**：每次安装先备份为 `/etc/axivow/agent.yaml.bak.<UTC 时间戳>`（0600），再重建模板；脚本在覆盖前若发现旧配置含 `runtime:` 块，打印“旧 egress 配置已备份，需人工合并”的明确告警。
  - 既有配置 + 非回环 + 未启用 TLS：脚本**拒绝继续**（在替换二进制之前退出），提示两种做法：编辑配置，或加第 3 个参数 `reconfigure` 由安装器备份并重写。这样不会把“升级后服务起不来”作为默认结果。
- 远程升级（`handleUpgradeOffer` 路径）不受影响，但升级后 `App.restartUserHelpers()` 已存在，继续复用。

## 3. 文件结构

| 动作 | 文件 |
| --- | --- |
| 修改 | `backend/internal/transport/http/install_script_sh.go`（TLS 块、单元、重启、配置迁移） |
| 修改 | `backend/internal/transport/http/install_script_ps1.go`（Windows 同一 TLS 语义，避免 fail fast 破坏 Windows 安装） |
| 修改 | `backend/internal/transport/http/installer.go`、`installer_test.go` |
| 修改 | `backend/internal/config/config.go`、`backend/internal/app/api.go`、`configs/backend.yaml`（`agent_install`，需配置负责人协调） |
| 删除 | `backend/internal/transport/http/assets/install.sh` |
| 修改 | `agent/internal/config/config.go`、`agent/internal/config/config_test.go`、`configs/agent.yaml` |
| 新增 | `agent/internal/app/grpc_tls.go` + `grpc_tls_test.go` |
| 修改 | `agent/internal/app/app.go`（dial、启动断言、shutdownEgress、Run defer） |
| 新增 | `agent/internal/app/purge.go` + `purge_test.go`；修改 `agent/cmd/axivow-agent/main.go`、`agent/internal/app/commands.go` |
| 修改 | `agent/internal/app/userdata.go` + `userdata_test.go` |
| 新增 | `agent/internal/userstate/server.go`、`client.go`、`peercred_{linux,darwin,other}.go` + 测试 |
| 修改 | `agent/internal/app/mods_userstate.go`、`agent/internal/app/app.go`（judge bridge 写入路径）、`agent/cmd/axivow-agent/main.go`（helper 拉取） |
| 新增 | `agent/internal/egress/coordinator.go`、`state.go`、`restore.go` + 测试 |
| 修改 | `agent/internal/egress/manager.go`、`iprules.go` |
| 修改 | `agent/internal/platform/egress/exec.go`（新增）、`apply_{linux,darwin,windows,other}.go`、`egress.go` |
| 修改 | `agent/internal/platform/linux/egress.go`、`agent/internal/platform/darwin/egress.go`、`agent/internal/platform/windows/egress.go` |
| 修改 | `agent/internal/egress/systemdns_linux.go`、`hosts.go` |
| 修改 | `agent/internal/app/egress.go`、`agent/internal/app/model_egress.go` |
| 修改 | `agent/internal/platform/service_{linux,darwin,windows}.go`、`service_other_test.go` + 新测试 |
| 修改 | `docs/operations/agent-manual-test.md`、`docs/architecture/agent-distribution-and-hooks.md`、`docs/architecture/phase-1-implementation-status.md` |
| 新增 | `docs/operations/agent-install-upgrade-uninstall.md`（runbook） |
| 新增 | `test/integration/agent_egress_purge_test.go`（临时目录 + 假执行器，不触碰宿主机网络） |

## 4. 任务清单

### Task 1: gRPC TLS 配置语义与校验（P0）

**Files:** `agent/internal/config/config.go`、`agent/internal/config/config_test.go`、`configs/agent.yaml`

**Interfaces:**
- `GRPCTLSConfig{Enabled *bool; AllowInsecure bool; CAFile, ServerName string}`
- `func (t GRPCTLSConfig) EffectiveEnabled(grpcAddr string) bool`
- `func (t GRPCTLSConfig) Validate(grpcAddr string) error`
- `BackendConfig` 增加 `AllowInsecureGRPC` 之外的派生方法 `EffectiveGRPCTLS() GRPCTLSConfig`（若需要，可在 app 层直接调用 `Validate`）。

**Steps:**
- [ ] 把 `Enabled bool` 改为 `Enabled *bool`（`KnownFields(true)` 下未写字段保持 nil；同步修改 `app.dial` 与示例 YAML）。
- [ ] 实现 `EffectiveEnabled`：`Enabled != nil` 直接返回；否则 `!isLoopbackHost(grpcHost(grpcAddr))`。
- [ ] 在 `Validate` 中加入 2.1 的 5 条规则；错误信息包含字段名与可执行建议。
- [ ] `Load` 中在 `applyDefaults` 之后调用（与现有校验顺序一致），确保 `grpc_tls.ca_file` 已 `resolve` 后再校验存在性。
- [ ] 更新 `configs/agent.yaml` 注释：说明缺省推导与 `allow_insecure` 含义；保留回环开发示例。
- [ ] 更新所有构造 `GRPCTLSConfig` 的测试/调用点（`app_internal_test.go` 等）以指针形式赋值。

**Tests:**
- [ ] `TestValidateRejectsNonLoopbackPlaintextGRPC`：`grpc_addr: 10.0.0.5:9443` + 无 `grpc_tls` → 错误包含“非回环”。
- [ ] `TestValidateDefaultsTLSForNonLoopback`：同上 + `grpc_tls: {}` → `EffectiveEnabled=true`，校验通过（CA 为空时依赖系统根）。
- [ ] `TestValidateAllowInsecureOptOut`：`allow_insecure: true` 通过；同时 `enabled: false` 生效。
- [ ] `TestValidateTLSConflicts`：`enabled: true` + `allow_insecure: true` → 错误。
- [ ] `TestValidateTLSMissingCA`：`ca_file` 指向不存在路径 → 错误。
- [ ] `TestValidateLoopbackDefaultPlaintext`：`127.0.0.1:9443` 无 TLS → 通过。

### Task 2: dial 使用显式凭据并支持 CA 重载（P0）

**Files:** `agent/internal/app/grpc_tls.go`（新增）、`agent/internal/app/grpc_tls_test.go`、`agent/internal/app/app.go`

**Interfaces:**
```go
func buildGRPCTransportCredentials(cfg config.GRPCTLSConfig, grpcAddr string) (credentials.TransportCredentials, error)
```
- TLS 分支：`tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName, RootCAs: pool}`；`ServerName` 为空且 host 是域名时填充 host。
- 明文分支：仅当 `EffectiveEnabled=false`；此时若 host 非回环且 `!AllowInsecure` 返回错误（不信任上游校验）。

**Steps:**
- [ ] `dial` 改为调用 `buildGRPCTransportCredentials`；删除内联 TLS 构造。
- [ ] 每次 `Run`/重连调用 `dial` 时重新读取 CA（W4 复用；本任务不改重连循环）。
- [ ] `Run` 启动时校验：非回环 + 明文 → `logger.Error("控制流未加密：…")`，并把 `client.SetStatus("degraded")` 留在连接建立之后（避免影响现有状态机）。
- [ ] 保留现有 `Bearer` PerRPCCredentials 与 8 MiB 消息上限。

**Tests:**
- [ ] `TestBuildGRPCCredsLoopbackDefault`：回环无配置 → 返回 insecure 凭据。
- [ ] `TestBuildGRPCCredsLoadsCA`：临时 PEM（自签 CA）→ `RootCAs` 非空；删除文件后再次调用失败（验证每次重读）。
- [ ] `TestBuildGRPCCredsRejectsPlaintextNonLoopback`。
- [ ] `TestBuildGRPCCredsServerNameDefaultFromHost`。

### Task 3: 安装脚本 TLS 生成、升级保护、删除过期脚本（P0）

**Files:** `backend/internal/transport/http/install_script_sh.go`、`install_script_ps1.go`、`installer.go`、`installer_test.go`、`backend/internal/config/config.go`、`backend/internal/app/api.go`、`configs/backend.yaml`；删除 `backend/internal/transport/http/assets/install.sh`

**Interfaces:**
- `installScript` 模板新增参数：`%[6]s` = `GRPC_TLS_MODE`（`tls|insecure`）、`%[7]s` = `GRPC_TLS_CA_PEM`、`%[8]s` = `GRPC_TLS_SERVER_NAME`。
- Backend 配置：
```yaml
agent_install:
  # 为 false 时，gRPC 未启用 TLS 的部署拒绝生成明文安装脚本。
  allow_insecure_grpc: false
  # 分发给 Agent 的 gRPC 服务端 CA（PEM）；为空时使用 grpc_tls.cert_file。
  grpc_ca_file: ""
```
- `installerEndpoints` 增加返回 `grpcTLSMode, grpcCAPEM, grpcServerName`（或新函数 `installerGRPCTLS(r)`）。

**Steps:**
- [ ] `sh` 脚本：开头计算并校验 TLS 模式；`insecure` 时打印“设备令牌将明文传输”的警告；`tls` 时写 `/etc/axivow/grpc-ca.pem` 并生成 `grpc_tls` 块；`GRPC_TLS_CA_PEM` 为空时省略 `ca_file` 并提示依赖系统根证书。
- [ ] 配置迁移：若 `/etc/axivow/agent.yaml` 存在且 `grpc_addr` 非回环、配置中无有效 TLS → 打印修复指引并以非 0 退出（发生在二进制替换之前）；带第 3 个参数 `reconfigure` 时备份旧文件、重写模板并继续。
- [ ] 每次写配置前备份旧文件（时间戳后缀，0600）。
- [ ] `ps1` 脚本做等价处理（`$GrpcTlsMode`、`$GrpcCaPem`、`$GrpcServerName`），保证 Windows 安装不会因新的 fail fast 配置校验被锁死。
- [ ] 删除 `assets/install.sh`，并确认 `go list ./backend/...` 与 `embed` 无引用（`router.go` 仅使用生成的脚本）。
- [ ] 更新 `installer_test.go`：新增 required 断言（`grpc_tls:`, `server_name:`, `allow_insecure`、`agent_install` 路径失败文本），保留 `mTLS`/`CSR`/客户端证书禁用断言；`agent-ca` 禁用改为允许“服务端 CA 分发”文案（不得出现客户端证书）。

**Tests:**
- [ ] `TestInstallScriptEmbedsTLSBlock`（渲染 `tls` 模式：`enabled: true`、`ca_file: "/etc/axivow/grpc-ca.pem"`、`server_name:`）。
- [ ] `TestInstallScriptRefusesPlaintextNonLoopback`（`insecure` 模式且未允许 → 文本包含拒绝提示；允许时包含 `allow_insecure: true` 与告警）。
- [ ] `TestInstallScriptDetectsLegacyConfig`（包含 `reconfigure` 分支与备份路径文本）。
- [ ] `TestInstallScriptShellSyntax` 继续通过（`sh -n`）。

### Task 4: systemd 单元加固、重启与 launchd 升级（P1/P2）

**Files:** `backend/internal/transport/http/install_script_sh.go`、`installer_test.go`

**Steps:**
- [ ] 按 2.4 写入单元字段（`StartLimitIntervalSec/Burst`、`PrivateTmp`、`RuntimeDirectory`、`ReadWritePaths` 精确列表、`MemoryMax`）。
- [ ] Linux 安装段改为 `daemon-reload` → `enable`（不带 `--now`）→ `restart` → `is-active` 校验。
- [ ] macOS 段在 `bootstrap` 成功后追加 `launchctl kickstart -k system/com.axivow.agent`（幂等，失败仅告警）。
- [ ] 移除 `ReadWritePaths` 中的 `/var/lib/axivow` 之外的宽泛路径（不得出现 `/home`、`/`）。

**Tests:**
- [ ] `TestSystemdUnitHardening`：断言包含 `StartLimitIntervalSec=300`、`StartLimitBurst=10`、`MemoryMax=1G`、`ProtectHome=read-only`、`RuntimeDirectory=axivow`，且 `ReadWritePaths` 精确包含 `/etc/hosts` 与 `/etc/systemd/resolved.conf.d`。
- [ ] `TestInstallScriptRestartsService`：断言 `systemctl restart axivow-agent.service` 存在，且不再出现 `systemctl enable --now`。
- [ ] `TestInstallScriptMacOSKickstart`：断言 `launchctl kickstart -k`。

### Task 5: 每用户 bridge 状态改由 helper 写入（P1）

**Files:** `agent/internal/userstate/{server.go,client.go,peercred_linux.go,peercred_darwin.go,peercred_other.go}`（新增）、`agent/internal/app/mods_userstate.go`、`agent/internal/app/app.go`、`agent/cmd/axivow-agent/main.go`、`agent/internal/helper/helper.go`（接入点）

**Interfaces:**
```go
// package userstate
type File struct {
    Name string            // mods-bridge.json | judge-bridge.json | blocked-targets.json
    Data []byte
    Mode os.FileMode       // 0600
}

type Provider func(uid int) ([]File, error)

func Listen(sockPath string, provider Provider) (*Server, error) // 0640 socket, root owned
func (s *Server) Serve(ctx context.Context)
func Fetch(ctx context.Context, sockPath string) ([]File, error) // helper 侧
```
- daemon 侧：`provider` 将 uid 映射到 `app.DiscoveryHomes` 中的 home；未知 uid 返回空集（不泄露路径）。
- helper 侧：启动时与每 30s `Fetch`，原子写入 `~/.axivow`（`os.CreateTemp` + `rename`），权限 0600；socket 不存在时记录 warn，不阻塞 Hook。

**Steps:**
- [ ] 新增 `userstate` 包与 peer credential 实现（Linux `unix.GetsockoptUcred`；Darwin `unix.GetsockoptXucred`；其他平台返回 `ErrUnsupported`）。
- [ ] `App` 启动 `userstate.Listen(filepath.Join(runtimeDir, "userstate.sock"))`；`writeUserModBridgeStates`/`writeUserJudgeBridgeStates` 改为只更新内存快照（不写 home）。
- [ ] `runHelperCommand` 启动拉取循环；`runOffline` 下 provider 返回空。
- [ ] systemd 单元已通过 `RuntimeDirectory=axivow` 提供 `/run/axivow`；macOS 使用 `/var/run/axivow`（安装脚本创建，0750）。
- [ ] 保留旧路径兜底：socket 不可用时 helper 读取本机已有 `~/.axivow/mods-bridge.json`（兼容升级前写入的文件）。

**Tests:**
- [ ] `TestUserstateServesOnlyPeerHome`：临时 socket + 假 peer uid，断言只返回该 uid 的 home 文件。
- [ ] `TestUserstateRejectsUnknownUID`。
- [ ] `TestHelperWritesFilesAtomicallyAnd0600`：临时 home，断言内容与权限。
- [ ] `TestDaemonNoLongerWritesIntoHomes`：以只读 home 目录运行为模拟，确认无写错误日志。

### Task 6: egress 协调器与平台多链执行器（P1）

**Files:** `agent/internal/egress/coordinator.go`、`state.go`、`coordinator_test.go`、`agent/internal/platform/egress/exec.go`、`apply_{linux,darwin,windows,other}.go`、`agent/internal/platform/linux/egress.go`、`darwin/egress.go`、`windows/egress.go`

**Interfaces:** 见 2.2；Linux 新增：
```go
type Chain struct { Name string; Rules []EgressRule }
func RenderNFTMultiChain(table string, chains []Chain) (string, error)
func ApplyEgressChains(ctx context.Context, table string, chains []Chain) error
func ListEgressTable(ctx context.Context, table string) (string, error)
```

**Steps:**
- [ ] 实现 `Coordinator`：`Apply` 串行化重建整表；`Revert(source)` 删除该 source 后重建（空则删表）；`RevertAll` 删表并清空状态；`Status` 返回 sources 与最后错误。
- [ ] `RuleSet` 校验：`SourceModel` 携带 `DefaultAction=deny` → 返回错误（不允许双默认拒绝）。
- [ ] 状态文件读写（0600、原子 rename、损坏时视为空）。
- [ ] Linux 多链渲染：两段事务内 `flush`/重建；保留 `ValidTableName`；`List` 用于应用后校验（规则非空但输出为空 → 失败）。
- [ ] Darwin 双 anchor、Windows 双规则组实现；`apply_other.go` 返回 `ErrUnsupported`。
- [ ] 保留旧 `RenderNFTRules` 供现有测试使用（内部转调多链版本）。

**Tests（假执行器，绝不调用真实 nft）:**
- [ ] `TestCoordinatorSourcesDoNotDeleteEachOther`：Apply yaml → Apply model → 断言 model 的 `Apply` 调用包含两条 chain。
- [ ] `TestCoordinatorRevertModelKeepsYAML`：Revert model 后 yaml 规则仍在，`Delete` 未被调用。
- [ ] `TestCoordinatorRevertAllDeletesTable`：Delete 恰好一次。
- [ ] `TestCoordinatorModelDefaultDenyRejected`。
- [ ] `TestCoordinatorReconcileRemovesOrphanTable`：状态文件缺失 + List 非空 → Delete。
- [ ] `TestRenderNFTMultiChain`：文本包含 `chain yaml_out` 与 `chain model_out` 且只有一次 `add table`。
- [ ] `TestCoordinatorStatePersisted`：重新加载后 source 元数据一致。

### Task 7: YAML 与模型 egress 接入协调器并保证停机 Revert（P1）

**Files:** `agent/internal/app/egress.go`、`agent/internal/app/model_egress.go`、`agent/internal/app/app.go`、`agent/internal/egress/manager.go`、`agent/internal/egress/iprules.go`

**Interfaces:**
```go
// egress
type IPRuleApplier interface {
    Apply(ctx context.Context, set RuleSet) (platformegress.Result, error)
    Revert(ctx context.Context, source Source) error
}
func WithIPRuleApplier(applier IPRuleApplier) ManagerOption
```
- `Manager.ApplyIPRules`/`RevertIPRules` 改为通过 `IPRuleApplier`；未注入时保持现有平台直调（兼容测试与离线场景）。
- `App` 新增方法 `shutdownEgress()`：15s 超时内依次 `manager.Revert(ctx, "shutdown")`、`coordinator.RevertAll(ctx)`，错误记日志。

**Steps:**
- [ ] `App.Run` 在 `initModelEgress` 后创建 coordinator（状态文件默认位于 policy cache 目录），`defer a.shutdownEgress()`。
- [ ] `applyEgress`（YAML）改为 `coordinator.Apply(SourceYAML, ...)`，restore 改为 `coordinator.Revert(SourceYAML)`。
- [ ] `Manager.Reconcile` 改为 `coordinator.Reconcile` + hosts/DNS/代理 restore；保持幂等。
- [ ] `scheduleRemoteCleanup` 在删除文件前调用 `egress.RestoreMachineNetwork`（与 purge 共用），避免远程卸载遗留规则。
- [ ] 保护规则：model 侧继续用 `protected` 端点生成 allow（现有 `ApplyIPRules` 逻辑），确保 default-deny 的 yaml 链之外仍保护 Backend。

**Tests:**
- [ ] `TestAppEgressUsesCoordinatorSources`（假 applier 注入 Manager）。
- [ ] `TestShutdownRevertsBothSources`（Run 返回后断言两次 Revert/一次 RevertAll）。
- [ ] `TestRemoteUninstallRestoresNetwork`（假 `RestoreMachineNetwork` 记录调用顺序：停服务 → 恢复网络 → 删文件）。

### Task 8: Linux DNS（systemd-resolved drop-in）与 hosts 真实可达（P1）

**Files:** `agent/internal/egress/systemdns_linux.go`、`agent/internal/egress/hosts.go`、`agent/internal/egress/systemdns_linux_test.go`、`agent/internal/egress/hosts_test.go`

**Interfaces:**
```go
func systemdResolvedActive(ctx context.Context) bool
func applyResolvedDropin(listen, statePath string) error
func restoreResolvedDropin(statePath string) error
```
- 状态文件格式：`{"mode":"resolved_dropin","path":"/etc/systemd/resolved.conf.d/axivow-egress.conf","previous":<base64|null>}`。
- drop-in 内容：`[Resolve]\nDNS=127.0.0.1\nFallbackDNS=\n`；写入后 `systemctl restart systemd-resolved`，失败则回滚文件并返回错误。
- 无 resolved 且 `/etc/resolv.conf` 是符号链接到 `/run/systemd/...` → `ErrUnsupported`（层状态 `unsupported`，原因写明“由 systemd-resolved 管理，未启用自动改写”）。

**Steps:**
- [ ] 用可注入变量（`resolvedDropinDir`、`resolvConfPath`、`runSystemctl`）实现两条路径。
- [ ] `RestoreSystemDNS` 兼容旧状态文件（纯文本 resolv.conf 备份）与新 JSON 状态。
- [ ] hosts 层写入区间增加 `# axivow-egress-v1 begin/end` marker，`RevertHosts` 只删区间；/etc/hosts 不存在的异常情况报 failed。
- [ ] 配置校验：`runtime.egress.local_dns.set_system_dns=true` 且平台返回 `ErrUnsupported` 时，仅告警并把能力上报 `pending_review`（不得报 enforce）。

**Tests:**
- [ ] `TestResolvedDropinAppliedAndRestored`（临时目录 + 假 systemctl 记录调用）。
- [ ] `TestResolvedDropinRestartFailureRollsBack`。
- [ ] `TestResolvConfSymlinkIsUnsupported`。
- [ ] `TestHostsRevertOnlyRemovesMarkerBlock`（区间外内容保持不变）。

### Task 9: purge 核心实现（P1）

**Files:** `agent/internal/app/purge.go`、`purge_test.go`、`agent/cmd/axivow-agent/main.go`、`agent/internal/app/commands.go`、`agent/internal/app/userdata.go`、`userdata_test.go`

**Interfaces:** 见 2.3；`userdata.go` 新增：
```go
const userStateMarker = ".axivow-managed.json" // 安装时写入 {"version":1,"products":[...]}

func userRuntimePaths(home string) []string // 扩展白名单
func PurgeUserFiles(home string, dryRun bool) []PurgeStepResult
```
白名单（仅 Axivow 创建）：
`events.jsonl`、`sessions/`、`identity/`、`helper.json`、`mods-bridge.json`、`judge-bridge.json`、`judgment-risk.json`、`blocked-targets.json`、`quarantine/`、`actions/`、`agent.yaml`（仅 marker 存在）、`agent.yaml.bak.*`、`.axivow-managed.json`。

**Steps:**
- [ ] `main.go` 的 `runPurgeCommand` 改为解析参数后调用 `app.Purge`；删除内联清理逻辑。
- [ ] `scheduleRemoteCleanup` 改为 `app.Purge(PurgeOptions{...})`（3 秒延迟保留），先恢复网络再删文件。
- [ ] `Purge` 按 2.3 的 8 步顺序执行；`Prefix` 用于测试拼接所有绝对路径；每步 `Artifacts` 记录实际路径。
- [ ] 安装器（`install` 子命令）在用户目录写 `.axivow-managed.json`；机器安装脚本写 `/var/lib/axivow/installed.json` 供 purge 校验归属。
- [ ] 退出码：有 Failed → 1；全 OK → 0；`--dry-run` 只打印不删除。

**Tests:**
- [ ] `TestPurgeRemovesUserFilesAndUnitsAndIsIdempotent`：临时 prefix 造 `home/.axivow/*`、systemd unit、LaunchAgent plist；跑两次，断言第二次全部 `skipped` 且不报错。
- [ ] `TestPurgeReportsPartialFailures`：注入删除失败（只读目录），断言该项 `failed` 且其余步骤继续、退出码 1。
- [ ] `TestPurgeRunsWithCorruptConfig`：`agent.yaml` 内容为非法 YAML，断言仍恢复网络、停服务、删身份目录，首行标记“配置不可读”。
- [ ] `TestPurgeDoesNotDeleteUnknownUserFiles`：`.axivow/notes.txt` 保留。
- [ ] `TestPurgeDryRunTouchesNothing`。
- [ ] `TestPurgeRestoreOrder`：记录回调顺序为 停服务 → 网络 → 用户单元 → 用户文件 → 机器状态。

### Task 10: 平台服务移除错误化与每用户 helper 清理（P1）

**Files:** `agent/internal/platform/service_linux.go`、`service_darwin.go`、`service_windows.go`、`service_other_test.go`、`service_linux_test.go`、`service_darwin_test.go`

**Interfaces:**
```go
func RemoveService() error                  // 三平台：命令失败返回 errors.Join 后的错误
func RemoveHelperTasks(homes []string) error
func DefaultStateDir() string
func DefaultInstallDir() string
func DefaultHomes() []string                // Linux /home/*，macOS /Users/*，Windows C:\Users\*
```
- Linux：`systemctl disable --now axivow-agent.service` + 删除 unit + `daemon-reload`；`RemoveHelperTasks` 按 home 解析 uid，`runuser -u <user> -- env XDG_RUNTIME_DIR=/run/user/<uid> systemctl --user disable --now axivow-agent-helper.service`，随后删除 `~/.config/systemd/user/axivow-agent-helper.service`（失败聚合）。
- macOS：`launchctl bootout system/com.axivow.agent`（已 bootout 视为成功）+ 删除 plist；helper：`launchctl asuser <uid> launchctl bootout gui/<uid>/com.axivow.agent.helper` + 删除 LaunchAgent plist。
- Windows：`sc.exe stop/delete`、`schtasks /Delete` 检查退出码（`1060`/“不存在”视为成功）。

**Steps:**
- [ ] 统一错误分类：`ErrNotInstalled`（不存在）、`ErrPermissionDenied`、其他原样返回；调用方按 OK/Skipped/Failed 报告。
- [ ] 路径常量集中导出，`Purge` 使用 `DefaultStateDir/DefaultInstallDir/DefaultHomes`，不再散落字面量。
- [ ] 更新 `service_other_test.go` 中对“Linux/macOS no-op”的断言。
- [ ] 单元测试通过可注入 `runCommand` 变量实现，不执行真实 systemctl/launchctl。

**Tests:**
- [ ] `TestLinuxRemoveServicePropagatesErrors`。
- [ ] `TestLinuxRemoveHelperTasksDisablesUserUnits`（断言命令与 unit 删除）。
- [ ] `TestDarwinRemoveHelperTasksBootoutsGuiDomain`。
- [ ] `TestRemoveServiceMissingUnitIsSkipped`。

### Task 11: 回归测试矩阵与交叉编译（P1/P2）

**Files:** `test/integration/agent_egress_purge_test.go`（新增）、各包测试补充

**Steps:**
- [ ] 集成用例（临时 prefix + 假执行器）：安装态模板 → 施加 yaml+model 规则 → 模拟崩溃重启 → `Reconcile` 清孤儿 → `Purge` → 断言网络恢复、表删除、用户文件清理、二次 purge 幂等。
- [ ] 断言状态文件损坏时 `Reconcile` 仍删除孤儿表。
- [ ] 运行矩阵：`go test ./agent/...`、`go test ./backend/internal/transport/http/...`、`go vet ./agent/... ./backend/...`、`gofmt -l`。
- [ ] 交叉编译：`GOOS=linux GOARCH=amd64 go build ./agent/...`、`GOOS=darwin GOARCH=arm64 go build ./agent/...`、`GOOS=windows GOARCH=amd64 go build ./agent/...`。
- [ ] 在报告中明确：真实 systemd/nft/pf/DNS 行为未在开发机验证，标注“需 VM 验证”。

### Task 12: 文档、配置样例与迁移 runbook（P1）

**Files:** `docs/operations/agent-install-upgrade-uninstall.md`（新增）、`docs/operations/agent-manual-test.md`、`docs/architecture/agent-distribution-and-hooks.md`、`docs/architecture/phase-1-implementation-status.md`、`configs/agent.yaml`、`configs/backend.yaml`

**Steps:**
- [ ] 新文档覆盖：TLS 前置条件、安装、升级（含 legacy 配置迁移）、卸载（本地/远程）、证书轮换、故障排查（`launchctl print` / `systemctl status` / `nft list table inet axivow_egress` / `pfctl -a com.axivow.egress -sr` / `resolvectl status`）。
- [ ] 迁移章节：旧无 TLS 配置 → 开启 Backend `grpc_tls` → 端点 `reconfigure` → 重启；回滚：还原 `agent.yaml.bak.*`、关闭 `grpc_tls`、`systemctl restart`。
- [ ] 更新 `agent-manual-test.md` 的卸载与 DNS/代理恢复检查项，并把“gRPC TLS 可选”改为“生产强制、回环例外”。
- [ ] 更新 `phase-1-implementation-status.md` 中“gRPC TLS 默认关闭”的描述。
- [ ] 文档明确：`install_script_ps1.go` 与 sh 同步；`assets/install.sh` 已删除。

## 5. 测试矩阵汇总

| 目标不变量 | 测试 |
| --- | --- |
| 非回环 + TLS 关闭 → 启动失败 | Task 1 `TestValidateRejectsNonLoopbackPlaintextGRPC` |
| 回环开发不受影响 | Task 1 `TestValidateLoopbackDefaultPlaintext` |
| CA 轮换无需重启（重连重读） | Task 2 `TestBuildGRPCCredsLoadsCA` |
| 安装默认加密 / 明文需显式允许 | Task 3 `TestInstallScriptEmbedsTLSBlock`、`TestInstallScriptRefusesPlaintextNonLoopback` |
| 升级真正重启、单元加固 | Task 4 三个断言测试 |
| 两套 egress 共存、互不删除 | Task 6 `TestCoordinatorSourcesDoNotDeleteEachOther`、`TestCoordinatorRevertModelKeepsYAML` |
| 停机/远程卸载恢复网络 | Task 7 `TestShutdownRevertsBothSources`、`TestRemoteUninstallRestoresNetwork` |
| DNS 层不谎报 | Task 8 `TestResolvConfSymlinkIsUnsupported` |
| purge 幂等、逐项报告、损坏配置可卸载 | Task 9 四个测试 |
| 卸载无残留 unit/服务 | Task 10 两个测试 |
| 端到端（安装→升级→卸载） | Task 11 集成用例 + VM 清单（第 7 节） |

## 6. 迁移与回滚 runbook（摘要，完整版写入 `docs/operations/agent-install-upgrade-uninstall.md`）

### 升级已有安装（旧 unit、无 TLS）

1. Backend：配置 `grpc_tls.enabled: true`（cert/key）、`agent_install.grpc_ca_file`，准备维护窗口；**先不要重启 Backend**。
2. 每个端点：执行新版 `curl -fsSL https://<cp>/api/v1/install/agent.sh | sudo sh reconfigure`
   （`reconfigure` 会备份 `/etc/axivow/agent.yaml` 后重写模板；脚本检测到既有配置缺 TLS 且 gRPC 非回环时会拒绝普通升级路径，直接给出该命令）。
3. 端点依次重启完成（脚本 `systemctl restart` / `launchctl kickstart -k`），旧二进制升级为新二进制。
4. 重启 Backend 使 `grpc_tls` 生效；端点自动重连（W4 退避）。
5. 核对：`systemctl status axivow-agent`、控制台端点 online、日志无“控制流未加密”。

### 回滚

1. Backend 关闭 `grpc_tls` 并重启。
2. 端点：`sudo mv /etc/axivow/agent.yaml.bak.<ts> /etc/axivow/agent.yaml`（或手工删除 `grpc_tls` 块并置 `allow_insecure: true`），`systemctl restart axivow-agent`。
3. 如需回到旧二进制：保留安装脚本升级前的 `/opt/axivow/axivow-agent.bak`（脚本实现时生成）并 `mv` 回去后重启。
4. 回滚后必须重新确认 egress 状态：`nft list table inet axivow_egress` 与 `runtime.egress` 配置是否一致。

### 卸载

- 本地：`sudo /opt/axivow/axivow-agent purge --config /etc/axivow/agent.yaml`（配置损坏也可执行）。
- 远程：控制台下发卸载；Agent 先发送 ActionResult，3 秒后执行与本地相同的 `Purge`。
- 卸载后必须满足：无 `axivow-agent` 进程、无 unit/plist/计划任务、`axivow_egress` 表不存在、DNS/hosts/代理与安装前一致、`/etc/axivow` 与 `/var/lib/axivow` 不再存在。

## 7. 验收门槛（VM 检查清单）

在 Linux VM（生产首要目标）逐项执行并记录：

- [ ] 全新安装：返回码 0；`systemctl is-active axivow-agent` = active；配置含 `grpc_tls.enabled: true` 与 `ca_file`；`ss -lntp` 显示 gRPC 连接存在。
- [ ] 明文部署未允许：Backend `grpc_tls.enabled=false` + `allow_insecure_grpc=false` → 安装脚本在下载前失败，提示启用 TLS。
- [ ] 重复安装：服务被 `restart`（PID 变化），版本变化，身份令牌未重新注册。
- [ ] 升级：旧 unit 被替换为新 unit（`grep StartLimit /etc/systemd/system/axivow-agent.service`）。
- [ ] 配置错误：把配置改成非法 YAML → 服务进入 failed，`systemctl status` 显示触发 StartLimit 后停止循环；修复后 `restart` 恢复。
- [ ] egress 共存：写入 `runtime.egress`（含 deny 规则）+ 平台下发模型 egress → `nft list table inet axivow_egress` 同时包含 `yaml_out` 与 `model_out`；撤销模型策略后 `yaml_out` 规则仍在。
- [ ] DNS：启用 `local_dns.set_system_dns=true` → `resolvectl status` 显示 127.0.0.1 或 drop-in 存在；停服务后恢复原 DNS。
- [ ] hosts：启用 hosts 层 → `/etc/hosts` 出现 `axivow-egress-v1` 区间；停服务后区间消失，其他行不变。
- [ ] 崩溃恢复：`kill -9` Agent 进程（或 `systemctl kill -s KILL`），重启后遗留表/状态文件被 `Reconcile` 清理并按新配置重建。
- [ ] 本地 purge：返回码 0；无进程、无 unit、`nft list table inet axivow_egress` 报不存在、`/etc/axivow` 不存在、`curl` 外网正常、`getent hosts` 正常。
- [ ] purge 幂等：第二次 purge 返回 0，所有步骤 `skipped`。
- [ ] purge（配置损坏）：`echo '{' > /etc/axivow/agent.yaml` 后 purge 返回 0，网络恢复、服务删除。
- [ ] 远程卸载：控制台下发后端点从列表消失；VM 网络正常；无残留 unit 与二进制。
- [ ] 每用户 helper：登录用户 `systemctl --user status axivow-agent-helper` 在 purge 后为 not-found；`~/.axivow` 无 Axivow 自有文件。
- [ ] macOS VM：launchd 重装后 PID 变化；`pfctl -a com.axivow.egress -sr` 为空；helper LaunchAgent 被删除；`networksetup -getdnsservers` 恢复原值。

## 8. 风险与缓解

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| Backend 尚未在部署中启用 `grpc_tls` | 新安装脚本拒绝安装，运维误以为安装器故障 | 启用顺序写入 runbook；错误信息给出 `agent_install.allow_insecure_grpc` 临时开关与风险说明；默认仍拒绝 |
| Agent 默认 TLS 与自签证书不匹配 | 首次连接失败，端点离线 | 安装脚本分发服务端 CA；`server_name` 显式生成；日志区分证书错误与网络错误（W4 负责重连提示） |
| 单表多链迁移旧单链表 | 规则短暂为空或渲染失败 | 单次 nft 事务原子替换；失败保留旧表；`Reconcile` 兜底删除孤儿表 |
| egress 改动破坏主机网络 | 端点断网 | 所有默认拒绝链自动包含 loopback/Backend 保护规则；应用前只删除 `axivow_egress`；purge 与启动自愈都能恢复；VM 验收覆盖断网场景 |
| purge 误删用户数据 | 数据丢失 | 严格白名单 + `.axivow-managed.json` 标记；不删除 `.axivow` 目录本身；未知文件保留并在报告中列出 |
| systemd `ReadWritePaths` 与实际写入仍不一致 | 运行期 failed | 本方案把 Home 写入移出 daemon（helper 自写），并显式放行 `/etc/hosts`、resolved drop-in；VM 清单逐项验证 |
| 卸载时服务仍在运行并重新施加规则 | 恢复后又被覆盖 | purge 第一步停服务并 disable；远程清理先停服务再恢复网络；状态文件最后删除 |
| 配置备份/重写丢失运维自定义 | egress 配置被重置 | 覆盖前备份并打印路径；`reconfigure` 明确告知；runbook 要求核对 `runtime.egress` |

## 9. 完成定义

- 所有任务 checkbox 完成，`go test ./agent/... ./backend/internal/transport/http/...`、`go vet`、`gofmt -l` 通过，三平台交叉编译通过。
- `installer_test.go` 能证明生成的脚本包含 TLS 块、加固单元与升级重启命令。
- `Purge` 的单元测试证明幂等、损坏配置可执行、失败逐项报告。
- 文档更新完成，VM 验收清单尚未执行的项在交付报告中逐条标注“需 VM 验证”，不得声称已验证。
