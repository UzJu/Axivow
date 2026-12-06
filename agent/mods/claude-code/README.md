# Claude Code Mods adapter 资源

此目录是 Axivow 的 Claude Code Mods 插件源，按官方插件布局组织：

```text
agent/mods/claude-code/
├── .claude-plugin/plugin.json   # 官方 manifest；metadata.marker + userConfig.classicFallback
├── hooks/hooks.json             # "modules": ["./register.js"]
├── hooks/register.js            # 官方 hooks module（唯一可加载实现），导出 register(on, options)
├── hooks/bridge.js              # 源码占位；安装器写入真实 loopback 配置
├── src/index.ts                 # TypeScript 类型化入口，re-export hooks/register.js
├── manifest.yaml                # Axivow 自己的打包/审计元数据，不由 Claude Code 读取
└── tsconfig.json
```

`axivow-agent` 安装器读取本目录嵌入的 `hooks/register.js` 与 `hooks/hooks.json`，
再生成 `hooks/bridge.js`，写入端点上的官方自动加载位置：

```text
~/.claude/skills/axivow-mods/
├── .claude-plugin/plugin.json
└── hooks/
    ├── hooks.json
    ├── register.js
    └── bridge.js
```

含 `.claude-plugin/plugin.json` 的 `~/.claude/skills/<name>/` 目录会被 Claude Code
作为 skills-dir 插件自动加载（origin 为 `@skills-dir`），不需要 `--plugin-dir`
或 marketplace。依据：
<https://code.claude.com/docs/en/plugins/loading#find-where-a-plugin-came-from>。

## 事件覆盖

- 默认注册 107 个官方 Mods 事件与 Mods API 方法事件：工具、Prompt、命令/配置、
  turn、session、subagent、UI、其他 mod、telemetry，以及 59 个 API 方法事件
  （`fs.*`、`store.*`、`env.*`、`state.*`、`clock.*`、`command.*`、`tool.*`、
  `agent.*`、`model.*`、`session.*`、`turn.abort`、`prompt.read`、`ui.*`、
  `mcp.call`/`mcp.connect`、`audio.*` 等）。
- `classic.<Event>` 共 33 个，仅在 `plugin.json` 的 `userConfig.classicFallback=true`
  时注册，避免与 Go Settings Hook 重复采集；默认 `false`。
- 3 个名称保留 planned、不注册空 handler：`ui.ask` 未在官方类型中声明为可订阅
  事件；`plugin.name`、`plugin.root` 是属性而非方法/事件。

## 实现约束

- 每个事件用字符串字面量单独 `on('event', ...)`；`turn.step` 与 `process.spawn`
  使用 `async function*` + `yield* next(e)` 保持流式语义；`engine.create` 只做
  `next(e)` 透传（该事件中 `$` 尚未构建，无法上报）。
- 插件只通过 `$.http.fetch` 向本机 loopback bridge 发送观察事件；不保存策略、
  设备令牌或 Backend 地址。bridge state 文件（0600）由 Agent 每次启动轮换
  capability，插件在 `session.start` 与 401 时重读。
- API 方法事件只上报脱敏元数据（路径、URL、方法、大小、header 名称），不采集
  body、header 值、env、prompt 原文；使用模块级 `selfCallDepth` +
  `next.origin.plugin` + bridge URL/state 路径跳过自身调用，避免递归；API 与
  高频事件按 1 秒节流并在下一次上报携带 `coalesced` 计数。
- 其他 mod 自己调用 Mods API 失败时（错误消息以该 mod 名称开头，例如
  `cc-plugin-telemetry: $.fs.read(...) failed: ENOENT`），只写入诊断、不写
  UI 日志，避免把他人的问题显示成 axivow 钩子失败。
- 桥接不可达（Agent 未运行、端口未监听、state 尚未写入）时静默降级，不影响
  Claude Code 使用：本插件自身 bridge 上报的 `http.fetch`/`fs.read` 失败不写
  UI 日志；网络类失败触发断路器，按 30 秒起步指数退避（上限 5 分钟）跳过
  上报，期间事件直接丢弃，Go Hook 侧仍在独立采集。静默期结束后的首个事件
  自动重新探测，收到任何响应即恢复，并在诊断中带回离线期间跳过的事件计数。
  bridge 返回的非网络错误（如 4xx/5xx）与 state 内容异常仍按 15 秒节流提示。
- UI 事件始终 `return next(e)` 委托，不伪造元素树。
- 当前 `verification: partially-verified`：turn/session/tool/prompt 基础事件已在
  虚拟机实机触发并到达后端；新增事件与 API 事件尚未实机验证，不得报告为已验证。
