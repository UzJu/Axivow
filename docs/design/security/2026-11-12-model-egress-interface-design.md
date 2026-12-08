# 模型地址访问控制：接口设计（评审定稿）

> 状态：P0a / P0b / P0c 已实现并通过单元测试；DNS、本地 DNS、IP 规则三层已在
> macOS 测试 VM（10.211.55.9）以 root 真实执行并验证回滚。P1 的本地代理、
> 可达性探测与 egress 汇总已实现；配置准入（Claude Code / OpenClaw / Codex / Cline）
> 与 macOS 系统代理导入也已实现，见下方“实现状态”表。
>
> 版本：v3。经两轮代码核对与对抗性评审，修正初稿 8 处事实错误、修订版 11 处遗留问题。

## 实现状态（当前）

| 能力 | 状态 | 证据 |
| --- | --- | --- |
| `egress` 策略分类、校验、clamp、发布/回滚/校验端点 | 已实现 | `backend/internal/policy/egress.go`、`transport/http/egress_policy.go`，单测覆盖越权、白名单拒绝、回滚发布 |
| 策略合并进 bundle、能力门控渲染、内容哈希版本 | 已实现 | `dlp/bundle.go`、`storage/postgres/policy.go`、`agentgrpc/policy.go`，单测覆盖带/不带 egress 的渲染与解析 |
| `EgressReport` 协议与后端入库 | 已实现 | `api/proto/.../agent.proto`、`agentgrpc/egress.go`、`00085_model_endpoint_egress.sql` |
| 详情与汇总查询 | 已实现 | `model_usage.go` 详情附加 `egress`；`GET /model-endpoints/egress-summary` |
| 控制台策略编辑与地址状态 | 已实现 | `pages/protection/model-access`、`pages/ai-models/egress-status.tsx` |
| hosts 精确阻断 + 启动 reconcile | 已实现 | `agent/internal/egress/hosts.go`；VM 测试验证解析返回 0.0.0.0、回滚后清除 |
| 本地 DNS（通配）+ 系统 DNS 备份/恢复 | 已实现（macOS） | `localdns.go`、`systemdns_darwin.go`；VM 测试用随机子域验证黑洞与 DNS 还原 |
| IP 规则层（域名解析 → pf/nft/netsh） | 已实现 | 复用 `platform/egress`；修复 pf `proto` 顺序；VM 测试验证 anchor 规则与清除 |
| 本地 CONNECT 代理（连接记录、PID 归因） | 已实现，未导入 | `proxy.go`、`peerpid_*.go`；单测覆盖放行与拒绝 |
| 可达性探测 | 已实现 | `app/model_probe.go`，单测覆盖私网跳过与上限 |
| 配置准入（Claude Code 托管配置） | 已实现 | `config_admission.go`；合并且只删除自有条目，非法 JSON 拒绝覆盖；VM 集成测试验证合并与还原 |
| 配置准入（OpenClaw / Codex / Cline） | 已实现 | `config_products.go`：移除 base_url 命中被禁主机的 provider，按文件保存原值用于还原；单测覆盖三种格式 |
| 进程级策略 | 已实现 | 策略 `processes` 字段；代理按 PID→进程路径匹配，DNS/IP 层跳过进程规则；单测覆盖路径/基名匹配与无归因跳过 |
| 终端作用域 | 已实现 | 规则 `endpoints`（安装 ID）；Agent 在应用前按本机安装 ID 过滤，留空等于全部终端 |
| 已采集地址清单 | 已实现 | `GET /api/v1/model-endpoints/addresses`：按 host:port 聚合地址并附带最新 egress 证据 |
| 系统代理导入（HTTP/HTTPS） | 已实现（macOS） | `systemproxy_darwin.go`；VM 集成测试验证设置与关闭 |
| PAC 作用域代理 | 已实现（macOS） | `pac.go` + `SetSystemPAC`；只把被禁主机送入代理，其余 DIRECT；单测与 VM 集成测试 |
| Linux 系统 DNS 改写 | 已实现并测试 | `systemdns_linux.go`，Docker Linux 容器内测试备份/还原 |
| Windows hosts / DNS / 防火墙 | 已实现并实机验证 | Windows 11 VM：hosts 写入/还原、DNS 静态设置/恢复、防火墙规则创建/查询/删除全部通过 |

已发现的既有问题：`agent/internal/adapter/hermes` 的 `TestE2EHermesCLIHooksTest`
在干净 HEAD 上同样失败，与本次改动无关。

Windows 实机测试发现并修复：hosts 原子重命名被系统占用（改为原地写入）、
netsh 网卡枚举依赖英文输出（改为 PowerShell 按接口索引）、netsh 不再接受
`group=`（执行层改为 `New-NetFirewallRule`）、Windows 防火墙拒绝环回 IPv6
地址（Windows 适配层跳过 loopback 规则，环回流量本就不经防火墙）。

### 端到端验证（2026-11-13）

在独立测试库 `axivow_e2e`（开发库 schema 与身份/策略数据克隆，验证后删除）上
完成真实闭环：

1. 发布 runtime `mode=block`（`block_published`）与 egress block 策略（`block_published`）。
2. macOS 测试 VM 上的 Agent 真实 enroll（`endpoint_id=e03ad8b7…`），经 SSH 反向隧道连接主机后端。
3. Agent 日志显示收到并应用 `bundle-1-2-…-eg-1-2039e030`（含 egress 的签名 bundle）。
4. VM 的 `/etc/hosts` 写入 `0.0.0.0 example.com` / `:: example.com`，解析返回 `::`。
5. 后端 `egress-summary` 返回 `blocked: 1`，`dns` 层 `applied: 1`。
6. 模型详情中该地址为 `expectation=block`、`effective_action=block`、
   `delivery_state=delivered`、`observed.state=blocked_by_resolver`（证据来源 probe）。
7. 发布空规则 egress revision 并切换为 observe 后，Agent 应用
   `bundle-…-eg-2-d3f1e673`，hosts 区块自动清除，验证策略驱动撤销。

未在浏览器中操作控制台页面（API 层已验证，前端仅 `tsc` 与 antd lint）。

### 多平台端到端与控制台（2026-11-13）

在 macOS、Windows 11、Ubuntu 24.04 三台测试 VM 上分别完成真实链路：

- **Windows 11**：Agent 作为 SYSTEM 真实 enroll，收到 `bundle-…-eg-1-…`，
  `C:\Windows\System32\drivers\etc\hosts` 写入 example.com 黑洞；
  后端汇总 `blocked=2`（macOS + Windows）。Windows 探针受 DNS 缓存影响，
  该行 `observed=not_enforced_unknown`，但 `dns` 层 `applied`，未虚报为已阻断。
- **Ubuntu 24.04**：Agent 在真实用户 `/home/parallels` 下发现端点并 enroll，
  收到 `bundle-…-eg-2-…`，`/etc/hosts` 写入黑洞，`getent hosts example.com`
  返回 `::`；后端汇总 `blocked=1`，该行 `observed=blocked_by_resolver`。
- **控制台（Playwright）**：管理员登录后，模型访问控制页正确显示
  `block_published`、规则数 1 与策略 YAML；点击“校验”触发
  `POST /api/v1/egress-policy/validate` 返回 200；AI 模型详情“访问控制”列
  显示“已阻断”，无浏览器控制台错误。

测试库、测试 Agent、临时密钥与隧道均已清理；Ubuntu VM 已恢复为测试前的挂起状态。
> 前置方案：`docs/design/security/2026-11-03-model-endpoint-egress-control.md`。

## 0. 已核实的事实（不可再假设）

| # | 事实 | 依据 |
| --- | --- | --- |
| 1 | 策略解析严格作用于**整份文档**；旧 Agent 遇到未知字段会拒绝整份 bundle | `policy_yaml.go:69-71`、`policy_bundle.go:138` |
| 2 | Backend `RuntimeSectionFromPolicyYAML` 用裸 `yaml.Unmarshal`，只取 Version/Mode/Products/Judgment，其余字段静默丢弃 | `backend/internal/dlp/bundle.go:283-314` |
| 3 | bundle version 只含 revision 号，不含内容哈希；同 revision 覆盖后重发布不会重发 | `backend/internal/storage/postgres/policy.go:291-295`、`agentgrpc/policy.go:39` |
| 4 | Agent 收到即解析保存，不做版本比较；"跳过更新"发生在服务端 | `agent/internal/runtime/cache.go:33,89`、`agent/internal/app/policy.go:13-32` |
| 5 | agentgrpc 已实现 6 类消息，未知 oneof 静默忽略（无 default 分支） | `agentgrpc/connect.go:116-141` |
| 6 | `platform/egress` 只内置 loopback 保护；backend/模型端点必须由调用方传 `ProtectedEndpoint` | `platform/egress/egress.go:214-247`、`app/egress.go:101-131` |
| 7 | 资产快照是清单语义，`complete=true` 会删除缺失项，不能承载动态状态 | `agentgrpc/assets.go:165-197` |
| 8 | 地址证据在 `endpoint_asset_observations.metadata`（不是 `display_metadata`，后者是查询别名） | `00009_asset_observation_metadata.sql:5`、`storage/postgres/model_usage.go:122` |
| 9 | 只有 `sensitive_data` 有 section 级 GET/PUT 先例 | `router.go:282-283` |
| 10 | 权限码已有 read/draft/publish_observe/publish_block/rollback | `identity/rbac.go:40-44` |
| 11 | `MaxRules=256`；地址分类已有 official/aggregator/self_hosted/relay/unknown/mixed | `platform/egress/egress.go:33`、`inventory/endpoint_class.go:15-34` |
| 12 | 最新迁移 `00084`，下一个是 `00085` | `backend/migrations/` |

## 1. I1：策略接口

### 1.1 独立分类 + 端点级能力门控

新增策略分类 `egress`（category 是自由文本，无 DB 约束），发布时合并进 bundle。但**不能按组织统一渲染**：只要有一个端点不支持 egress，整份 bundle 会被它拒绝，连带 DLP/研判策略一起失效。

因此按能力渲染两份 bundle：

| 变体 | 接收者 | 内容 |
| --- | --- | --- |
| `capable` | CapabilityReport 声明支持 `egress_policy` 的安装 | 含 `spec.runtime.egress` |
| `baseline` | 其余安装 | 不含该字段（整字段不渲染） |

门控依据 CapabilityReport，不依据作者手填的版本号；`min_agent_version` 仅作交叉校验与告警。离线端点不参与组织级判定，避免一个不升级的端点卡死全组织。

具体接口要求：

- 端点上报一项 endpoint-wide 能力 `policy:egress:v1`（忽略 product 维度）；未报告即按 baseline 处理。复用 `requiredCapabilityFor` 的"只有显式 supported 才通过"语义。
- 当前 `policy.Store.PublishedPolicyBundle(ctx, orgID)` 只接收组织，`deliverPolicyIfChanged` 也只传 orgID（`agentgrpc/policy.go:35`）。变体选择要求把它改为接收安装或能力变体，或新增 `PublishedPolicyBundleForInstallation`。这是 P0a 的第一项改动，不是可以绕过的细节。
- `sendPolicySnapshot` 每次连接独立发送，选择可在连接时计算；能力上报变化后下一次 push 自动切到另一变体。
- 现有 `PublishedPolicyBundle` 在 runtime/sensitive/judgment 全空时返回 `ok=false`；**只有 egress 的组织会被当成"无策略"**。必须把 egress 发布纳入 `ok` 判定，否则 egress-only 场景静默不生效。
- 能力矩阵已持久化在端点记录，`endpointCapabilities(ctx, inst)`（`agentgrpc/delivery.go:511`）可直接复用，不需要新的查询接口。

### 1.2 文档形状

```yaml
apiVersion: axivow/v1
kind: EgressPolicy
spec:
  revision: "3"                      # 展示与审计用；下发版本以 PolicySnapshot.version 为准
  default_action: allow              # allow | block | observe
  unknown_class_action: observe
  rules:
    - id: deny-unapproved-relays
      action: block
      hosts: [api.deepseek.com, "*.relay.example.com"]
      ports: [443]
      address_classes: [relay, aggregator, unknown]
      products: [claude-code, codex, openclaw, cursor]
      endpoints: ["ea72e636-819d-4802-aa22-c10d2428d4ed"]  # 安装 ID；留空=全部终端
      processes: ["/usr/bin/curl"]     # 可选：仅代理层可归因
      reason: "未批准的模型中转站"
  enforcement:
    config: enforce                  # enforce | off（层级 observe 已移除，旧文档按 off 处理）
    dns: enforce
    ip_rules: enforce
    proxy: off
    fail_mode: hold                  # hold | revert（revert 为 fail-open，需显式确认）
```

### 1.3 权限（复用既有码，不新增）

| 操作 | 权限 | 说明 |
| --- | --- | --- |
| 读取/校验 | `policies:read` | |
| 保存草稿 | `policies:draft` | |
| 发布 observe-only | `policies:publish_observe` | 所有 block 语义被 clamp 为 observe |
| 发布含 block | `policies:publish_block` | 与现有 runtime 策略同一码 |
| 回滚 | `policies:rollback` | 回滚同样过 clamp，不能把含 block 的旧修订降权重发 |

`default_action=block`（白名单制）在 P0 禁止发布；P1 启用时要求一份持久化的 observe 预演记录（端点、时长、覆盖地址数），否则发布接口返回 422。

### 1.4 动作 clamp（Backend 与 Agent 双层）

1. 发布与回滚共用同一个 clamp 函数：运行时 mode=observe 时，所有 block 动作降为 observe。
2. Agent 收到后再按本地已知 mode 复核一次，防止 Backend 版本差异。
3. 上报中增加 `effective_action`；`expectation=block` 但 `effective_action=observe` 时记 drift `clamped_by_mode`。

生效模式取最严格：runtime 或 egress 任一为 observe 时 `effective_mode=observe`；只有两者都是 block 才真正执行 block。egress 分类自身也有 mode，不能只看 runtime。

## 2. I2：执行接口

### 2.1 Resolver 契约（防自毒）

```go
type Resolver interface {
    // 必须直连上游 DNS，绕过 hosts 与本地解析器。
    Resolve(ctx context.Context, host string) ([]netip.Addr, error)
}
```

- 上游 DNS 在应用黑洞前捕获并固定；策略可覆盖。
- 启动 reconcile 时**先清理上次残留**（hosts 区块、pf/nft/netsh 规则），再解析 protected 端点，避免被残留规则污染。
- 重解析失败保留上次 IP 集并标 `stale`；解析失败或 stale 的规则，`ip_rules` 状态强制 `failed`/`unresolved`。
- 单主机 ≤32 个地址、单策略 ≤4096；`MaxRules=256` 沿用现有校验。

### 2.2 Enforcer

```go
type Enforcer interface {
    Layer() Layer
    Capability(product string) Capability
    Apply(ctx context.Context, plan CompiledEgress) (ApplyResult, error)
    Revert(ctx context.Context) error
}
```

| 层 | 实现 | P0 |
| --- | --- | --- |
| `config` | 各产品托管配置 | 是 |
| `dns` | hosts 精确黑洞 | 是 |
| `ip_rules` | `agent/internal/platform/egress`（pf/nft/netsh） | 是 |
| `proxy` | 本地 CONNECT 代理 | 否 |

`ipRulesEnforcer` 必须显式传入 `ProtectedEndpoint`：backend、控制平面、以及策略标记为 allow 的模型端点。模型端点放行是新增能力，需明确 IPv6、端口与数量上限。

### 2.3 Windows 安全冲突

- 任一 deny 规则解析 IP 与 protected 集合相交 → 拒绝该规则，上报 `safety_conflict`，整层状态为 `partial` 或 `failed`。
- 相同相交检查在 macOS/Linux 也执行并上报，但允许通过规则顺序表达 allow-before-deny。
- `default_action=deny` 在 Windows 继续返回 `unsupported`。

### 2.4 生命周期

- 应用顺序：config → dns → ip_rules → proxy；撤销反向。
- Windows `ApplyEgress` 先删旧规则组再逐条添加（`windows/egress.go:126-134`），中途失败会留下部分规则并产生一段无保护窗口，错误信息也只说"可能部分生效"。要求改为先以新前缀写入、成功后再删旧前缀；做不到时必须在报告中把该窗口标为 `partial` 并记录起止时间，不能报 `applied`。
- 策略过期：`hold`（默认）保持规则并上报 `policy_expired_held`；`revert` 清除规则并上报。`revert` 是 fail-open，等于策略到期即解除保护，必须在 UI 明示并单独确认。
- 启动 reconcile：按 §2.1 顺序清理残留，再应用当前策略。
- 本地紧急开关：`runtime.egress.emergency_off`（不复用既有 `kill_switch` 动作名，避免与杀进程/会话语义混淆）。
- 卸载：恢复 hosts、删除规则组与配置写入。

### 2.5 Agent 侧应用与过期的实现约束

读完 `app/policy.go` 与 `runtime/cache.go` 后确认，以下四点必须显式处理，否则会出现"策略到期悄悄解除保护"：

1. **`applyPolicy` 只在收到新策略时运行**（`app/policy.go:13-33`）。长驻 daemon 不会主动检查过期，必须新增到期定时器（在 `ExpiresAtUnixNano` 触发，并每日复核），按 `fail_mode` 执行 hold 或 revert。
2. **不能复用 `normalizeLoadedPolicy` 的降级逻辑**。它在过期时把 `Mode` 改成 observe（`cache.go:153-162`）；egress 若跟着这个 Mode 走，等于到期自动 fail-open，和 `fail_mode=hold` 的默认语义冲突。egress 的过期行为只由 `fail_mode` 决定，Mode 降级只影响 DLP/研判元数据。
3. **快照签名有效期是 30 天，而服务端只在 version 变化时重发**（`policy.go:39-41`、`server.go:42`）。连接持续超过 30 天且策略无变更时，缓存会过期。要求服务端定期重发同一 version 的快照以续期（建议 12–24 小时），或 Agent 对 egress 采用独立的续期与过期策略；两者必须选一个并写明。
4. **应用失败不能被吞掉**。`applyPolicy` 保存成功后调用 egress manager；任一层失败都要上报 `failed`/`partial`，不能因为 YAML 保存成功就报 delivered。

另需确认：策略缓存是 0644、目录 0755（`cache.go:14-17`），供用户级 Hook 读取。egress 的主机清单会进入这个文件，本机任意用户可读。若客户认为内部中转域名敏感，需要把 egress 块拆到 0600 的独立缓存；这属于产品决策，不是实现细节。

## 3. I3：上报接口

### 3.1 proto

`AgentMessage.oneof body` 追加字段 8：

```proto
message EgressReport {
  string report_id = 1;
  uint64 snapshot_seq = 2;
  string policy_version = 3;
  string policy_revision = 4;
  string policy_source = 5;           // platform|local|none
  bool has_egress_policy = 6;         // 是否收到 egress 块；"withheld" 由服务端判定
  int64 observed_at_unix_nano = 7;
  repeated LayerCapability capabilities = 8;
  repeated LayerApplyResult apply_results = 9;
  repeated ModelEndpointEgress endpoints = 10;
  uint32 part = 11;                   // 分片序号，从 0 开始
  uint32 parts = 12;                  // 总分片数
}

message ModelEndpointEgress {
  string asset_id = 1;
  string address_key = 2;             // 建议值；Backend 重新规范化
  string host = 3;
  int32 port = 4;
  string agent_product = 5;
  string expectation = 6;
  string effective_action = 7;        // 经 clamp 后的实际动作
  repeated LayerResult enforcement = 8;
  ObservedEvidence observed = 9;
  repeated string drift = 10;
}
```

`LayerCapability` 只在报告级出现一次；端点级只报 `enforcement` 与 `observed`。

### 3.2 可信边界

- `address_key` 由 Backend 按 `(scheme, host, port, path)` 重新规范化；不一致记 `address_key_mismatch`。
- `asset_id` 必须是该安装已上报资产，否则丢弃。
- `snapshot_seq` 单调递增，旧序号丢弃。
- 旧服务端静默丢弃该帧；上线顺序必须是服务端先支持。

## 4. I4：查询接口

### 4.1 存储

`00085_model_endpoint_egress.sql`：

```sql
CREATE TABLE model_endpoint_egress (
    organization_id uuid NOT NULL,
    endpoint_id     uuid NOT NULL,
    agent_product   text NOT NULL,
    address_key     text NOT NULL,
    host            text NOT NULL,
    port            integer NOT NULL,
    policy_version  text NOT NULL,
    policy_revision text NOT NULL,
    policy_source   text NOT NULL,
    delivery_state  text NOT NULL,
    expectation     text NOT NULL,
    effective_action text NOT NULL,
    enforcement     jsonb NOT NULL,
    observed        jsonb NOT NULL,
    drift           text[] NOT NULL DEFAULT '{}',
    snapshot_seq    bigint NOT NULL,
    observed_at     timestamptz NOT NULL,
    PRIMARY KEY (organization_id, endpoint_id, agent_product, address_key)
);
```

不使用 `endpoint_asset_observations`：唯一键无地址维度，且快照语义会误删。

### 4.2 端点

```text
GET  /api/v1/egress-policy                      policies:read
PUT  /api/v1/egress-policy                      policies:draft          (带 expected_revision)
POST /api/v1/egress-policy/publish              policies:publish_*      (带 expected_revision)
POST /api/v1/egress-policy/rollback             policies:rollback       (带 expected_revision)
POST /api/v1/egress-policy/validate             policies:read
GET  /api/v1/model-endpoints/addresses          assets:read             (按 host:port 的地址清单与 egress 证据)
```

`GET /api/v1/model-endpoints/{key}/endpoints` 的 item 追加 `egress` 对象。地址关联：把 `metadata.endpoint`/`metadata.base_url` 经 `normalizeEndpoint` 后与 `address_key` 比对。

地址字段的取值优先级：`metadata.endpoint` → `metadata.base_url` → `metadata.base_url_host`。`ResolveModelEndpointAddresses`（`inventory/endpoint_address_resolve.go:10`）已经把同端点、同产品、同 scope 的 provider `base_url` 回填到模型声明上，查询侧直接用即可。OpenClaw 只写 `base_url_host`（形如 `https://api.example.com`，无路径），`normalizeEndpoint` 会归一化为 `https://api.example.com`，可以作为合法 key；egress 规则按 authority（host + 默认端口）匹配，路径只用于展示。

`address_key` 定义为 `normalizeEndpoint` 的输出：小写 scheme、小写去尾点 host、显式或默认端口、可选路径，去 userinfo/query/fragment。缺失的路径与端口允许省略，不补造。

`Rollback` 当前只创建新 revision 并把策略状态置为 `rolled_back`，**不会自动发布**（`storage/postgres/policy.go:157-175`）。egress 的回滚必须定义为"创建新 revision 并立即发布"，否则界面显示已回滚、端点实际收到的策略没变。

历史观测没有 `address_key`，且 `ModelEndpointObservation` 当前不含地址字段。因此：查询时用 metadata 现场推导；推导失败或该地址暂无 egress 记录时，`egress` 为空而不是返回默认 allow。P0a 之后的新观测在写入时补 `address_key`。

### 4.3 错误码

| 码 | 场景 |
| --- | --- |
| `invalid_egress_policy` | 结构/字段/配额校验失败 |
| `egress_permission_denied` | 含 block 语义但缺少 publish_block |
| `egress_revision_conflict` | expected_revision 不匹配 |
| `egress_allowlist_dry_run_required` | 白名单制缺少预演记录 |
| `egress_safety_conflict` | deny 与 protected 相交 |
| `egress_withheld` | 当前无端点满足能力要求 |

## 5. 状态语义

### 5.1 列表与详情的展示口径

模型列表（`/model-endpoints`）按**模型身份**聚合，egress 状态按**地址**产生，两者粒度不同，不能直接塞一个状态：

- 列表行显示该模型身份下所有地址的聚合结果：取最严重状态（`withheld`/`failed` > `partial` > `applied` > `allow`），并给出计数（如"3 个地址已阻断，1 个未生效"）。
- 详情抽屉（`loadObservations`）按 `(endpoint, product, address_key)` 展示逐条状态，这是唯一能看到"哪台机器、哪个地址、哪一层"的地方。
- 模型身份没有任何地址证据时显示"无地址证据"，不显示 allow。

前端色调不能复用 `addressClassTone`（它把 relay 标成 error）。egress 需要独立映射：`applied` 成功色、`partial` 警告色、`failed`/`withheld` 错误色、`unsupported`/`off` 中性色。实现前按项目约定用 antd MCP 查询 `Tag`/`Badge` 的 props 与语义化样式，不凭记忆写。

### 5.2 字段语义

| 字段 | 取值 |
| --- | --- |
| `delivery_state`（服务端派生，不由 Agent 上报） | `delivered` / `withheld` / `not_applicable` |
| `expectation` | `allow` / `block` / `observe` |
| `effective_action` | `allow` / `block` / `observe`（clamp 后） |
| `layer` | `config` / `dns` / `ip_rules` / `proxy` |
| layer `state` | `applied` / `partial` / `failed` / `unsupported` / `off` |
| `observed.state` | `allowed` / `blocked_by_resolver` / `blocked_by_proxy` / `removed_from_config` / `not_enforced_unknown` |
| `drift` | `policy_unenforced` / `policy_stale` / `observation_stale` / `dns_drift` / `config_drift` / `safety_conflict` / `clamped_by_mode` |
| `evidence_source` | `local_resolver` / `proxy` / `probe` / `none` |

硬规则：

- 只有本地解析器或代理的决策日志才能产生 `blocked_by_*`；hosts 层只能报 `applied`。
- `delivery_state != delivered` 或没有任何层 `applied` 时，UI 不得显示为绿色。
- `expectation != effective_action` 必须显示为被 clamp，而不是已阻断。

## 6. 版本与重发（必须项）

```text
bundle_version = "bundle-" + runtimeRev + "-" + sensitiveRev
               + "-" + egressRevOrZero
               + "-" + judgmentUpdatedUnixNano
               + "-" + sha256(rendered_bundle)[:8]
```

- 内容哈希保证：同 revision 被覆盖、门控翻转、withheld 状态变化都会产生新 version。
- `deliverPolicyIfChanged` 继续只比较 version，不需要改比较逻辑。
- 每个组织缓存两份渲染（capable/baseline），各自有 version。
- `sendPolicySnapshot` 把同一字符串同时写入 `PolicyVersion` 与 `Revision`，格式变化对 Agent 与审计可见；不要把无法解析的随机值放进版本号。
- 渲染缓存键为 `(runtimeRev, sensitiveRev, egressRev, judgmentNano, variant)`；push 轮询直接取缓存，不在每个推送周期重算哈希。
- 现状是版本号由 `publishedRevisionLabel` 生成、只含 revision 数字，而 `UpsertRevision` 对同一 revision 使用 `ON CONFLICT DO UPDATE` 覆盖内容（`storage/postgres/policy.go:95-99`）。因此"覆盖后版本不变"是必然发生的，不是边缘情况；内容哈希是修复项，不是优化项。

## 7. 编辑、并发与审计

- `PUT` / `publish` / `rollback` 全部带 `expected_revision`（CAS）；冲突 409。
- 发布、回滚、clamp、withheld、紧急开关写审计。
- egress 与 runtime/sensitive 发布共享 bundle 版本；三者发布串行化或使用同一事务生成版本，避免并发发布产生同 version 不同内容。
- P0 全组织生效，不做分组灰度；UI 明确提示。

## 8. 分阶段

| 阶段 | 内容 | 可验证性 |
| --- | --- | --- |
| P0a | 策略分类、权限与 clamp、能力门控渲染、内容哈希版本、`EgressReport` + handler、`model_endpoint_egress` 表、详情字段与三态展示 | 能验证"策略已下发/被扣留/未执行"，不产生绿色假象 |
| P0b | `config` 层（Claude Code）+ `dns` 层（hosts 精确）+ reconcile + 紧急开关 | 能验证真实阻断与撤销 |
| P0c | `ip_rules` 层（域名解析、Windows 冲突检查） | 覆盖 Cursor 等非代理客户端 |
| P1 | 通配与本地解析器、`proxy` 层、连接记录、进程级策略、主动探测、汇总接口、白名单制 | |

P0 不做：代理、进程级、主动探测、通配、汇总接口、灰度分组、白名单制。

## 9. 沿用现有实现（不再是待确认）

- 规则数上限：沿用 `MaxRules=256`。
- 地址分类：沿用 `official/aggregator/self_hosted/relay/unknown/mixed`。
- 迁移编号：`00085`。
- 权限码：沿用 `policies:read/draft/publish_observe/publish_block/rollback`。

## 10. 仍需确认

1. 能力门控的 CapabilityReport 字段名与 `requiredCapabilityFor` 如何复用（需读 `agentgrpc/delivery.go` 现有实现后定名）。
2. 两份 bundle 渲染的缓存与发布原子性。
3. hosts 精确主机上限与写入冲突策略。
4. IP 规则层对 CDN 共享 IP 的误伤，是否只对 `self_hosted`/`relay` 启用。
5. 审计中主机清单的脱敏级别。
