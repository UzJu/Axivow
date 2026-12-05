# 大模型 URL 访问控制方案（多执行面版）

> 状态：调研与设计提案，已被 2026-11-12 接口设计取代/部分实现；当前状态以 [`2026-11-12-model-egress-interface-design.md`](2026-11-12-model-egress-interface-design.md) 和代码为准。
> 修订说明：前两版都在"端点硬拦截流量"这一条路上加码（先是系统扩展/内核驱动，后是强制 CONNECT 代理）。本版改为**一个策略、四个可插拔执行面**，按产品能力组合使用，不再要求任何单一机制覆盖全部场景。

## 1. 设计原则

1. **一个策略源，四种执行适配器**。Backend 只定义"哪些模型地址允许/禁止"；探针按产品和平台选择能用的执行面，并如实上报覆盖到哪一层。
2. **不做硬承诺**。每个（端点 × 地址 × 产品）都记录"策略期望、已施加的执行面、实际观测"，三者不一致时显示为漂移，而不是显示为已保护。
3. **每层可独立上线、可独立回滚**。配置准入和 DNS 层是首版主力；系统代理与网关按客户环境启用。

## 2. 策略模型

```yaml
spec:
  version: 13
  mode: block
  egress:
    model_endpoints:
      default_action: allow          # allow | block | observe（必填）
      rules:
        - id: deny-unapproved-relays
          action: block
          hosts: ["*.relay.example.com", "api.deepseek.com"]
          ports: [443]
          address_classes: [relay, aggregator, unknown]
          products: [claudecode, codex, openclaw, cursor]
          reason: "未批准的模型中转站"
      unknown_class_action: observe
    enforcement:
      config_admission: enforce      # enforce | observe | off
      dns: enforce
      system_proxy: off              # 按客户环境启用
      gateway: off
      fail_mode: closed
```

- **deny 优先**，多规则命中取最严格动作。
- **按类别编辑、按主机物化**：Backend 用现有 `ClassifyEndpoint`（`backend/internal/inventory/endpoint_class.go:150`）把 `address_classes` 展开为具体主机，Agent 不内置域名表。
- 复用现有 ed25519 签名、过期、`failureMode`；每条执行记录带 `policy_version`。
- `default_action`、`unknown_class_action`、`fail_mode` 必填，禁止隐性默认。

## 3. 四个执行面

### 3.1 配置准入（config admission）

**机制**：探针读取各产品的模型配置，把命中 block 的端点从 provider 列表移除、禁用，或把 base_url 改写成受控值。探针以 root 运行，`installfile.Update` 已能原子写任意配置路径（`agent/internal/adapter/installfile/installfile.go:36`、`:92`）。

| 产品 | 可写入的位置 | 能做什么 |
| --- | --- | --- |
| Claude Code | `managed-settings.json`（macOS `/Library/Application Support/ClaudeCode/`，Windows `C:\Program Files\ClaudeCode\`，Linux `/etc/claude-code/`；路径已在 `adapter/claudecode/settings.go:91`） | `allowedProviders` 限制 provider 类型、`env` pin `ANTHROPIC_BASE_URL`、`permissions.deny` 拦 WebFetch 域名、模型允许/拒绝列表 |
| Codex CLI | `requirements.toml` | 强制 `model_provider` 与 `model_providers`，本地同名配置被拒 |
| Cline 扩展 | Remote Configuration | 锁定 provider 与 baseURL（Desktop/CLI 不受管） |
| OpenClaw | `openclaw.json` 的 `models.providers` | 移除/禁用被禁 provider |
| Cursor / Kilo / Roo / Hermes | 无托管配置能力 | 不支持，转交 DNS 层 |

**要求**：读-改-写合并、写前备份、原子替换、保留未知字段、不覆盖客户 MDM 已有策略；策略变更或卸载时能回滚。用户改回配置时由漂移检测发现并回写。

**边界**：只能管"配置里写了该端点"的用法；用户临时在命令行/界面里输入其他地址管不到。`allowManagedHooksOnly` 会连带禁用 Axivow 自己安装的用户级 Hook（现有安装逻辑遇到它会失败，`settings.go:144`），若设置该键必须同时把 Hook 装进 managed 层。

### 3.2 DNS 层（hosts + 本地解析器）

**机制**：探针维护一段带标记的 hosts 区块，把被禁域名解析到 `0.0.0.0` / `::`；需要通配时运行本地 DNS 解析器（loopback），系统 DNS 指向它，命中清单与后缀通配返回 `0.0.0.0`/NXDOMAIN，其余查询转发上游。

**覆盖**：所有走系统解析器的程序，与产品无关。Node 客户端（Claude Code、Codex）默认用 `getaddrinfo`，因此这一层对它们有效。

**新增能力（本地解析器）**：

- 后缀通配 `*.relay.example.com`。
- 每次查询记录域名、时间、来源（尽力取进程）、决策，作为"有人尝试访问"的证据。
- 可按策略返回不同结果（黑洞 / NXDOMAIN / 正常转发）。

**限制**：DNS 缓存与长连接会让变更延迟生效；DoH/DoT、自带解析器、硬编码 IP 可绕过；本地解析器影响全机，必须保证转发可用与故障回退，否则等于断网。改动需 root，可被 sudo 用户篡改，需定期校验并回写。

### 3.3 本地过滤代理

**机制**：探针在 loopback 起 HTTP/CONNECT 过滤代理，按 `host:port`（HTTP 请求还可按路径）判定放行或拒绝；隧道内不做 TLS 解密。

**连接记录**：每次连接记录目标 host、端口、决策、时间、来源进程、策略版本；不记录请求体与响应体。

**进程归因**：

| 平台 | 方式 | 可信度 |
| --- | --- | --- |
| macOS | 已接受连接上 `getsockopt(LOCAL_PEERPID)` | 高 |
| Linux | `SO_PEERCRED` 取 pid/uid | 高 |
| Windows | 五元组匹配 `GetExtendedTcpTable` 快照 | 中低（PID 复用与竞态） |

**进程级策略**：可按进程路径、签名（macOS）、uid 决定某个进程能否访问某个域名。例如只允许 Claude Code 访问 `api.anthropic.com`，其他进程一律拒绝。

**前提**：只有**经过代理的连接**才有连接记录和进程归因。不读代理的客户端不会出现，需要下面的导入层或系统级过滤。

### 3.4 流量导入

| 手段 | 覆盖 | 代价 |
| --- | --- | --- |
| 配置准入（托管配置写 `HTTPS_PROXY`） | Claude Code、Codex、OpenClaw、Cline 扩展 | 改客户应用配置 |
| 系统代理 / PAC（只把模型域名指向代理，其余 DIRECT） | Chromium/Electron、系统 WebView、部分 CLI | Node 默认不读系统代理 |
| 系统级过滤（本期不做，见 3.6） | 所有进程，含 Cursor | 系统扩展 / 内核驱动 / eBPF |

### 3.6 系统级过滤（本期不做）

本期不引入系统扩展或内核驱动，因此不做系统级过滤。影响：

- Cursor 等不读系统代理、也没有可写托管配置的客户端，只受 DNS 层约束：域名被黑洞，但**没有连接记录，也没有进程级策略**。
- 控制台必须把这类产品标为"仅 DNS 阻断"，不能显示为完整防护。
- 如果后续客户要求覆盖 Cursor 的连接记录与进程级控制，再启用 macOS Network Extension / Windows WFP / Linux eBPF；这是独立的平台工程，不与本期用户态方案混做。
| 不导入 | 仍受 DNS 层约束，但没有连接记录与进程归因 | 无 |

### 3.6 系统级过滤（本期不做）

本期不引入系统扩展或内核驱动，因此不做系统级过滤。影响：

- Cursor 等不读系统代理、也没有可写托管配置的客户端，只受 DNS 层约束：域名被黑洞，但**没有连接记录，也没有进程级策略**。
- 控制台必须把这类产品标为"仅 DNS 阻断"，不能显示为完整防护。
- 如果后续客户要求覆盖 Cursor 的连接记录与进程级控制，再启用 macOS Network Extension / Windows WFP / Linux eBPF；这是独立的平台工程，不与本期用户态方案混做。

### 3.5 Axivow 网关（不在本需求范围）

本需求限定"没有网关"的场景，网关只作为未来企业部署形态记录，不作为设计依据。

## 4. 组合与优先级

```
策略判定（allow / block / observe）
        │
        ├─ 配置准入：让被禁端点"不存在于配置里"
        ├─ DNS 层：让域名"解析不到"
        ├─ 系统代理：让流量"到不了"
        └─ 网关：让请求"过不去"
```

- 四层是**叠加**关系，不是互斥：配置准入先降低可用性，DNS 提供与产品无关的兜底，代理补浏览器类客户端，网关提供集中审计。
- 同一端点多层命中时，状态按最强证据记录：`gateway_denied` > `proxy_denied` > `dns_blocked` > `not_configured`。
- 任一层失败不影响其他层；每层独立上报成功/失败/不支持。
- `fail_mode: closed` 只对代理层与网关层有意义；配置准入与 DNS 层失败时退化为"未生效"，不阻断。

## 5. 状态模型

每个（端点 × 地址 × 产品）记录四组正交字段：

| 字段 | 取值 |
| --- | --- |
| `policy_expectation` | `allow / block / observe` |
| `enforcement` | 每层一条：`config_admission / dns / system_proxy / gateway`，状态 `applied / failed / unsupported / off` |
| `observed_execution` | `blocked_by_gateway / blocked_by_proxy / dns_blocked / removed_from_config / allowed / unknown` |
| `probe_state` | `not_probed / reachable / dns_failed / tcp_failed / tls_failed / http_error / timeout / suppressed_by_safety` |

`blocked_by_policy` 只在有执行证据（配置已移除、DNS 已黑洞、代理/网关拒绝记录）时成立。连接失败不能反推为"被阻断"。`not_probed`、`unsupported` 不得渲染为绿色，沿用仓库既有 `CoverageGap`、`FieldCoverage=not_collected`、"未检查不构成安全结论"的约定。

**UI 建议**：每个模型端点显示"策略：禁止"+"执行面：配置 ✓ / DNS ✓ / 代理 —（客户端不支持）"+"最近观测"+"漂移标签"。漂移标签：`config_drift`、`dns_drift`、`proxy_config_removed`、`policy_stale`、`observation_stale`。

## 6. 代码落点

- 策略与签名：`agent/internal/runtime/policy_bundle.go`、`policy_verify.go`、`backend/internal/transport/agentgrpc/policy.go`（沿用）。
- 新包 `agent/internal/egress/`，四个适配器实现统一接口：

```go
type Enforcer interface {
    Name() string
    Capability(product string) Capability   // applied / observed / unsupported
    Apply(ctx context.Context, policy Policy) ([]Result, error)
    Revert(ctx context.Context) error
    Observe() []Observation
}
```

- 配置准入复用 `adapter/*/install` 与 `installfile.Update`；Claude Code 的托管配置路径复用 `adapter/claudecode/settings.go:91`。
- DNS 层放 `agent/internal/platform/{darwin,windows,linux}`，因为改 hosts/系统 DNS 是平台专属操作。
- 系统代理同理放平台包；PAC 生成与本地代理可复用 `judgebridge` 的 loopback 监听、capability 鉴权与限流骨架。
- 资产与状态：`agent/internal/inventory/asset.go` 增加 `reachability` 与 `enforcement`；`backend/internal/inventory/asset.go`、`model_usage.go` 增列与聚合；`frontend/src/components/AIInventory/model.ts`、`address-class.ts` 展示。
- 漂移检测：新增 watcher，复用现有事件通道上报。

## 7. 分阶段

| 阶段 | 内容 | 结果 |
| --- | --- | --- |
| P0（1 人周） | 策略 `egress` 模型（Backend 判定与存储）；资产状态字段；Console 三列展示 | 需求 2 的判定骨架 |
| P1（2 人周） | hosts 精确阻断 + 本地 DNS 解析器（通配、查询记录、篡改回写） | 通配阻断 + 解析侧证据 |
| P2（3 人周） | 本地过滤代理（CONNECT 判定、连接记录、LOCAL_PEERPID/SO_PEERCRED 进程归因） | 连接记录 + 进程级策略（仅限经代理流量） |
| P3（2 人周） | 流量导入：Claude Code / Codex / OpenClaw / Cline 托管配置写 `HTTPS_PROXY`；PAC 覆盖 Electron | 让主力客户端进入代理 |

系统级过滤（macOS Network Extension / Windows WFP / Linux eBPF）不在本期范围，见 3.6。

## 8. 风险与限制

1. **没有单一机制能覆盖全部**：四层叠加后仍有缺口——用户临时改地址、DoH、硬编码 IP、不支持配置锁定的产品。产品文案必须按层展示，不能用一个"已阻断"概括。
2. **配置准入可能被应用自身覆盖**：部分产品启动时会重写配置，需要 watcher 与自动回写，且回写本身可能与应用冲突，必须限流并记录。
3. **DNS 本地解析器影响全机**：必须保证转发可用、故障回退，否则等于断网。
4. **系统代理层对 Node 客户端无效**，不要把它当作主手段。
5. **网关是单点**，可用性与延迟需评估；离线场景不可用。
6. 所有写系统配置的操作都需要审计、备份、可回滚、卸载清理，且不能覆盖客户已有 MDM 策略。

## 9. 待验证

1. Claude Code `allowedProviders` 的合法枚举值，以及 `["firstParty"]` 是否真能阻止 `ANTHROPIC_BASE_URL` 指向第三方。
2. 各产品是否会重写自身配置文件、重写时机，以及探针回写是否会被覆盖。
3. hosts 与系统 DNS 在 macOS/Windows/Linux 上对 Node 客户端的实际生效情况与缓存延迟。
4. macOS/Windows 系统代理 + PAC 对 Electron 客户端的覆盖，以及是否影响其他业务流量。
5. Cursor 是否真的完全不读系统代理（官方文档与实测可能有差异）。

## Sources

- Claude Code 托管配置与路径：<https://code.claude.com/docs/en/managed-settings>、<https://code.claude.com/docs/en/settings>
- Claude Code settings 参考（`allowedProviders`、`availableModels`、`sandbox.network`）：<https://code.claude.com/docs/en/settings-reference>
- Claude Code 网络配置：<https://code.claude.com/docs/en/network-config>
- Codex requirements.toml：<https://github.com/openai/codex/commit/1aaa453ce2868e14c10089c226ebec265657cb27>
- Cline remote configuration：<https://docs.cline.bot/enterprise-solutions/configuration/remote-configuration/overview>
- OpenClaw 网络代理：<https://docs.openclaw.ai/security/network-proxy>
- macOS 网络设置（networksetup/PAC）：<https://developer.apple.com/documentation/technotes/tn3165-packet-filter-is-not-api>（pf 不适用说明）、<https://support.apple.com/guide/deployment/proxy-settings-depc9ba0a4c4/web>
- Windows 代理与 WinHTTP：<https://learn.microsoft.com/en-us/windows/win32/winhttp/netsh-commands-for-proxies>
- hosts 与解析行为：<https://learn.microsoft.com/en-us/windows-server/networking/dns/dns-client-resolution>
- CrowdStrike FQDN 防火墙（对照）：<https://www.crowdstrike.com/wp-content/uploads/2023/08/crowdstrike-falcon-firewall-management-data-sheet.pdf>
- 状态建模参考：<https://docs.aws.amazon.com/securityhub/latest/userguide/controls-overall-status.html>、<https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html>
