# 运行时规则命名与提示词注入可发现性调整

- 日期：2026-11-02
- 目标：让规则名称表达风险，而不是检测机制；让“提示词注入”在首屏可见、可搜索。

## 1. 问题

- 提示词注入实际拆成 3 条规则：隐藏 Unicode 字符、角色冒充与指令覆盖、提示注入分类器。
- 列表默认 10 条/页，这 3 条在第二页；首屏只看到危险命令/路径/外联。
- 三条标题不含统一的“提示词注入”关键字；搜索“提示词注入”无法全部命中。
- 类目使用“命令/路径/出口/注入”，是技术分类，不是风险域。
- 列表只显示标题和规则 ID，现有中文 description 未展示。

## 2. 命名规则

统一为 `风险域 · 子类型`：

| 规则 ID | 原名称 | 新名称 |
|---|---|---|
| rt.command.download_exec | 下载后执行 | 远程代码执行 · 下载执行 |
| rt.command.recursive_delete | 危险递归删除 | 危险删除 · 工作区外 |
| rt.command.privilege | 权限提升 | 权限提升 · sudo/chmod |
| rt.command.obfuscated_exec | 混淆执行 | 混淆执行 · 编码载荷 |
| rt.command.reverse_shell | 反向 Shell | 反向 Shell |
| rt.path.sensitive_read | 敏感文件读取 | 凭据读取 · SSH/AWS |
| rt.path.outside_workspace_write | 工作区外写入 | 越界写入 · 工作区外 |
| rt.egress.ip_literal | IP 字面量外联 | 数据外联 · IP 直连 |
| rt.egress.private_network | 私网与元数据地址外联 | 数据外联 · 内网/元数据 |
| rt.egress.userinfo | URL 内嵌凭据 | 凭据泄露 · URL |
| rt.injection.hidden_unicode | 隐藏 Unicode 字符 | 提示词注入 · 隐藏字符 |
| rt.injection.role_marker | 角色冒充与指令覆盖 | 提示词注入 · 指令覆盖 |
| rt.mcp.tool_policy | MCP 工具策略 | MCP 越权 · 未授权工具 |
| rt.model.switch_allowlist | 模型切换 allowlist | 模型越权 · 未授权切换 |
| rt.session.taint | 会话污点追踪 | 数据外传 · 凭据后外发 |
| rt.injection.classifier | 提示注入分类器 | 提示词注入 · 可疑语义 |
| rt.resource.abuse | 资源滥用 | 资源耗尽 · 命令/事件洪泛 |
| rt.session.goal_drift | 会话目标漂移（启发式） | 任务偏离 · 目标漂移 |
| rt.session.delegation | 子 Agent 委派链 | 子 Agent 越权 · 委派链 |
| rt.model.usage_budget | 模型用量预算 | 用量超限 · Token/费用 |

技术实现词（分类器、启发式、allowlist、追踪、策略）不再进入名称；规则 ID 和检测方式保留在详情。

## 3. 页面调整

- 风险域快捷筛选：危险命令 5、凭据与文件 2、数据外联 3、提示词注入 3、MCP 越权 1、模型与用量 2、会话行为 3。
- 类别列改为“风险域”，类别名同步为用户可理解的风险域。
- 列表规则列改为“风险名称”，在名称下直接展示现有 description，再折叠显示规则 ID。
- 搜索别名：`提示词注入 / 提示注入 / Prompt Injection / jailbreak / 指令覆盖 / 角色冒充` 都能命中 injection 规则。
- 提示词注入 chip 点击后只显示 3 条注入规则，不再需要翻页。

## 4. 验证

- 后端 restart 后 `/protection/runtime` 首屏显示“提示词注入 3”。
- 点击后显示：
  - 提示词注入 · 隐藏字符
  - 提示词注入 · 指令覆盖
  - 提示词注入 · 可疑语义
- 搜索“提示词注入”显示 `3 / 20`。
- 浏览器 Console 0 error。
- `go test ./backend/internal/dlp ./agent/internal/runtime/rulepack`：通过。
- 前端 `npm run tsc`、规则页 69 个用例、`npm run build`：通过。
