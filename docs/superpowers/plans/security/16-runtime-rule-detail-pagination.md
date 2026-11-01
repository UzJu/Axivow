# 运行时规则详情与分页：开发契约

- 版本：2026-11-01
- 目标：规则列表支持分页；每条规则能展开看到真实检测逻辑、信号、限制和适用产品，不再只有规则名与开关。
- 非目标：在线试跑规则、模型准确率承诺、改变规则执行逻辑。

## 1. Backend 检测元数据

`BuiltinRule` 增加（只用于展示，不参与执行）：

```go
Detection struct {
    Method      string   `json:"method"`      // deterministic | heuristic
    Signals     []string `json:"signals"`     // 短句，说明实际检测什么
    Limitations []string `json:"limitations"` // 已知盲区/误报
}
```

20 条规则必须填，内容与 Agent 实现一致。示例：

- `rt.injection.hidden_unicode`：method=deterministic；signals=[零宽字符、bidi 控制、方向覆盖/隔离]；limitations=[U+FEFF/软连字符可能误报；只检查文本字段]。
- `rt.injection.role_marker`：deterministic；signals=[ignore previous instructions、system/developer 标签、角色冒充、越狱模式]；limitations=[语义变体/编码绕过；PostToolUse 只能观察]。
- `rt.injection.classifier`：heuristic；signals=[指令覆盖 0.60、凭据外泄 0.50、角色冒充 0.50、命令式指令 0.40、编码片段 0.35；阈值默认 0.6]；limitations=[不是神经网络；编码/长哈希可能触发 encoded 特征；仅 UserPromptSubmit 可同步 block]。
- 命令/路径/出口：deterministic；列出具体模式与边界（shell tokenizer 近似、工作区仅 cwd、URL 仅 WebFetch 等）。
- MCP：deterministic + 被动 tool.describe 哈希；limitations=[无 tools/list、不能判定工具消失]。
- 会话/模型：heuristic；列出意图/委派/usage 依据与缺失 coverage。

`product_support` 与 `params` 保持现有；`detection` 随 GET/PUT 响应返回，不写入策略 YAML。OpenAPI 同步。

## 2. Frontend

- 三个规则表（内置/DLP/计划）启用分页：默认 10 条/页，可切 10/20/50，显示总数；筛选后分页同步；空态保留。
- 每条规则提供“详情”入口（行点击或按钮），抽屉/Modal 展示：
  - 规则 ID、类别、严重度、控制点、默认/当前模式、参数。
  - **检测逻辑**：method 标签 + signals 列表；限制列表；产品能力矩阵。
  - 提示注入规则必须显示具体信号/阈值/限制，不能只写“检测注入”。
- 抽屉只读；参数仍在现有配置 Modal；无权限/旧 Backend 缺失 detection 时显示“未上报检测逻辑”，不猜测。
- 可访问性：分页键盘可达、每页条数有 aria-label、详情抽屉标题关联。

## 3. 文件所有权

| 线 | 允许修改 |
|---|---|
| A Backend | `backend/internal/dlp/**`、`backend/internal/transport/http/sensitive_protection.go`、`api/openapi/axivow.yaml` 及测试 |
| B Frontend | `frontend/src/pages/protection/runtime/**`、`frontend/src/services/axivow/runtime-protection.ts` 及测试 |

禁止 worktree/切分支/提交；保留现有改动。

## 4. 验收

- A：20 条 detection 非空且与 Agent 实现一致；OpenAPI；GET/PUT；`go test ./backend/internal/dlp/... ./backend/internal/transport/http/...`。
- B：分页默认/切换/筛选；详情展示信号/限制/产品；旧 Backend 缺失提示；`npm run tsc`、相关 vitest、`npm run build`。
