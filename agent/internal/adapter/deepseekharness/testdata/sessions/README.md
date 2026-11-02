# DeepSeek Harness 会话夹具

来源：**synthetic**（人工合成），不是 vm_capture。

- 只含合成文本与无害路径（`/workspace`、`/home/user/.dsh`）。
- 用于验证 bridge v1 可读、v2 身份/run/生命周期、工具配对与未知字段保留。
- 不能证明真实 Harness 的事件顺序、回调签名或插件加载结果；实机验证前不得把夹具通过当成部署结论。
- 真实捕获若加入本目录，必须先脱敏并在文件内标注 `vm_capture`。

文件与语义：

| 文件 | 事件 | 覆盖点 |
| --- | --- | --- |
| `created.json` | `session/created` | v2 点事件，pending run，`start_observed=false` |
| `agent_created.json` | `agent/created` | 采用 pending run，`source=startup` |
| `resumed.json` | `agent/created` | 恢复产生新 run（`run-fixture-2`） |
| `idle.json` | `agent/status` | idle 不更换 run |
| `user_message.json` / `assistant_message.json` | 消息 | 输入/回复投影与时间线锚点 |
| `tool_call.json` / `tool_result_error.json` | 工具 | `message.toolCallId` 作为原生工具 ID，`isError`→`error` |
| `agent_disposed.json` | `agent/disposed` | 当前 run 结束 |
| `session_disposed.json` | `session/disposed` | 同一挂载上下文的兜底结束 |
| `v1_legacy.json` | `session/created` | v1 仍可读，标 legacy，不补造 run |
