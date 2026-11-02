# DeepSeek Harness 会话可见性分层诊断记录

状态：**部分未验证**。本记录只写实际观察到的层，不把源码检查写成部署结论。

## 0. 结论（先读这句）

本次没有可用的专用 VM，也没有真实 DeepSeek Harness 安装，因此**没有完成**原计划的“首个断点”定位。已完成的只有源码层与合成流水线验证；用户侧“看不到会话”的具体断点仍未知。

## 1. 已核对的事实

| 层 | 状态 | 证据 |
| --- | --- | --- |
| 产品判断 | 未验证 | 无法确认用户使用的是 Harness 本身，还是 Claude/OpenCode 调用 DeepSeek 模型 |
| 配置 | 未验证 | 未读取任何用户配置文件；`configs/agent.yaml` 样例中 `integrations.deepseek_harness.enabled=false`，只能说明样例默认关闭 |
| 安装/bundle 加载 | 未验证 | 未执行 `dsh plugin list`，未读取实际 profile |
| 原生事件 | 未验证 | 未触发真实会话；事件名与签名来自上游核对提交 `ce7073d5…` 与源码阅读 |
| 本地接收 | 合成验证 | 夹具 → `HandleHook` → spool：事件身份、run、工具 ID、DLP 均有测试（`agent/internal/adapter/deepseekharness/pipeline_test.go`） |
| 上传/入库 | 部分验证 | Backend 摄入与生命周期投影在本地测试库通过（`backend/internal/storage/postgres/runtime_ingest_harness_test.go`）；真实 Agent→gRPC 未验证 |
| API/页面 | 合成验证 | trace/spans 与刷新调度器有单元测试；未在真实数据上打开页面 |

## 2. 为什么不能给出“首个断点”

分层诊断要求按配置 → 安装 → 原生事件 → 本地接收 → 上传 → 入库 → 页面逐层取证。缺少 VM 与真实 Harness 时，前四层没有任何可观察输出；用源码推断会违反“未观测不冒充已观测”。

## 3. 下一步（在有 VM 时）

1. 在 VM 内记录实际配置文件路径与 `enabled/home/profile/binary_path` 的非秘密值。
2. 确认 profile 由 `dsh plugin list` 选中自有 bundle，并核对 `node_modules/@axivow/dsh-security` 同时存在 `index.js`、`session.js`、`bridge.json`。
3. 触发一轮用户输入与一次无害工具调用，只记录事件名、Session ID、事件 ID、`run_id`、时间与计数。
4. 依次检查 helper 应答、用户 spool、daemon spool glob、上传 ACK、Backend 事件/会话、tree/trace API、页面。
5. 输出“首个断点 + 证据 + 尚未验证层”；未能观察到的层继续标 unknown。

## 4. 限度

- 本记录不证明任何部署配置已开启采集。
- 本记录不证明真实 Harness 事件顺序与上游类型定义一致。
- 合成测试通过不等于实机通过。
