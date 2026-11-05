# 前端交互与功能验收报告（补充）

- 日期：2026-11-02
- 范围：运行时告警、运行时防护、Agent 会话/执行图、终端资产、可观测性、Skill、MCP、AI BOM、敏感信息防护、响应记录、系统管理
- 环境：真实 Backend + PostgreSQL + Umi 控制台 `http://127.0.0.1:8000`
- 方式：Playwright 真实浏览器逐项点击；每个测试使用独立浏览器上下文，避免与其他并发会话共用页面

## 1. 全路由巡检

21 个已实现页面逐页加载，记录 Console 错误、页面异常和非 2xx 请求：

`/overview`、`/inventory/endpoints`、`/inventory/assets`、`/inventory/skills`、`/inventory/mcp`、`/inventory/models`、`/runtime/alerts`、`/runtime/sessions`、会话详情、终端会话、`/runtime/data-events`、`/runtime/observability`、`/runtime/actions`、`/detection/skills`、检测任务详情、`/detection/mcp`、`/protection/sensitive-data`、`/protection/runtime`、`/system/users`、`/system/settings`、`/system/audit`。

结果：全部正常加载，0 Console 错误、0 页面异常、0 非 2xx 请求。

## 2. 逐页交互结果

| 页面 | 已验证交互 | 结果 |
|---|---|---|
| MCP | 搜索 `antd`（4→1）、产品筛选、主机名筛选、刷新、详情“资产与使用/风险核对”双 Tab、风险表 8 个工具/4 条规则、使用明细搜索 `kye`（2 条）、Esc 关闭 | 通过 |
| MCP（未观测工具） | `ida-pro-mcp` 风险页显示“工具清单未观测”，工具清单 0 项 | 通过（修复列表误标后） |
| Skill 检测详情 | 检测报告/风险发现/结构/处置记录 4 个 Tab；风险搜索 `API`（2 条）、严重度筛选（1 条）、无结果空态；风险详情抽屉；NFKC 视图；判定链路折叠/展开；处置表单空提交校验；结构图刷新/全览；处置弹窗；重新检测抽屉 | 通过 |
| Skill 运行时调用 | 空态“未发现可确认的运行时调用，不代表未使用” | 通过 |
| 运行时告警 | 严重度筛选（6→5）、状态筛选无结果空态（0 条）、刷新、详情 5 个 Tab、检测规则、处置表单、全宽展开/收起、关联 Skill 刷新与空态、事件详情展开/收起、Esc 关闭 | 通过 |
| 运行时防护 | 搜索 `recursive_delete`（20→1）、类别筛选（5 条）、产品筛选（5 条）、模式切换与启用开关（仅草稿，未保存）、规则详情、最近告警跳转、DLP 空态 | 通过 |
| Agent 会话 | 终端搜索（3→1）、在线筛选（2 条）、风险/缺口筛选（2 条）、展开行查看 Agent 实例、查看会话、终端概况、执行图/瀑布/时间线/事件/策略/覆盖 6 个 Tab、聚合开关、点事件开关、缩放、Turn 聚焦 | 通过（修复聚焦视图告警后） |
| 终端资产 | 搜索 `kye`（3 条）、macOS 筛选（2 条）、状态筛选下拉、抽屉“风险/资产/发现覆盖/进程网络证据”4 个 Tab、风险分页 14 条/页翻页、资产类型筛选、Esc 关闭、注册安装抽屉 | 通过 |
| 可观测性 | 3 行终端、刷新、覆盖缺口 Tooltip（真实渲染）、终端链接自动打开终端抽屉 | 通过 |
| AI BOM 资产 | 10 行资产、搜索 `Hermes`（10→6）、查看资产抽屉（覆盖终端/组件/观测） | 通过 |
| AI BOM Skill | 20 行资产、搜索 `release-notes`（20→1）、详情抽屉（版本历史/查看内容/最近报告）、检测抽屉 | 通过 |
| AI BOM 模型 | 4 行模型、详情抽屉、模型搜索 | 通过 |
| 敏感信息防护 | 搜索 `api`、新增自定义类别弹窗（字段/REQ 校验说明/保存到草稿） | 通过 |
| 敏感数据事件 | 查询、分页（20 条/页） | 通过 |
| 响应记录 | 27 行记录、发起 Kill Switch 弹窗 | 通过（未实际发起） |
| 系统用户 | 新建用户弹窗、编辑 admin 抽屉、角色说明 | 通过（未实际创建/保存） |
| 系统配置 | 添加供应商弹窗、添加模型弹窗、测试连接/编辑按钮存在 | 通过（未实际保存） |
| 审计日志 | 30 行记录、详情抽屉 | 通过 |
| 安全概览 | 立即刷新、自动刷新提示、统计卡片 | 通过 |
| 登录/会话 | 登录、退出、会话失效 401 → 登录页并保留 redirect；favicon 新图标 | 通过（前一轮） |

## 3. 本轮发现并修复的问题

### 3.1 聚焦单个 Turn 时执行图父节点丢失

- 现象：在终端会话执行图选择 `Turn 2` 后，Console 出现 `Parent node ... not found`，节点可能被 React Flow 隐藏。
- 根因：聚焦视图只包含该 Turn 及其子节点，Turn 的父 Session 不在视图中，但 `buildGraph` 仍写入 `parentId`。
- 修复：仅当父节点在当前节点集合中时才写入 `parentId`；新增聚焦视图回归测试。
- 验证：重新选择 Turn 2 后不再出现 Parent node 警告，仅保留 React Flow attribution 提示。

### 3.2 MCP 列表把“工具清单未观测”误标为“清单已采集”

- 现象：`ida-pro-mcp` 列表显示“清单已采集”，风险详情却明确“工具清单未观测”。
- 根因：列表使用 `coverage_count` 判断，而不是风险接口返回的 `tool_inventory`。
- 修复：列表优先使用风险核对的 `tool_inventory`；未观测显示“清单未观测”，有缺口显示缺口数，风险接口不可用时显示“—”。
- 验证：`ida-pro-mcp` 行显示“清单未观测”。

### 3.3 终端状态筛选与资产类型存在英文原值

- 现象：状态筛选显示 `online/offline/revoked/uninstalling/upgrading`；资产类型显示 `mcp_tool`。
- 修复：状态使用 `statusLabels` 中文标签；`kindNames` 增加 `mcp_tool: 'MCP 工具'`。
- 验证：状态选项为“在线/离线/已撤销/卸载中/升级中”；资产类型为“MCP 工具”。

### 3.4 敏感信息自定义类别弹窗的 Form 警告

- 现象：打开“新增自定义类别”时 Console 报 `Form already set 'initialValues' with path 'validator'`。
- 根因：Form.Item 同时设置 `initialValue=""`，与 Form 级 `initialValues` 冲突。
- 修复：移除 Form.Item 上的重复 `initialValue`。
- 验证：重新打开弹窗 Console 0 error。

## 4. 未执行或受限制的验证

- **破坏性/权限变更操作未实际提交**：告警分诊保存、策略发布、创建检测任务、创建用户、保存模型配置、发起 Kill Switch 均只验证了弹窗/表单/校验，未真正写入。原因是这些操作会改变共享测试数据，且部分点击被当前会话的 auto 模式分类器阻止；没有绕过限制。
- **未运行生产构建**：当前 dev server 由另一个并发会话持有，运行 `npm run build` 会再次破坏 utoopack 缓存，因此本轮只运行 `tsc`、`vitest`、Biome；上一轮已验证生产构建通过。
- **并发会话改动未纳入**：另一个会话正在修改 `protection/runtime/index.tsx`、`protection/runtime/index.test.tsx`、`runtime-protection.test.ts`、Agent 规则目录和 Backend DLP 内置规则；这些文件不属于本轮，未提交。

## 5. 验证命令

- `npx tsc --noEmit`：通过。
- `npx vitest run`：19 个文件、208 个用例通过。
- `npx vitest run` 指定图/身份/执行证据测试：37 个用例通过。
- `npx biome check`（本轮修改的 6 个文件）：通过。
- 浏览器：真实页面逐项点击，所有已验证页面 Console 0 error、0 失败请求。

## 6. 结论

本轮把此前缺失的筛选、分页、抽屉、Tab、空态、弹窗、校验、键盘关闭和跨页跳转逐项跑过，并修复了 4 个真实问题。仍有部分写入型操作未实际提交，以及并发会话文件未纳入；这些限制已在上文明确列出。
