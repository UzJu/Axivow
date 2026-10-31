# Endpoint Agent 手动验收指南

本指南用于**人工**验证 Agent 的原生生命周期。自动化测试只覆盖纯逻辑与协议；
以下步骤涉及在本机安装/卸载、修改 `~/.claude/settings.json`、申请系统权限和
三平台探针行为，必须由人在目标机器上执行并记录结果。

> 不要在生产用户的真实账号上执行卸载与撤销测试；建议使用测试机或测试用户。

## 0. 前置条件

- 已部署 Control Plane（见 `deployments/docker/README.md`），并取得：
  - 管理 API 地址（经 NGINX，例如 `https://axivow.example.com`）
  - Agent 专用 HTTPS 地址（例如 `https://api-host:8082`）
  - Agent gRPC 地址（例如 `api-host:9443`）
  - Agent CA 证书文件 `agent-ca-cert.pem`（随安装包分发）
- 管理员在控制台「端点」页生成一次性注册码（15 分钟有效、单次使用）。

## 1. 安装

macOS（示例，实际以发布流水线的签名 `.pkg` 为准）：

```bash
sudo installer -pkg axivow-agent-<version>.pkg -target /
```

Linux（示例，systemd）：

```bash
sudo tar -xzf axivow-agent-<version>-linux-amd64.tar.gz -C /opt/axivow
sudo systemctl enable --now axivow-agent
```

Windows：运行签名的 MSI，按向导输入注册码（静默部署由 MDM 经 stdin/文件注入）。

**预期**：安装后机器级服务运行；`axivow-agent version` 输出版本。

## 2. 注册

```bash
# 注册码从 stdin 输入，绝不放入命令行参数/URL/环境变量
read -r -s CODE
printf '%s' "$CODE" | sudo /opt/axivow/axivow-agent enroll \
  --config /etc/axivow/agent.yaml \
  --ca-file /etc/axivow/agent-ca-cert.pem
```

**预期**：输出 `注册成功：endpoint_id=... installation_id=...`；身份目录
（macOS `/Library/Application Support/Axivow/identity`，Linux `/var/lib/axivow/identity`，
Windows `C:\ProgramData\Axivow\identity`）出现 `client.pem`、`private.pem`、`ca.pem`、
`installation.id`，权限 0600。控制台「端点」页出现该设备。

## 3. 用户级 Claude Code 集成（每个登录用户）

```bash
# 以该登录用户身份执行（不要 sudo）
axivow-agent install --config ~/.axivow/agent.yaml
```

**预期**：`~/.claude/settings.json` 中新增带 Axivow 标记的 Hook；
其他设置与 Hook 保持不变；同目录出现 `.axivow.*.bak` 备份。
`axivow-agent uninstall --config ...` 只移除 Axivow 的 Hook。

## 4. 在线状态与心跳

启动 Agent 服务后，在控制台「端点」页观察：

| 字段 | 预期 |
| --- | --- |
| 状态 | `online` |
| 最后心跳 | 每 30 秒更新 |
| Agent 版本 | 当前安装版本 |
| 资产 | 扫描到本机 Claude Code 的 Skill/MCP/Plugin/Prompt/Hook |
| Skill 内容 | 上传后显示内容哈希与扫描状态 |

## 5. 策略 Observe / Block

1. 控制台创建策略 → 编辑 YAML → 发布 `observe`。
2. Agent 重连后日志出现「已应用平台策略 version=...」。
3. 触发命中规则的事件（例如在 Prompt 中输入测试密钥形态字符串）。
4. **Observe 预期**：Claude Code 行为不变；控制台 Session Trace 出现
   `would_block`/`would_redact` 决定。
5. 发布 `block` 后重复：仅 `UserPromptSubmit` / `PreToolUse` 生效，
   其他事件必须显示「不支持同步阻断」。

## 6. 升级与回滚

1. 控制台「端点」页对设备下发升级任务（需要已发布 release）。
2. **预期**：任务先显示 `pending/sent`，Agent 确认并完成后才显示 `succeeded`；
   失败显示具体阶段与原因；签名/摘要不符时拒绝并保留旧版本。
3. 人工验证回滚：人为使新版本启动失败，确认回到旧版本并上报 `rolled_back`。

## 7. 撤销

控制台撤销设备证书。

**预期**：Agent 的 gRPC 连接在 ≤30 秒内被拒绝（日志显示「Agent 安装身份不匹配或已撤销」）
并持续退避重连；Skill 上传返回 401。撤销**不等于**远程卸载成功。

## 8. 卸载（完整清理）

```bash
# 先停止服务
sudo systemctl stop axivow-agent        # Linux
sudo launchctl bootout system/...       # macOS（按 pkg 注册的 label）
# 以每个已登录用户身份移除用户级集成
axivow-agent uninstall --config ~/.axivow/agent.yaml
# 再移除机器级组件与身份
sudo /opt/axivow/axivow-agent purge --config /etc/axivow/agent.yaml
```

**预期**：服务、程序、证书/私钥、spool、日志、Axivow 管理的 Hook 全部移除；
其他插件、MCP、用户 Skill 与项目代码不受影响；卸载完成后控制台显示
`uninstalled`（未收到确认前不得显示完成）。

## 9. 清理测试环境

- 控制台撤销测试设备并删除测试用户。
- 删除测试机上的测试目录（如 `/tmp/axivow-*`）。
- 若测试过策略 Block，确认已回滚到 Observe 或删除策略，避免影响真实用户。

## 已知限制（必须如实记录）

- 客户端证书 90 天；Agent 在到期前 30 天自动续期（需在线）。离线超过有效期需重新注册。
- 撤销在连接建立时校验、并每 30 秒复核；**未实现 CRL/OCSP**。
- 运行时阻断依赖 Claude Code Hooks/Mods 的同步控制点；OS 级进程终止**未**实机验证，
  Kill Switch 会如实回报 `unsupported`。
- AI 与沙箱检测在本阶段未配置；相关评估显示 `inconclusive`，不得视为安全通过。
