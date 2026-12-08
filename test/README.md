# 集成测试与测试数据

跨进程集成测试和测试数据放在这里。单元测试与 `agent/` 或 `backend/` 中被测 Go 包同目录；测试数据使用合成内容，不包含真实 Skill、会话正文或凭证。

`test/integration/` 当前直接承载各产品 hook 的黑盒用例与 Gateway 保留/分区验证脚本；当按边界拆分时，使用 `integration/agent-backend/`、`integration/gateway/`、`integration/assessment/` 子目录。

## 分层与目录

| 层 | 目录 | 内容 |
| --- | --- | --- |
| L2 | `test/integration/` | 构建真实 `axivow-agent`，隔离 HOME 后验证 install/uninstall、hook stdin/stdout、spool；不安装真实 AI 产品 |
| L2 | `test/osmatrix/` | 在 Ubuntu/Windows Server/macOS 托管 runner 上运行真实二进制、Hook、安装卸载和三平台服务生命周期 |
| L3 | `test/e2e/` | 安装指定版本的真实 AI 产品，指向 fake 模型端点，验证 hook 触发、阻断与事件上报 |
| L4 | `test/vm/` | OS × 架构 × 安装包 × 服务管理矩阵的清单、计划与执行器骨架 |
| 工具 | `test/tools/fakellm/` | Anthropic Messages 与 OpenAI Responses/Chat Completions 的进程内假模型端点 |
| 工具 | `test/tools/fakebackend/` | 进程内 gRPC 假 Control Plane：Welcome、事件 ACK、PolicySnapshot |
| 配置 | `test/matrix/` | 版本矩阵 `matrix.yaml`、下载锁定 `lock.json`、加载与计划展开 |

## 常用命令

```bash
make test             # 全部 Go 测试（L3 在缺少产品时跳过）
make test-integration # L2
make test-e2e         # L3
make test-vm          # L4 清单与 DryRun
```

## 原则

- **默认不调用真实模型。** L3 通过 `test/tools/fakellm` 驱动真实 CLI；真实模型只保留少量手工冒烟。
- **一切状态隔离在 `t.TempDir()`。** 测试不得读写真实 `~/.claude`、`~/.codex` 或用户配置；测试结束应能断言原 home 未被修改。
- **产品缺失时的 skip 不等于通过。** 本地开发可以 skip；CI 矩阵层必须在声明要测的版本缺失时失败。现有的 `t.Skipf` 输出会注明原因。
- **结果语义诚实。** 只记录 `emitted_deny`、`emitted_redact`、`would_block`、`not_applied`、`unknown`；不得把“hook 已安装/已触发”写成“已阻断”。
- **fixture 随版本保留。** hook payload fixture 放在各 adapter 的 `testdata/hooks/`，新版本字段变化时新增版本区间目录，不覆盖旧 fixture。
- **L4 只在专用 VM 执行。** 不得在开发机安装系统服务；`test/vm` 的默认执行器是 `DryRun`，真实 SSH/WinRM 执行器后续实现。

## 新增一个产品接入时的检查项

1. 在 `test/matrix/matrix.yaml` 声明产品、版本集合、hook 门槛与 e2e 协议。
2. 在 `test/e2e/<product>/` 增加真实版本测试，复用 `test/e2e/harness` 的版本探测与隔离环境。
3. 确认 fake 模型协议：Anthropic Messages、OpenAI Responses 或 Chat Completions。
4. 为该产品声明契约漂移来源（官方 schema、类型定义或 changelog）。
