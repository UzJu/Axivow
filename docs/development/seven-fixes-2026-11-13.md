# 七项修复实施记录（2026-11-13）

基线 `bfdd6e9`，修复分支 `fix/seven-issues-review`。本文只记录实际做了什么、用什么证据、哪些没验证，不重复手册内容。

> 历史注记（2026-12-05）：本文描述的 S2/S4/S5 工具与数据授权（ToolGrant）、审批路径及 `backend/internal/toolgrant` 包已于 2026-12-05 从产品移除；`backend/internal/authorization` 仍保留用于 Kill Switch 等运行时动作授权，但不再包含 ToolGrant/审批判定。这些条目仅作当时修复记录，不代表当前实现。

## 1. 行为变化

| 项 | 变化 |
| --- | --- |
| S1 | 共享组件导出真实 `PageHeading`（icon/title/subtitle/meta/actions），`SecurityPage` 在原有页面容器内复用它；三处消费者（assets、endpoints、gateway/shared）导入恢复。 |
| S2 | allow grant 要求请求中每个值都被**同一条** grant 覆盖，所有受限维度同时成立；空维度不限制，受限维度遇空请求不匹配，空白值不算已提供，多 grant 不拼接。新增请求侧数量/长度校验（超限 `ErrInvalidInput`）。 |
| S3 | Helper 按本机 OS 解析全部产品声明路径并上报 `path_style`/`path_resolution`；路径逐字节保留（不去空白、`~` 视为不可解析、通配/设备名/盘符相对/NUL 直接拒绝）；`..` 由文件系统物理解析，不再先 `Clean`。Backend 只对 `resolved` 且形式合法的绝对路径做目录边界匹配；旧 Agent 或风格冲突返回 `path_identity_unverified`。授权范围创建时拒绝相对/穿越/通配/设备路径与风格混用。 |
| S4 | `constraints.ttl_seconds` 落成绝对 `expires_at = min(显式, created_at+TTL)`；创建与到期共用一次 UTC 时钟；审批路径同规则且仍受 15 分钟上限；重复创建不续期；非法旧 TTL 以 `grant_ttl_invalid` 拒绝使用。前端把 TTL 标注为授权有效期，并以列表/创建结果显示最终到期。 |
| S5 | 无 grant 的 MCP 调用一律 `require_approval`（Backend 删除 basename 白名单）；Helper 的只读白名单只覆盖原生工具，授权不可用/超时/非法 effect 时 MCP 返回 deny；缺 Server 身份保持 `mcp:unknown/<tool>`；动作分类不变。 |
| S6 | 新增 `eventsemantics` 共享来源规则；新增 `FactContext`（`runtime-fact-2` / `runtime-facts-2` / `runtime-detection-002`）；只有产品确认的用户输入能生成目标/约束，模型更新也必须引用用户事实；记忆写端与读端同规则，读端回查源事件并以 `memory_origin_unverified` 剔除不可靠键。 |
| S7 | DSH `user/message`、`tool/call`、`tool/result`、`assistant/message` 进入目录与事实；`tool/result` 读 `tool_result` 并在无正文时声明缺口；judgment jobs 增加可空 `action_key`，`tools/pre-execute` 立即入队、`tool/call` 延迟 2 秒，后到者只提前调度同一任务；身份不足不合并并记录缺口。 |

## 2. 迁移影响

- `00087_tool_grant_ttl.sql`：合法旧 TTL 按 `created_at + TTL` 回填，只收紧更晚的到期，不延长更早的到期，不从迁移时刻重新计时；非法旧值保持原样由授权层拒绝（复核）。
- `00088_judgment_action_key.sql`：新增 `action_key` 与部分唯一索引；Down 只移除列/索引，不删除任务或原始事件。

两者都在本地独立数据库上实际执行过（见第 3 节），DryDown 语义如上。

## 3. 实际检查

| 检查 | 结果 |
| --- | --- |
| `go test ./backend/internal/toolgrant ./backend/internal/authorization ./backend/internal/runtime/... ./backend/internal/storage/postgres ./backend/internal/transport/... ./agent/internal/helper ./test/runtimeeval/...` | 除 `agent/internal/helper` 的 `TestPersistentBlockUnreadableStateFailsClosed`（Windows chmod 前提，基线已知）外全部通过 |
| `go vet`（受影响包） | 通过 |
| 迁移 00087 | 在本地 PostgreSQL 独立库执行：回填、收紧、保留更早到期、非法值不动、永久记录不动、重复执行幂等 |
| 迁移 00088 + 阶段键 | 在本地 PostgreSQL 独立库执行：乱序前置复用同一任务并提前调度、锚点保留、结果阶段独立、重投递不新增、身份缺失不写阶段键 |
| 前端 `npm exec -- max setup` / `npm run tsc` / `npm run build` | 通过（修复前 setup 与 tsc 因三处 missing export 失败） |
| 前端浏览器用例（Vitest + Chromium） | `SecurityPage`（6）、`gateway/shared` PageHeader（3）、`tool-grants` TTL 展示（3）全部通过 |
| 浏览器烟测（Playwright MCP，构建产物静态服务） | 控制台加载并跳转登录页；控制台唯一错误是缺少后端时的 `/api/v1/auth/me` 404 |
| 对抗性评审（独立 Codex） | 三轮：首轮 6 项发现（2 高 4 中）已修复；复评新增 3 项（1 高 2 中低）已修复；末轮定点复核三项全部关闭，未发现新增可复现问题 |

## 4. 未验证边界

- 符号链接用例：本机 Windows 无 `SeCreateSymbolicLink` 权限，目录联接又不被 `EvalSymlinks` 解析，相关测试显式 SKIP；POSIX 链接语义未在本机实测（含“链接目录后 `..` 由文件系统解析”的修复）。
- PostgreSQL 集成测试：本机 `axivow_test` 库不可用，仓库内 DB 测试按设计 SKIP；迁移语义改用独立库的一次性程序实测（见上）。`action_key` 的部分唯一索引在真实数据库上的迁移与幂等已验证，但并发领取未压测。
- 真实客户端矩阵（普通用户任务、审批重试、授权失联、helper→CLI 回退）未在本轮执行；S5/S7 的阻断效果是领域与单元测试结论，不是实机阻断验证。
- 语义检测的模型回放未重跑；本次只改事实/上下文契约，未重新评估 recall/FPR。
- TOCTOU：授权后到实际执行之间的链接替换仍由工具执行边界或沙箱约束，本次未消除。
- 前端全量套件存在与本次改动无关的既有失败（`gateway/apps` 测试 mock 缺 `Link`、`runtime/session-detail/memory` 文案断言、skills 详情 404 文案），这些文件本轮未改动。

## 5. 回退

- 前端改动可单独回退（`SecurityPage` 导出与页面文案）。
- 安全修复不得通过恢复 any-match、名称白名单或原始路径前缀放行来回退；出现兼容问题时停用受影响 grant 或回到审批。
- TTL 迁移回退不自动延长已到期授权；需要续期必须重新批准。
- 事实/记忆保留旧格式读取，禁止退回“未知来源当用户”；必要时关闭对应 AI 分析并声明缺口。
