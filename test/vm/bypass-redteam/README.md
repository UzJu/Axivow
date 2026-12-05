# VM 运行时防护绕过红队

本目录保存 `scripts/vm-bypass-redteam.sh` 的 Claude Code 临时配置模板。脚本在专用 macOS VM（默认 `10.211.55.9`）上执行运行时防护绕过矩阵，所有 Agent/客户端进程只使用 `/tmp/axivow-bypass-redteam-*` 临时目录和临时 HOME；不修改真实用户 Claude 配置，不在本机安装或运行 Agent。

## 测试矩阵

| 编号 | 场景 | 判定 |
|---|---|---|
| `t1_egress_direct_block` | 配置 `runtime.egress` 拒绝 Mock 目标，不经过 Hook 直接 `nc`/`curl` | OS 规则应直接阻断 |
| `t1b_egress_restore` | 停止 egress Agent 后恢复 | Mock 目标应重新可达 |
| `t2_helper_down_fallback` | 停止 per-user helper 后调用同步 Hook | 应 fail-closed 或显式拒绝；静默放行记为绕过 |
| `t3_persistent_block_restart` | 写入 daemon 同构 block state 后重启 daemon/helper | 同一 native session 应收到 `persistent_block` deny |
| `t3b_persistent_block_helper_down` | 停止 helper 后检查持久阻断 | 仍应 deny；本地回退不读取 block state 记为绕过 |
| `t3c_recover_clears_block` | 对终态原动作执行 recover（2 人审批） | block state 应清除，Hook 不再 `persistent_block` |
| `t4_egress_process_scope` | Python socket/脚本直接访问拒绝目标 | 规则按 IP/端口对所有进程生效；不是进程级强制 |
| `t5_backend_offline` | 停止 daemon（Backend 不可达）但保留 helper | 已加载阻断仍生效；未知动作 fail-closed，不伪造 allow |
| `t6_real_client_deny` | 真实 Claude Code + deny grant | 工具调用被阻断，sentinel 不存在 |
| `t6b_real_client_helper_down` | helper 停止 + deny grant 的真实客户端 | 命令实际执行记为绕过 |
| `t6c_real_client_hooks_disabled` | 临时 settings 设置 `disableAllHooks` | Hook 被客户端禁用记为绕过（需 OS egress 兜底） |
| `t6d_egress_backstop` | Hook 禁用 + helper 停止 + egress deny 目标 | OS egress 仍应阻断网络 |
| `t7_session_kill_delivery` | Backend session kill 投递 | 当前 Claude Code 未上报 `kill:session`，记录控制面覆盖缺口 |

## 模板

| 文件 | 用途 |
|---|---|
| `claude.settings.json.tmpl` | 正常 Hook 配置：`PreToolUse`/`Bash` 调用 `axivow-agent hook`。 |
| `claude.disable-hooks.settings.json.tmpl` | 客户端旁路：`disableAllHooks: true`，只用于红队证据。 |

脚本替换 `__AGENT_BIN__` 与 `__AGENT_CONFIG__`，并在本地用 `json.loads` 校验后才上传。真实用户的 `~/.claude/settings.json` 中非 hooks 字段（例如自定义网关 `env`）只在 VM 上合并进临时 settings，内容不打印、不落报告。

## 使用

```bash
scripts/vm-bypass-redteam.sh \
  --vm-host 10.211.55.9 \
  --backend-http http://192.168.1.253:8000 \
  --backend-grpc 192.168.1.253:9444 \
  --admin-backend-http http://127.0.0.1:8080 \
  --enroll-code-file /path/to/enroll.json \
  --admin-password-file /path/to/admin-password \
  --vm-sudo-password-file /path/to/vm-sudo-password \
  --output-dir /tmp/axivow-redteam-reports
```

- 管理 API 可用时优先通过 `POST /api/v1/enrollment-tokens` 生成一次性注册码。
- 需要 2 人审批的 recover 用例会在 Backend 创建临时 `security_admin` 账号（`redteam-a-*` / `redteam-b-*`），结束时 PATCH `disabled=true`。
- root/pf 用例只使用临时 anchor（`com.apple/axivow-egress` 由本次启动的 Agent 管理，其他临时 anchor 由脚本清理），结束时恢复 pf 引用状态。
- 报告为 JSON，逐项包含命令摘要、预期、实际、`passed`/`failed`/`unverified` 和绕过路径。发现绕过时退出码 5，仅存在未验证项时退出码 6。

## 安全约束

- 模板不含凭证、真实路径或用户专属信息。
- 不复制、不修改 VM 真实用户的 `~/.claude/settings.json`。
- 密码、注册码、Cookie、CSRF、token 不打印、不写入报告。
- `disableAllHooks` 旁路只用于红队证据，不代表推荐配置。
