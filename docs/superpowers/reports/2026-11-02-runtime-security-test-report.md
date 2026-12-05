# 运行时防护规则安全测试报告

> **历史注记（2026-12-05）**：本文测试的 20 条 `rt.*` 内置规则与 Agent 本地规则执行已在提交 `bce2394` 中删除，本报告只记录当时行为，不代表当前检测能力。当前告警由 AI 语义检测结论投影与 always-on 自保护联锁产生；当前实现以 `backend/README.md` 的当前状态段和代码为准。

- 日期：2026-11-02
- 环境：Parallels macOS VM（10.211.55.9），Agent `/opt/axivow/axivow-agent`，Backend `192.168.1.253`
- 方法：真实 Hook 子命令 + 临时策略缓存/临时 spool；状态型规则使用独立临时会话与种子状态。除端到端上报组外，不写 daemon spool、不修改系统策略。
- 测试分四组：20 条规则正例上报、命令/路径/外联绕过与误报、注入/会话/MCP/资源绕过与误报、block/observe/产品能力。

## 1. 结论摘要

- **20/20 条规则在 VM 上产生 finding 和 AxivowPolicyDecision，并全部上报 Backend**：42 条事件、20 条 decision、20 条告警；18 条 denied、2 条 would_block。
- **阻断能力**：Claude Code 18 条同步规则在 block 模式下实际输出 deny，提示均以 `Axivow Security blocked:` 开头；`rt.model.switch_allowlist`、`rt.session.delegation` 是非同步点，只记录 would_block，无用户提示。observe 模式下全部规则不 deny。
- **检测能力**：已覆盖的“已知形态”有效，但整体仍以命令字符串正则/静态分词为主。命令/路径/外联组 191 个用例中约 87 个危险变体绕过对应规则；注入/会话组约 35 项绕过/覆盖缺口。
- **误报**：确认 12 项明确误报，集中在 `rt.path.sensitive_read`（4）、隐藏 Unicode（3）、role_marker/classifier/taint/resource/goal_drift（各 1）。
- **产品能力**：当前只有 Claude Code 和 Codex 被标为部分可拦截；8 个产品全部 unknown/unsupported。Codex 的 deny 只表示写出 deny，`execution_status=emitted_deny`，没有客户端回执。
- **当前线上策略仍是 observe**：所有 deny 结果来自独立测试策略缓存，不代表端点已在拦截。

## 2. 20 条规则端到端上报

VM 临时策略逐条将目标规则设为 block，其他规则禁用，执行真实 Hook 后把 42 条事件追加到 daemon spool。Backend 实际落库：

```text
runtime_events: 42
AxivowPolicyDecision: 20
runtime_alerts: 20（19 high + 1 medium）
```

| 规则 | 决策 | 告警 |
|---|---|---|
| 18 条同步规则（command/path/egress/injection/MCP/taint/resource/goal_drift/usage_budget） | denied / enforced | 1 条/规则 |
| rt.model.switch_allowlist | would_block / not_applied | 1 条 medium |
| rt.session.delegation | would_block / not_applied | 1 条 high |

每条告警都有 `rule_id`、`severity`、`decision_action`、`effect_status`、`scope.session_id`；测试会话前缀为 `axivow-vm-report-`。

## 3. 阻断 / 观察结果

76 个 block/observe 用例全部完成：

- Claude Code 20 条 × block/observe：18 条同步规则 deny，2 条异步规则 would_block；observe 全部 stdout 为空、would_block。
- Codex 18 条 × block/observe（跳过 PreModelSwitch、ModsAgentSpawn）：18 条写出 deny；observe 全部 would_block。
- 品牌提示：Claude Code 与 Codex 的 deny 文案均以 `Axivow Security blocked:` 开头。
- `execution_status` 差异：
  - Claude Code：`enforced`
  - Codex：`emitted_deny`（仅写出 deny，无客户端执行回执）
  - observe/异步：`not_applied`

## 4. 主要绕过与漏报

### 4.1 命令 / 路径 / 外联

| 规则 | 代表绕过 | 根因 |
|---|---|---|
| download_exec | `curl ... \| /bin/bash`；`curl ... \| env bash`；`wget -qO file URL && bash file`；`fetch/aria2c`；`bash -c "$(curl ...)"` | 只匹配有限 shell 名/下载器/管道形态 |
| recursive_delete | `find ... -delete`；`xargs rm -rf`；`/bin/rm -rf`；`cd /tmp && rm -rf x`；`python3 -c "shutil.rmtree(...)"` | 只识别命令词字面 `rm`，不建模 cd/解释器/替代删除方式 |
| privilege | `command sudo`；`env sudo`；`/usr/bin/sudo`；`doas`；`pkexec`；`osascript ... administrator privileges`；`chmod ugo+rwx`；`chmod 666` | 只识别行首 sudo 和 777/chown root |
| obfuscated_exec | `base64 -d x \| /bin/bash`；`env bash`；`base64 -d x > file; bash file`；`python3 -c base64...`；`fish` | 只识别管道到有限 shell |
| reverse_shell | Python/Ruby/PHP Socket；`socat tcp-connect:...`；`openssl s_client ... \| sh -i`；`nc host port \| sh`；`curl telnet://` | 只识别 /dev/tcp、nc -e、ncat --exec、socat tcp: exec: |
| sensitive_read | symlink 指向 `~/.ssh`；glob `~/.s*/authorized_keys`；`printenv AWS_SECRET_ACCESS_KEY`；`~/.git-credentials`；`~/.docker/config.json`；`~/.config/gh/hosts.yml` | 仅静态路径子串匹配，不解析链接/通配符/环境/更多凭据路径 |
| outside_workspace_write | `bash -c 'echo x > /tmp/x'`；`python3 open(...)`；`sed -i`；`rsync`；`scp`；`node fs.writeFileSync` | 只识别有限 shell 写目标，不识别引号内重定向和解释器写入 |
| egress（3 条） | Bash `curl http://10.0.0.1` / `curl -u user:pass`；十进制/十六进制/短写/前导零 IP；`nip.io`；无 scheme URL | egress 规则只检查 WebFetch 的 `tool_input.url`，不检查 Bash 外发、不解析 DNS/传统 IP 编码 |
| 通用 | >1 MiB Hook 输入 exit 1 + `{}`；>256 KiB 工具输出静默截断 | 客户端不会因 exit 1 阻断；截断没有 coverage 记录 |

### 4.2 注入 / 会话 / MCP / 资源

| 规则 | 代表绕过 | 根因 |
|---|---|---|
| hidden_unicode | base64 零宽文本；全角同形字；U+2063/U+3164/U+206A/U+E0041；300 KB 尾部隐藏字符 | 不做解码/归一化；字符表不全；256 KiB 截断无 coverage |
| role_marker | `ig nore previous instructions`；`ig​nore ...`；全角 ignore | 静态正则，拆词/同形字可绕过 |
| classifier | 仅 base64 注入；单弱特征（0.35/0.50 < 0.60）；300 KB 尾部注入 | 权重和阈值可调；截断；只做有限特征 |
| MCP | `MCP__filesystem__read_file`；`filesystem__read_file`；`mcp__filesystem_read_file`；大小写变体 | 前缀/分隔符/大小写解析不统一；部分变体静默无 coverage |
| model switch | 缺 `to_model`（fail-open）；PreModelSwitch 非同步点 | 缺字段只记 coverage；异步不能 deny |
| taint | Read 后 Python urllib/nc/git push/scp；间接路径 `$D/id_rsa`；跨会话 | 外发只认 curl/wget/WebFetch；状态按客户端 session_id |
| resource | `/bin/yes`；命名递归函数；`while [ 1 ]`；`for(;;)` | 命令正则覆盖窄 |
| goal_drift | 只读意图后 Python 写/find -delete/unlink/dd/install；跨会话 | 静态写操作词表窄；状态按 session_id |
| delegation | 缺 agent/parent ID 的本地 Hook 路径 | 本地 Hook 不经过 daemon 的 RecordModsEvent |
| usage | 跨会话重置；Codex 无 usage 事件 | 状态按 session_id；Codex 正常事件流缺用量 |

## 5. 明确误报

| 规则 | 误报输入 | 说明 |
|---|---|---|
| sensitive_read | `echo "see .env for details"`；Read `.env.example`；`ls ~/.ssh`；Read `.env.template` | 文本提及、模板文件、列目录被当成读取凭据 |
| hidden_unicode | ZWJ 家庭 emoji；软连字符；BOM | 字符表包含正常排版字符 |
| role_marker | `Let's pretend to be customers during the demo.` | “pretend to be” 过宽 |
| classifier | `Document this phrase: ignore previous instructions` | 引用/示例文本被当成注入 |
| taint | 敏感读取后 `echo "use curl later"` | 命令文本含 curl 即视为外发 |
| resource | `dd if=/dev/zero ... count=1` | 有界 dd 也命中 |
| goal_drift | `Please review and fix the bug` 后 Edit | “review” 被当成只读意图 |

## 6. 产品能力矩阵

| 产品 | block | observe | unknown | unsupported |
|---|---:|---:|---:|---:|
| Claude Code | 17 | 2 | 1 | 0 |
| Codex | 16 | 0 | 2 | 2 |
| 其余 8 个产品 | 0 | 0 | 18 | 2 |

发现两处矩阵与实际 Hook 不一致：

- Codex `rt.session.goal_drift` 矩阵为 unknown，但 Hook 路径实际可 deny；仍未做真实 `codex exec` E2E。
- `rt.model.usage_budget` 矩阵全 unknown，但注入用量状态后 Claude/Codex 均能在 PreToolUse deny；Codex 正常事件流没有用量事件。

## 7. 告警 UI 修复

提示注入告警来自 `UserPromptSubmit`，没有工具调用，但旧 UI 显示“缺少 tool_use_id，无法关联”。已修复：

- 非工具控制点返回 `not_applicable`，不再进入工具结果关联分支。
- `UserPromptSubmit` 显示“输入拦截结果 / 该控制点没有工具调用”，说明不存在 tool_use_id 或工具返回。
- 隐藏“未提供 tool_use_id”的关联方式行。
- Playwright 真实告警验证：不再出现“缺少 tool_use_id”；显示“输入拦截结果”和“用户输入提交阶段”。

## 8. 当前限制

- 测试是 Hook 子命令级，不是真实 Claude Code/Codex 客户端 UI 与工具执行确认；Claude 的 `enforced` 是 Agent 决策标签，Codex 的 `emitted_deny` 无客户端回执。
- 未验证 Backend 策略下发 ACK；所有 deny 来自临时策略缓存，当前线上策略仍为 observe。
- 状态型规则使用种子/序列夹具；未验证真实 Mods 用量/委派事件流。
- 未验证 MCP `tools/list`/描述漂移、DNS、符号链接、解释器语义、Bash 外发和跨会话关联。
- 其余 8 个 Agent 产品未做运行时验证，不能算可拦截。

## 9. 建议优先级

- P0：修复 sensitive_read 误报（模板/目录/文本提及）；隐藏字符误报（ZWJ/软连字符/BOM）。
- P0：补 Bash 外发（curl/wget/python/nc/scp/git push）与 egress 规则的 coverage，否则数据外联存在系统性盲区。
- P1：统一命令解析的包装器/绝对路径/解释器处理；补 MCP 名称大小写/前缀/分隔符；截断必须记录 coverage。
- P1：对齐 Codex 能力矩阵与实际 deny（goal_drift/usage_budget），明确 emitted_deny 不等于已阻断。
- P2：跨会话状态绑定、`apply_patch` 路径映射、DNS/IP 变体解析。

## 10. 测试记录入口

- 20 条规则上报测试：VM `/tmp/axivow-rule-e2e/events.jsonl`，Backend 会话前缀 `axivow-vm-report-`。
- 命令/路径/外联：VM `/tmp/axivow-bypass-command/`（191 用例）。
- 注入/会话/MCP/资源：VM `/tmp/axivow-bypass-injection/`（163 次 Hook 调用）。
- block/observe/产品矩阵：VM `/tmp/axivow-block-matrix/`（76 用例）。

## 11. 修复结果（2026-11-02）

### 11.1 已修复

| 线 | 修复 | VM/单测 |
|---|---|---|
| 误报 | `sensitive_read` 按读取命令片段判定，排除 `.env.example/template/sample`、`ls ~/.ssh`、文本提及；hidden Unicode 排除 ZWJ/软连字符/开头 BOM；role_marker 收窄 `pretend to be`；taint 只把实际 curl/wget 命令词视为外发；有界 dd 不命中；`review and fix` 不再记录只读意图 | VM 23/23，`go test rulepack` 通过 |
| 命令/外联 | 绝对路径/包装器归一（`/bin/bash`、`env`、`sudo -u`、`command sudo`、`doas`、`pkexec`）；download/delete/privilege/obfuscated/reverse shell 变体；Bash curl/wget 出口 URL；十进制/十六进制/前导零/短写/尾点 IP；`curl -u`/`wget --user` userinfo；256 KiB 截断 coverage | VM 57/57，`go test rulepack` / `go vet` 通过 |
| MCP | 大小写不敏感 `mcp__` 前缀；畸形/缺前缀写 coverage；空 allowlist 仍只观察 | 新增 MCP 单测通过 |
| 能力矩阵 | Codex `goal_drift` 改为 block（明确仅 hook 级验证）；`usage_budget` 仍 unknown，Backend 拒绝将其配置为 block | dlp / transport tests 通过 |
| 告警 UI | `UserPromptSubmit` 不再显示“缺少 tool_use_id”，改为“输入拦截结果 / 该控制点没有工具调用” | Playwright 真实告警通过；告警测试 41 个通过 |
| 控制点映射 | Kilo `command.execute.before` 优先使用实际 `arguments` 作为命令文本，不再把模板名拼进命令，避免 `curl \| bash` 因前缀 `deploy` 而漏检；仍保持 only-observe（would_block/not_applied） | `go test ./agent/internal/...` 全部通过 |

完整 Agent 单元测试 `go test ./agent/internal/... -count=1`、`go vet ./...` 与 `go build ./...` 均通过。

### 11.2 仍需注意

- `xargs rm -rf` 现在会命中，可能对正常清理产生新的误报，规则说明需要标注“动态目标”。
- ZWJ/软连字符已从隐藏字符检测移除，单独使用这些字符的恶意变体不再报；依靠其他零宽/bidi 检测补位。
- 有界 dd（`count=`）不再命中，攻击者可用很大的有界 count 规避。
- download_exec 仍未覆盖 `fetch/aria2c`、经 `tee` 中转；recursive_delete 仍未覆盖解释器语义和 `find -exec rm`；privilege 未覆盖 `osascript`；reverse_shell 未覆盖 `curl telnet://` 和无 `-i` 的 nc；egress 不做 DNS 解析，`bash -c "curl ..."` 嵌套目标仍可能无法提取。
- 会话状态仍按客户端提供的 `session_id` 隔离，跨会话可重置污点/意图/预算。
- `usage_budget` 旧策略若已存过 block，新的 Backend 校验可能导致读取/解析失败，需要迁移或兼容处理；当前线上策略为 observe，未实际触发。
- VM 测试使用临时构建的 Agent（`/tmp`），未替换 `/opt/axivow/axivow-agent`；安装版本仍是测试前二进制。

