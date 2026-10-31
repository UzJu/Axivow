# Kilo Code 薄插件

本目录是 Axivow Endpoint Agent 的 Kilo Code 插件源与嵌入资源。契约见
[`docs/architecture/kilocode-adapter-hooks.md`](../../../docs/architecture/kilocode-adapter-hooks.md)。

## 文件

| 文件 | 说明 |
| --- | --- |
| `plugin.js` | 薄插件模板（纯 ESM、单文件、无 npm 依赖）。安装器渲染后写入 `~/.config/kilo/plugin/axivow.js`。 |
| `manifest.yaml` | 订阅清单；`subscriptions` 必须与 `runtime.RegisteredEventsFor("kilocode")` 逐字一致。 |
| `package.json` | 仅声明 `"type": "module"`，让 `node --check plugin.js` 按 ESM 解析；不安装任何依赖。 |
| `embed.go` | 通过 `go:embed` 暴露 `PluginJS` 与 `Manifest`，安装器只使用嵌入制品。 |
| `plugin_test.go` | 清单一致性、模板常量、总线白名单与导入来源检查。 |

## 插件行为

- 把 Kilo 进程内 hook 事件封装为 `axivow.kilocode.plugin/v1` 信封，POST 到本机
  loopback helper 的 `/v1/hook`，携带 `x-axivow-capability` 与
  `x-axivow-agent-product: kilocode`。
- `tool.execute.before` 是唯一同步阻断点：`deny` 抛错阻止单次工具，`redact`
  原地清空并重新赋值 `output.args`。
- `tool.execute.after` 只改写现有 `title`/`output`/`metadata` 字段；MCP 原始
  `{content,...}` 形状不盲写并计入 `after_shape_skipped`。
- `chat.message`、`command.execute.before`、`experimental.session.compacting`
  与 `event.*` 只观察，不修改任何对象。
- `tool.execute.before` 与 `tool.execute.after` 在同步 helper 调用失败时回退
  `axivow-agent hook --agent kilocode ...`；仍失败则 fail-open，并累加
  `fallback_failures`。after 拿到决策后仍执行形状守卫。
- Kilo 没有 hook 超时，插件为 helper 调用（`hook_timeout_ms`）与 CLI 回退
  （`fallback_timeout_ms`）都设置超时；CLI 子进程提前退出时 stdin/stdout 的
  EPIPE 被收敛为 `fallback_failures`，不会抛未捕获异常。
- 冻结/不可配置对象导致的改写失败按 fail-open 处理并计入 `redact_skipped`，
  不会变成 deny。

## 安全约束

- 不读取 provider、config、凭据或环境变量值；surface 只检查 `VSCODE_PID` /
  `VSCODE_IPC_HOOK_CLI` 是否存在。
- helper URL 必须能被 `new URL()` 解析为 `http:` 且 hostname 为 `127.0.0.1`
  或 `[::1]`；不依赖字符串前缀，避免 `http://127.0.0.1:80@evil.com/` 绕过。
- 不打印 prompt、args、output、env 或 header；诊断只有累计计数
  （`observe_dropped`、`fallback_failures`、`after_shape_skipped`、
  `redact_skipped`、`dropped_events`）。
- 不 import 任何 npm 包；不写日志内容；不直连 Backend。

## 验证

在测试虚拟机（Node 22+）上运行：

```bash
cd agent/mods/kilocode
node --check plugin.js
cd ../../..
go test ./agent/mods/kilocode ./agent/internal/adapter/kilocode ./agent/internal/runtime
go vet ./agent/mods/kilocode ./agent/internal/adapter/kilocode ./agent/internal/runtime
```

`node --check` 只验证模板语法；渲染后的文件由安装器测试覆盖。
